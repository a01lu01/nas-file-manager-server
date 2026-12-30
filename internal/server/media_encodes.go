package server

import (
	"net/http"
	"strings"
	"time"

	"github.com/a01lu01/nas-file-manager-server/internal/files"
	"github.com/a01lu01/nas-file-manager-server/internal/store"
)

func (s *Server) queueMediaEncoding(w http.ResponseWriter, r *http.Request) {
	var input struct {
		RootID   string                     `json:"root_id"`
		Revision int64                      `json:"mapping_revision"`
		Profile  store.MediaEncodingProfile `json:"profile"`
	}
	if !decode(w, r, &input) {
		return
	}
	auth, current, ok := s.mediaManagerAccess(w, r, input.RootID)
	if !ok {
		return
	}
	if s.mediaOutput == nil {
		fail(w, r, "capability_unavailable")
		return
	}
	key := r.Header.Get("Idempotency-Key")
	if len(key) < 8 || len(key) > 128 || strings.ContainsAny(key, "\r\n\x00") || input.Revision < 1 || !input.Profile.Valid() {
		fail(w, r, "invalid_request")
		return
	}
	ctx, cancel := files.Deadline(r.Context())
	defer cancel()
	source, release, code := s.loadReplacementContext(ctx, auth, current, r.PathValue("id"), input.Revision)
	if code != "" {
		fail(w, r, code)
		return
	}
	defer release()
	if !source.sourceReady {
		fail(w, r, "video_location_unavailable")
		return
	}
	if !s.mediaOperation(input.RootID, source.checkedAsset.Path, "encoding") || !s.videoManagementActive(auth, input.RootID) {
		fail(w, r, "permission_denied")
		return
	}
	if file, openCode := s.openMediaInput(ctx, source.root, source.checkedAsset); openCode != "" {
		fail(w, r, openCode)
		return
	} else {
		file.Close()
	}
	check, created, err := s.store.QueueMediaEncoding(ctx, auth.principal.ID, key, source.video, source.checkedAsset, input.Profile, time.Now().UnixMilli())
	if err != nil {
		mediaCheckFailure(w, r, err)
		return
	}
	status := http.StatusOK
	if created {
		status = http.StatusCreated
	}
	send(w, status, mediaCheckResponse(check))
}
