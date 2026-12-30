package server

import (
	"net/http"
	"path"
	"slices"
	"strconv"
	"strings"

	"github.com/a01lu01/nas-file-manager-server/internal/config"
	"github.com/a01lu01/nas-file-manager-server/internal/files"
)

type galleryView struct {
	ID    string `json:"id"`
	Label string `json:"label"`
}

func (s *Server) listGalleries(w http.ResponseWriter, r *http.Request) {
	auth, ok := s.authenticate(w, r)
	if !ok {
		return
	}
	items := []galleryView{}
	if auth.principal.Kind != "worker" {
		for _, gallery := range s.config.Galleries {
			if s.active(auth, gallery.RootID, "list") && s.active(auth, gallery.RootID, "read") {
				items = append(items, galleryView{gallery.ID, gallery.Label})
			}
		}
	}
	send(w, http.StatusOK, map[string]any{"galleries": items})
}

func galleryImage(name string) bool {
	switch strings.ToLower(path.Ext(name)) {
	case ".heic", ".heif", ".bmp", ".tif", ".tiff":
		return true
	default:
		return strings.HasPrefix(folderPreviewType(name), "image/")
	}
}

func (s *Server) galleryEntries(w http.ResponseWriter, r *http.Request) {
	auth, ok := s.authenticate(w, r)
	if !ok {
		return
	}
	index := slices.IndexFunc(s.config.Galleries, func(gallery config.Gallery) bool { return gallery.ID == r.PathValue("id") })
	if index < 0 {
		fail(w, r, "not_found")
		return
	}
	gallery := s.config.Galleries[index]
	if auth.principal.Kind == "worker" || !s.active(auth, gallery.RootID, "list") || !s.active(auth, gallery.RootID, "read") {
		fail(w, r, "permission_denied")
		return
	}
	relative, ok := requestPath(w, r, true)
	if !ok {
		return
	}
	name := path.Join(gallery.Directory, relative)
	if !sharePathAllowed(name) {
		fail(w, r, "invalid_path")
		return
	}
	limit := 50
	if value := r.URL.Query().Get("limit"); value != "" {
		var err error
		limit, err = strconv.Atoi(value)
		if err != nil || limit < 1 || limit > 100 {
			fail(w, r, "invalid_request")
			return
		}
	}
	after := r.URL.Query().Get("after")
	if after != "" && (path.Base(after) != after || !sharePathAllowed(after)) {
		fail(w, r, "invalid_request")
		return
	}
	ctx, cancel := files.Deadline(r.Context())
	defer cancel()
	root, release, err := s.openRoot(ctx, auth.principal, gallery.RootID)
	if err != nil {
		fail(w, r, files.Code(err))
		return
	}
	defer release()
	directory, err := root.Stat(name)
	if err != nil && files.Code(err) == "permission_denied" {
		fail(w, r, "permission_denied")
		return
	}
	if err != nil || !directory.Directory {
		fail(w, r, "not_found")
		return
	}
	cover := r.URL.Query().Get("cover") == "1"
	if cover {
		limit = 1
	}
	items, more, err := root.ListMatching(ctx, name, after, limit, func(entry string, isDir bool) bool {
		return sharePathAllowed(entry) && (!cover && isDir || !isDir && galleryImage(entry))
	}, files.CompareNatural)
	if err != nil {
		fail(w, r, files.Code(err))
		return
	}
	if !s.active(auth, gallery.RootID, "list") || !s.active(auth, gallery.RootID, "read") {
		fail(w, r, "permission_denied")
		return
	}
	next := ""
	if more && len(items) > 0 {
		next = items[len(items)-1].Name
	}
	send(w, http.StatusOK, map[string]any{"items": items, "root_id": gallery.RootID, "directory": name, "revision": directory.Version, "next_after": next})
}
