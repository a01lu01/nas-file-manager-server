package server

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/a01lu01/nas-file-manager-server/internal/config"
	"github.com/a01lu01/nas-file-manager-server/internal/files"
	"github.com/a01lu01/nas-file-manager-server/internal/store"
)

const defaultVideoShareLifetime = 7 * 24 * time.Hour

type videoShareView struct {
	ID               string `json:"id"`
	URL              string `json:"url"`
	ExpiresMS        int64  `json:"expires_ms"`
	AccessMode       string `json:"access_mode,omitempty"`
	PasscodeRequired bool   `json:"passcode_required"`
	AllowDownload    bool   `json:"allow_download"`
}

type publicationView struct {
	MappingRevision int64           `json:"mapping_revision"`
	Published       string          `json:"published,omitempty"`
	CanPublish      bool            `json:"can_publish"`
	CanShare        bool            `json:"can_share"`
	EncodingCheckID string          `json:"encoding_check_id,omitempty"`
	Share           *videoShareView `json:"share"`
}

func (s *Server) videoSharingEnabled(root string) bool {
	if strings.HasPrefix(root, mountPrefix) {
		for _, m := range s.applicationMounts {
			if m.id == root {
				return m.sharing
			}
		}
	}
	return s.config.VideoSharing != nil && slices.Contains(s.config.VideoSharing.RootIDs, root)
}

func (s *Server) videoSharingActive(auth requestAuth, root string) bool {
	if auth.principal.Kind == "worker" || !s.videoSharingEnabled(root) || !s.active(auth, root, "read") {
		return false
	}
	return !auth.usesApplicationKey() || s.active(auth, root, config.VideoShare) && s.active(auth, root, "list")
}

func (s *Server) videoPublishingAccess(w http.ResponseWriter, r *http.Request, root string) (requestAuth, store.MonitorState, bool) {
	auth, state, ok := s.videoAccess(w, r, root)
	switch {
	case !ok:
		return auth, state, false
	case !s.videoSharingEnabled(root):
		fail(w, r, "capability_unavailable")
	case !s.videoManagementActive(auth, root) && !s.videoSharingActive(auth, root):
		fail(w, r, "permission_denied")
	case !validVideoToken(r.PathValue("id"), 32):
		fail(w, r, "invalid_request")
	default:
		return auth, state, true
	}
	return auth, state, false
}

func (s *Server) shareView(ctx context.Context, share store.VideoShare) videoShareView {
	return s.buildShareView(ctx, "share", share.ID, share.ExpiresMS)
}

func publicationFailure(w http.ResponseWriter, r *http.Request, err error) {
	if errors.Is(err, store.ErrShareRulesConflict) {
		failField(w, r, "share_rules_conflict", "rules", "new_link_required")
		return
	}
	if errors.Is(err, store.ErrShareRequestConflict) {
		fail(w, r, "idempotency_conflict")
		return
	}
	if errors.Is(err, store.ErrVideoPublicationUnavailable) {
		fail(w, r, "video_publication_unavailable")
		return
	}
	videoStoreFailure(w, r, err)
}

func (s *Server) getVideoPublication(w http.ResponseWriter, r *http.Request) {
	auth, state, ok := s.videoPublishingAccess(w, r, r.URL.Query().Get("root"))
	if !ok {
		return
	}
	ctx, cancel := files.Deadline(r.Context())
	defer cancel()
	source, release, code := s.loadReplacementContext(ctx, auth, state, r.PathValue("id"), 0)
	if code != "" {
		fail(w, r, code)
		return
	}
	defer release()

	v := source.video
	view := publicationView{MappingRevision: v.MappingRevision,
		CanPublish: source.sourceReady && v.Asset.State == "tracked" && s.videoManagementActive(auth, state.RootID),
		CanShare:   s.videoSharingActive(auth, state.RootID)}
	if v.PublishedAssetID != "" {
		p, err := s.store.GetVideoPublication(ctx, v.PublishedAssetID, v.ID, state.RootID)
		if err != nil {
			publicationFailure(w, r, err)
			return
		}
		view.Published = "original"
		if p.CheckID != "" {
			view.Published = "encoded"
		}
	}
	if view.CanPublish && s.mediaOutput != nil {
		check, _, err := s.store.PublicationCandidate(ctx, auth.principal.ID, v)
		switch {
		case err == nil:
			view.EncodingCheckID = check.ID
		case !errors.Is(err, store.ErrNotFound) && !errors.Is(err, store.ErrVideoPublicationUnavailable):
			publicationFailure(w, r, err)
			return
		}
	}
	if view.CanShare {
		share, err := s.store.ActiveVideoShare(ctx, auth.principal.ID, state.RootID, v.ID, time.Now().UnixMilli())
		if err == nil {
			link := s.shareView(ctx, share)
			view.Share = &link
		} else if !errors.Is(err, store.ErrNotFound) {
			publicationFailure(w, r, err)
			return
		}
	}
	send(w, http.StatusOK, view)
}

func (s *Server) publishVideo(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Root     string `json:"root_id"`
		Revision int64  `json:"mapping_revision"`
		Target   string `json:"target"`
		CheckID  string `json:"check_id,omitempty"`
	}
	if !decode(w, r, &input) {
		return
	}
	validTarget := input.Target == "original" && input.CheckID == "" ||
		input.Target == "encoded" && validVideoToken(input.CheckID, 32)
	if input.Revision < 1 || !validTarget {
		fail(w, r, "invalid_request")
		return
	}
	auth, state, ok := s.videoPublishingAccess(w, r, input.Root)
	if !ok {
		return
	}
	if !s.videoManagementActive(auth, input.Root) {
		fail(w, r, "permission_denied")
		return
	}
	ctx, cancel := files.Deadline(r.Context())
	defer cancel()
	unlock, err := s.publicationSlot(ctx, input.Root)
	if err != nil {
		fail(w, r, files.Code(err))
		return
	}
	defer unlock()
	source, release, code := s.loadReplacementContext(ctx, auth, state, r.PathValue("id"), input.Revision)
	if code != "" {
		fail(w, r, code)
		return
	}
	defer release()
	if !source.sourceReady {
		fail(w, r, "video_location_unavailable")
		return
	}
	var output store.MediaOutput
	if input.Target == "original" {
		if source.checkedAsset.MediaType != "video/mp4" && source.checkedAsset.MediaType != "video/quicktime" {
			fail(w, r, "video_format_required")
			return
		}
	} else {
		check, found, err := s.store.PublicationCandidate(ctx, auth.principal.ID, source.video)
		if errors.Is(err, store.ErrNotFound) || err == nil && check.ID != input.CheckID {
			err = store.ErrVideoPublicationUnavailable
		}
		if err != nil {
			publicationFailure(w, r, err)
			return
		}
		file, code := s.openVerifiedVideoOutput(check.ID, check.AttemptID, found)
		if code != "" {
			fail(w, r, code)
			return
		}
		defer file.Close()
		output = found
	}
	if !s.videoManagementActive(auth, input.Root) {
		fail(w, r, "permission_denied")
		return
	}
	if _, err := s.store.PublishVideo(ctx, source.video, auth.principal.ID, input.CheckID, output, time.Now().UnixMilli()); err != nil {
		publicationFailure(w, r, err)
		return
	}
	send(w, http.StatusOK, map[string]bool{"published": true})
}

func (s *Server) createVideoShare(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Root     string `json:"root_id"`
		Revision int64  `json:"mapping_revision"`
	}
	if !decode(w, r, &input) {
		return
	}
	if input.Revision < 1 {
		fail(w, r, "invalid_request")
		return
	}
	auth, state, ok := s.videoPublishingAccess(w, r, input.Root)
	if !ok {
		return
	}
	if !s.videoSharingActive(auth, input.Root) {
		fail(w, r, "permission_denied")
		return
	}
	ctx, cancel := files.Deadline(r.Context())
	defer cancel()
	source, release, code := s.loadReplacementContext(ctx, auth, state, r.PathValue("id"), input.Revision)
	if code != "" {
		fail(w, r, code)
		return
	}
	defer release()
	if !source.sourceReady || source.video.PublishedAssetID == "" {
		fail(w, r, "video_publication_unavailable")
		return
	}
	if !s.videoSharingActive(auth, input.Root) {
		fail(w, r, "permission_denied")
		return
	}
	now := time.Now()
	share, created, err := s.store.CreateVideoShare(ctx, source.video, auth.principal.ID, now.UnixMilli(), now.Add(defaultVideoShareLifetime).UnixMilli())
	if err != nil {
		publicationFailure(w, r, err)
		return
	}
	status := http.StatusOK
	if created {
		status = http.StatusCreated
	}
	send(w, status, s.shareView(ctx, share))
}

func (s *Server) revokeVideoShare(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Root    string `json:"root_id"`
		ShareID string `json:"share_id"`
	}
	if !decode(w, r, &input) {
		return
	}
	auth, _, ok := s.videoPublishingAccess(w, r, input.Root)
	if !ok {
		return
	}
	if !s.videoSharingActive(auth, input.Root) {
		fail(w, r, "permission_denied")
		return
	}
	if !validVideoToken(input.ShareID, 32) {
		fail(w, r, "invalid_request")
		return
	}
	if err := s.store.RevokeVideoShare(r.Context(), input.ShareID, auth.principal.ID, input.Root, r.PathValue("id"), time.Now().UnixMilli()); err != nil {
		publicationFailure(w, r, err)
		return
	}
	send(w, http.StatusOK, map[string]bool{"revoked": true})
}
