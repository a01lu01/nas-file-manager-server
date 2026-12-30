package server

import (
	"net/http"
	"path"
	"strings"

	"github.com/a01lu01/nas-file-manager-server/internal/config"
	"github.com/a01lu01/nas-file-manager-server/internal/files"
)

type galleryStatusView struct {
	ID         string `json:"id"`
	State      string `json:"state"`
	TaskNumber string `json:"task_number,omitempty"`
	Albums     int64  `json:"albums"`
	Images     int64  `json:"images"`
	Processed  int    `json:"processed_dirs"`
	Remaining  int    `json:"remaining_dirs"`
	UpdatedMS  int64  `json:"updated_ms"`
	Error      string `json:"error_code,omitempty"`
}
type coverCacheUsage struct {
	Count int `json:"count"`
	Bytes int `json:"bytes"`
	Limit int `json:"limit_bytes"`
}

func (c *galleryCoverCache) usage(clearCache bool) coverCacheUsage {
	c.mu.Lock()
	defer c.mu.Unlock()
	if clearCache {
		c.generation++
		c.entries = nil
		c.lru.Init()
		c.resident = 0
	}
	return coverCacheUsage{Count: len(c.entries), Bytes: c.resident, Limit: galleryCoverCacheLimit}
}

func (s *Server) clearGalleryCovers(w http.ResponseWriter, r *http.Request) {
	if !s.settingsAccess(w, r) {
		return
	}
	var body struct {
		Confirm bool `json:"confirm"`
	}
	if !decode(w, r, &body) {
		return
	}
	if !body.Confirm {
		fail(w, r, "invalid_request")
		return
	}
	send(w, http.StatusOK, s.coverCache.usage(true))
}

// Read the signed-in administrator's own catalogue only. Polling must not
// start scans, open every share, or return other readers' paths or progress.
func (s *Server) galleryStatus(w http.ResponseWriter, r *http.Request) {
	auth, ok := s.settingsAuth(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	allowed := map[string]indexedGallery{}
	for _, g := range s.indexedGalleries(auth, "") {
		allowed[g.ID] = g
	}
	rows := make([]galleryStatusView, 0, len(s.config.Galleries))
	for _, item := range s.config.Galleries {
		row := galleryStatusView{ID: item.ID, State: "idle"}
		g, ok := allowed[item.ID]
		if !ok {
			row.State = "failed"
			row.Error = "permission_denied"
			rows = append(rows, row)
			continue
		}
		key := galleryQueueKey{auth.principal.ID, g.Scope}
		s.galleryQueue.mu.Lock()
		state := s.galleryQueue.status[key]
		s.galleryQueue.mu.Unlock()
		index, err := s.store.GalleryIndex(ctx, key.owner, key.scope)
		if err != nil {
			fail(w, r, "storage_failure")
			return
		}
		row.UpdatedMS = index.UpdatedMS
		row.TaskNumber = index.Number
		if state.number != "" {
			row.TaskNumber = state.number
		}
		row.Processed, row.Remaining = state.processed, state.remaining
		switch {
		case state.pending && state.startedAt.IsZero():
			row.State = "queued"
		case state.pending:
			row.State = "scanning"
		case state.failure != "":
			row.State = "failed"
			row.Error = state.failure
		case index.UpdatedMS > 0:
			row.State = "ready"
		}
		if row.Error != "permission_denied" {
			row.Albums, row.Images, err = s.store.GalleryCounts(ctx, key.owner, key.scope)
			if err != nil {
				fail(w, r, "storage_failure")
				return
			}
		}
		rows = append(rows, row)
	}
	w.Header().Set("Cache-Control", "no-store")
	send(w, http.StatusOK, map[string]any{"items": rows, "cache": s.coverCache.usage(false)})
}

// Use the resolved root for the gallery and the original folder ID for the
// picker. A location already scoped to a child share must not get a second prefix.
type galleryLocation struct {
	Root       string `json:"root_id"`
	Volume     string `json:"volume_id"`
	Folder     string `json:"folder_id"`
	Label      string `json:"label"`
	Base       string `json:"base"`
	SourceBase string `json:"source_base"`
}

func (s *Server) galleryLocations(auth requestAuth, saved []config.Volume) []galleryLocation {
	out := []galleryLocation{}
	for _, v := range saved {
		for _, loc := range v.Locations {
			id, base := loc.RootID, loc.Directory
			if _, baseRoot := configuredRoot(s.baseConfig, id); !baseRoot && base != "" {
				id = volumeFolder{ID: id}.definition(base).ID
				base = ""
			}
			label := loc.Path
			if label == "" {
				label = loc.RootID
			}
			if s.active(auth, id, "list") && s.active(auth, id, "read") {
				out = append(out, galleryLocation{Root: id, Volume: v.ID, Folder: loc.RootID, Label: path.Join(v.Label, label), Base: base, SourceBase: loc.Directory})
			}
		}
	}
	if len(saved) == 0 {
		for _, root := range s.config.Roots {
			if s.active(auth, root.ID, "list") && s.active(auth, root.ID, "read") {
				out = append(out, galleryLocation{Root: root.ID, Folder: root.ID, Label: root.Label})
			}
		}
	}
	return out
}

func (s *Server) checkNewGalleries(r *http.Request, auth requestAuth, previous, next config.Settings) error {
	if next.Galleries == nil {
		return nil
	}
	old := s.baseConfig.Galleries
	if previous.Galleries != nil {
		old = *previous.Galleries
	}
	volumes := s.baseConfig.Volumes
	if next.Volumes != nil {
		volumes = *next.Volumes
	}
	locations := s.galleryLocations(auth, volumes)
	ctx, cancel := files.Deadline(r.Context())
	defer cancel()
outer:
	for _, g := range *next.Galleries {
		for _, prior := range old {
			if prior.ID == g.ID && prior.RootID == g.RootID && prior.Directory == g.Directory {
				continue outer
			}
		}
		if !sharePathAllowed(g.Directory) {
			return files.ErrInvalidPath
		}
		for _, l := range locations {
			if g.RootID != l.Root || l.Base != "" && g.Directory != l.Base && !strings.HasPrefix(g.Directory, l.Base+"/") {
				continue
			}
			root, release, err := s.openRoot(ctx, auth.principal, g.RootID)
			if err != nil {
				return err
			}
			err = checkFolder(root, g.Directory)
			release()
			if err != nil {
				return err
			}
			continue outer
		}
		return files.ErrInvalidPath
	}
	return nil
}
