package server

import (
	"context"
	"mime"
	"net/http"
	"path"
	"strings"
	"time"

	"github.com/a01lu01/nas-file-manager-server/internal/config"
	"github.com/a01lu01/nas-file-manager-server/internal/files"
	"github.com/a01lu01/nas-file-manager-server/internal/store"
)

type courseMedia struct {
	VideoID    string `json:"video_id"`
	Version    string `json:"version"`
	Name       string `json:"name"`
	Type       string `json:"media_type"`
	Bytes      int64  `json:"size_bytes"`
	Duration   int64  `json:"duration_ms,omitempty"`
	Width      int    `json:"width,omitempty"`
	Height     int    `json:"height,omitempty"`
	Cover      string `json:"cover"`
	Timing     string `json:"timing"`
	Resolution string `json:"resolution"`
	file       files.File
	pub        store.VideoPublication
}

func (s *Server) trainingAllowed(a requestAuth, root string, progress bool) bool {
	return a.usesApplicationKey() && s.videoSharingEnabled(root) && s.active(a, root, "list") && s.active(a, root, "read") && s.active(a, root, config.TrainingRead) && (!progress || s.active(a, root, config.TrainingProgress))
}

// Both the key and the current source must remain readable. An OA client
// never borrows the publishing user's private-output access or NAS session.
func (s *Server) course(ctx context.Context, a requestAuth, root, id, version string) (courseMedia, string) {
	var c courseMedia
	local := s.roots[root]
	if local == nil || !s.trainingAllowed(a, root, false) {
		return c, "permission_denied"
	}
	v, e := s.store.GetVideo(ctx, root, id)
	if e != nil {
		return c, videoErrorCode(e)
	}
	asset := v.Asset
	state, ok := s.monitor.Status(root)
	if !ok || state.Revision != asset.RootRevision || state.ReconciliationPending || asset.State != "tracked" || !visibleTreeItem(asset.Path) || v.PublishedAssetID == "" {
		return c, "video_location_unavailable"
	}
	if version != "" && version != v.PublishedAssetID {
		return c, "precondition_failed"
	}
	p, e := s.store.GetVideoPublication(ctx, v.PublishedAssetID, v.ID, root)
	if e != nil || p.SourceAssetID != v.CurrentAssetID {
		return c, "video_location_unavailable"
	}
	file, code := s.openPublishedNASFile(ctx, local, asset)
	if code != "" {
		return c, code
	}
	if p.CheckID != "" {
		file.Close()
		if s.mediaOutput == nil {
			return c, "video_location_unavailable"
		}
		file, code = s.openPlaybackOutput(ctx, p)
		if code != "" {
			return c, code
		}
	} else if p.SizeBytes != asset.SizeBytes || p.Version != asset.Version && p.Version != asset.ReadVersion {
		file.Close()
		return c, "source_changed"
	}
	c = courseMedia{VideoID: id, Version: p.ID, Name: playbackFilename(path.Base(asset.Path), p), Type: p.MediaType, Bytes: p.SizeBytes, pub: p, file: file, Timing: "unavailable", Resolution: "unavailable", Cover: "unavailable"}
	return c, ""
}
func (c *courseMedia) inspect(ctx context.Context, db *store.Store) movieProbe {
	d, w, h, _ := db.CourseEvidence(ctx, c.pub)
	probe := movieProbe{ctx: ctx, src: c.file, remaining: 256}
	probe.boxes(0, c.Bytes, "")
	if d <= 0 || d > maxWatchingDuration {
		d = probe.duration
	}
	if w == 0 || h == 0 {
		w, h = probe.width, probe.height
	}
	if d > 0 {
		c.Duration = d
		c.Timing = "available"
	}
	if w > 0 && h > 0 {
		c.Width = w
		c.Height = h
		c.Resolution = "available"
	}
	if len(probe.cover) > 0 {
		c.Cover = "embedded"
	}
	return probe
}
func (s *Server) oaCourse(w http.ResponseWriter, r *http.Request) {
	a, ok := s.oaApplication(w, r)
	if !ok {
		return
	}
	root, id := r.URL.Query().Get("root"), r.PathValue("id")
	setCallRoot(r, root)
	action := path.Base(r.URL.Path)
	progress := action == "progress" || action == "records"
	if !s.trainingAllowed(a, root, progress) {
		fail(w, r, "permission_denied")
		return
	}
	if !validVideoToken(id, 32) {
		fail(w, r, "invalid_request")
		return
	}
	version := r.URL.Query().Get("version")
	if action == "cover" && version == "" {
		fail(w, r, "invalid_request")
		return
	}
	ctx, cancel := files.Deadline(r.Context())
	defer cancel()
	c, code := s.course(ctx, a, root, id, version)
	if code != "" {
		fail(w, r, code)
		return
	}
	defer c.file.Close()
	w.Header().Set("Cache-Control", "private, no-store")
	switch action {
	case "play":
		var input struct {
			Version string `json:"version"`
			TTL     int    `json:"ttl_seconds"`
			Origin  string `json:"origin"`
		}
		if !decode(w, r, &input) {
			return
		}
		if input.TTL == 0 {
			input.TTL = 300
		}
		if input.TTL < 1 || input.TTL > 600 || !validTransferOrigin(input.Origin) || input.Version == "" {
			fail(w, r, "invalid_request")
			return
		}
		if input.Version != c.Version {
			fail(w, r, "precondition_failed")
			return
		}
		s.issueTransfer(w, r, transferGrant{owner: a.principal.ID, key: a.hash, root: root, course: id, version: c.Version, purpose: "play", revision: s.roots[root].Revision, origin: input.Origin}, input.TTL)
	case "records", "progress":
		s.oaProgress(w, r.WithContext(ctx), a, root, c, action == "progress")
	default:
		p := c.inspect(ctx, s.store)
		if action == "cover" {
			if len(p.cover) == 0 {
				fail(w, r, "not_found")
				return
			}
			w.Header().Set("Content-Type", p.coverType)
			w.Header().Set("X-Content-Type-Options", "nosniff")
			_, _ = w.Write(p.cover)
			return
		}
		send(w, 200, c)
	}
}
func (s *Server) oaCourseStream(w http.ResponseWriter, r *http.Request, a requestAuth, t transferGrant, id string) {
	c, code := s.course(r.Context(), a, t.root, t.course, t.version)
	if code != "" {
		fail(w, r, code)
		return
	}
	defer c.file.Close()
	mimeType := transferMime("play", c.Name)
	if !strings.HasPrefix(mimeType, "video/") {
		mimeType = "application/octet-stream"
	}
	w.Header().Set("Content-Type", mimeType)
	w.Header().Set("Content-Disposition", mime.FormatMediaType("inline", map[string]string{"filename": c.Name}))
	w.Header().Set("Cache-Control", "private, no-store")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; sandbox")
	w.Header().Set("ETag", `"`+c.Version+`"`)
	http.ServeContent(w, r, c.Name, time.Time{}, authorizedFile{c.file, func() bool {
		_, live := s.transfers.get(id)
		return live && r.Context().Err() == nil && s.trainingAllowed(a, t.root, false)
	}})
}
