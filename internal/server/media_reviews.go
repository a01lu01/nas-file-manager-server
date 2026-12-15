package server

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/a01lu01/nas-file-manager-server/internal/files"
	"github.com/a01lu01/nas-file-manager-server/internal/store"
)

type automaticMediaView struct {
	mediaCheckView
	Path        string     `json:"path"`
	SourceBytes int64      `json:"source_bytes"`
	OutputBytes int64      `json:"output_bytes,omitempty"`
	Decision    string     `json:"decision,omitempty"`
	CanApprove  bool       `json:"can_approve,omitempty"`
	Placement   *store.Job `json:"placement,omitempty"`
	MailStamp   int64      `json:"mail_stamp,omitempty"`
	ReviewMail  string     `json:"review_mail,omitempty"`
}

func (s *Server) automaticSource(ctx context.Context, check store.MediaCheck, root *files.Root) (store.MonitorCandidate, bool, error) {
	input := check.Inputs.Assessment
	if input == nil {
		return store.MonitorCandidate{}, false, nil
	}
	source := check.Inputs.Source
	item, err := s.store.GetMonitorCandidate(ctx, check.RootID, source.RootRevision, input.CandidateID)
	if errors.Is(err, store.ErrNotFound) {
		return item, false, nil
	}
	if err != nil {
		return item, false, err
	}
	if !s.mediaPathsAllowed(check.RootID, item.Path) || item.Identity != source.Identity || item.Version != source.Version || !sharePathAllowed(item.Path) {
		return item, false, nil
	}
	observed, err := s.monitor.Current(item)
	if err != nil || observed.Identity != item.Identity || observed.Version != item.Version {
		return item, false, nil
	}
	file, info, err := root.OpenRegular(item.Path)
	if err != nil {
		code := files.Code(err)
		if code == "permission_denied" || code == "not_found" || code == "unsupported_file_type" {
			return item, false, nil
		}
		return item, false, err
	}
	file.Close()
	return item, !info.Directory && info.Size == item.SizeBytes && info.ModifiedMS == item.ModifiedMS, nil
}

func (s *Server) listAutomaticMedia(w http.ResponseWriter, r *http.Request) {
	rootID := r.URL.Query().Get("root")
	auth, _, ok := s.mediaManagerAccess(w, r, rootID)
	if !ok {
		return
	}
	ctx, cancel := files.Deadline(r.Context())
	defer cancel()
	checks, err := s.store.AutomaticMediaChecks(ctx, rootID, 20)
	if err != nil {
		fail(w, r, "storage_failure")
		return
	}
	root, release, err := s.openRoot(ctx, auth.principal, rootID)
	if err != nil {
		fail(w, r, files.Code(err))
		return
	}
	defer release()
	result := make([]automaticMediaView, 0, len(checks))
	for _, check := range checks {
		item, allowed, err := s.automaticSource(ctx, check, root)
		if err != nil {
			fail(w, r, files.Code(err))
			return
		}
		if !allowed {
			continue
		}
		view := automaticMediaView{mediaCheckView: mediaCheckResponse(check), Path: item.Path, SourceBytes: item.SizeBytes}
		if check.Kind == store.MediaKindEncode && check.State == "reported" && check.Report != nil && check.Report.Assessment == nil {
			out, err := s.store.GetMediaOutput(ctx, check)
			if err == nil && out.State == "verified" {
				view.OutputBytes = out.SizeBytes
				view.CanApprove = check.Report.Outcome == "decoded" || check.Report.Outcome == "needs_review"
			}
			if err != nil && !errors.Is(err, store.ErrNotFound) {
				fail(w, r, "storage_failure")
				return
			}
			review, err := s.store.ReadMediaReview(ctx, check.ID)
			if err != nil {
				fail(w, r, "storage_failure")
				return
			}
			view.Decision = review.Decision
			if s.config.MediaVerification.ReviewMailTo != "" && review.Decision == "" {
				view.ReviewMail, view.MailStamp, _ = s.store.ReadMediaReviewMail(ctx, check.ID)
			}
			placement, err := s.store.LatestMediaPlacement(ctx, auth.principal.ID, rootID, check.ID)
			if err == nil {
				view.Placement = &placement
			}
			if err != nil && !errors.Is(err, store.ErrNotFound) {
				fail(w, r, "storage_failure")
				return
			}
		}
		result = append(result, view)
	}
	if !s.videoManagementActive(auth, rootID) {
		fail(w, r, "permission_denied")
		return
	}
	send(w, http.StatusOK, map[string]any{"items": result})
}

func (s *Server) reviewedMediaAccess(w http.ResponseWriter, r *http.Request, ctx context.Context, rootID string) (requestAuth, store.MediaCheck, store.MediaOutput, bool) {
	auth, _, ok := s.mediaManagerAccess(w, r, rootID)
	empty := store.MediaOutput{}
	if !ok {
		return auth, store.MediaCheck{}, empty, false
	}
	id := r.PathValue("id")
	if !validVideoToken(id, 32) {
		fail(w, r, "invalid_request")
		return auth, store.MediaCheck{}, empty, false
	}
	check, err := s.store.AutomaticMediaCheck(ctx, rootID, id)
	if err != nil || check.Kind != store.MediaKindEncode || check.State != "reported" || check.Report == nil || check.Report.Assessment != nil {
		fail(w, r, "not_found")
		return auth, check, empty, false
	}
	root, release, err := s.openRoot(ctx, auth.principal, rootID)
	if err != nil {
		fail(w, r, files.Code(err))
		return auth, check, empty, false
	}
	defer release()
	_, allowed, err := s.automaticSource(ctx, check, root)
	if err != nil {
		fail(w, r, files.Code(err))
		return auth, check, empty, false
	}
	if !allowed {
		fail(w, r, "source_changed")
		return auth, check, empty, false
	}
	out, err := s.store.GetMediaOutput(ctx, check)
	if err != nil || out.State != "verified" {
		fail(w, r, "media_output_not_ready")
		return auth, check, empty, false
	}
	return auth, check, out, true
}

func (s *Server) previewAutomaticMedia(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	timer := time.AfterFunc(30*time.Second, cancel)
	defer timer.Stop()
	r = r.WithContext(ctx)
	rootID := r.URL.Query().Get("root")
	auth, check, out, ok := s.reviewedMediaAccess(w, r, ctx, rootID)
	if !ok {
		return
	}
	release, ok := s.acquireMediaSlot(w, r)
	if !ok {
		return
	}
	defer release()
	file, code := s.openVerifiedVideoOutput(check.ID, check.AttemptID, out)
	if code != "" {
		fail(w, r, code)
		return
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		fail(w, r, files.Code(err))
		return
	}
	if !timer.Stop() || ctx.Err() != nil {
		fail(w, r, "timeout")
		return
	}
	version := files.Describe(info).Version
	w.Header().Set("Cache-Control", "private, no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	serveSharedBytes(w, r, ctx, file, "video/mp4", out.Version, version, out.SizeBytes, time.Now().Add(playbackLifetime).UnixMilli(),
		func() bool { return s.videoManagementActive(auth, rootID) })
}

func (s *Server) decideAutomaticMedia(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Root     string `json:"root_id"`
		Decision string `json:"decision"`
	}
	if !decode(w, r, &input) {
		return
	}
	if input.Decision != "approved" && input.Decision != "rework" {
		fail(w, r, "invalid_request")
		return
	}
	ctx, cancel := files.Deadline(r.Context())
	defer cancel()
	auth, check, out, ok := s.reviewedMediaAccess(w, r, ctx, input.Root)
	if !ok {
		return
	}
	file, code := s.openVerifiedVideoOutput(check.ID, check.AttemptID, out)
	if code != "" {
		fail(w, r, code)
		return
	}
	file.Close()
	if !s.videoManagementActive(auth, input.Root) {
		fail(w, r, "permission_denied")
		return
	}
	review := store.MediaReview{Decision: input.Decision, Actor: auth.principal.ID, OutputVersion: out.Version, DecidedMS: time.Now().UnixMilli()}
	if err := s.store.SaveMediaReview(ctx, check, review); err != nil {
		mediaCheckFailure(w, r, err)
		return
	}
	send(w, http.StatusOK, map[string]string{"decision": review.Decision})
}

func (s *Server) retryReviewMail(w http.ResponseWriter, r *http.Request) {
	if !s.settingsAccess(w, r) {
		return
	}
	var body struct {
		Root    string `json:"root_id"`
		Stamp   int64  `json:"mail_stamp"`
		Confirm bool   `json:"confirm"`
	}
	if !decode(w, r, &body) {
		return
	}
	if !body.Confirm || body.Stamp <= 0 || s.config.MediaVerification == nil || s.config.MediaVerification.ReviewMailTo == "" {
		fail(w, r, "invalid_request")
		return
	}
	ctx, cancel := files.Deadline(r.Context())
	defer cancel()
	_, check, out, ok := s.reviewedMediaAccess(w, r, ctx, body.Root)
	if !ok {
		return
	}
	err := s.store.RetryReviewMail(ctx, store.MediaReviewMail{TaskID: check.ID, OutputVersion: out.Version, CreatedMS: body.Stamp}, time.Now().UnixMilli())
	if err != nil {
		fail(w, r, "precondition_failed")
		return
	}
	send(w, 200, map[string]bool{"queued": true})
}
