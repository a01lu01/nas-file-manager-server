package server

import (
	"errors"
	"net/http"
	"strconv"

	"github.com/a01lu01/nas-file-manager-server/internal/files"
	"github.com/a01lu01/nas-file-manager-server/internal/store"
)

func (s *Server) listUploadEvents(w http.ResponseWriter, r *http.Request) {
	auth, ok := s.authenticate(w, r)
	if !ok {
		return
	}
	root := r.URL.Query().Get("root")
	if auth.principal.Kind == "worker" || !permitted(auth.principal, root, "read") {
		fail(w, r, "permission_denied")
		return
	}
	if !s.store.UploadEventsEnabled(root) {
		fail(w, r, "capability_unavailable")
		return
	}
	after := int64(0)
	limit := 50
	var err error
	if value := r.URL.Query().Get("after"); value != "" {
		after, err = strconv.ParseInt(value, 10, 64)
		if err != nil || after < 0 {
			fail(w, r, "invalid_request")
			return
		}
	}
	if value := r.URL.Query().Get("limit"); value != "" {
		limit, err = strconv.Atoi(value)
		if err != nil || limit < 1 || limit > 200 {
			fail(w, r, "invalid_request")
			return
		}
	}
	ctx, cancel := files.Deadline(r.Context())
	defer cancel()
	page, err := s.store.ListUploadEvents(ctx, auth.principal.ID, root, after, limit)
	if err != nil {
		code := "storage_failure"
		if errors.Is(err, store.ErrEventCursorExpired) {
			code = "event_cursor_expired"
		}
		fail(w, r, code)
		return
	}
	send(w, http.StatusOK, page)
}
