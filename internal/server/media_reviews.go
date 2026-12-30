package server

import (
	"cmp"
	"context"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/a01lu01/nas-file-manager-server/internal/files"
	"github.com/a01lu01/nas-file-manager-server/internal/store"
)

type automaticMediaView struct {
	Discard *discardPreview `json:"discard,omitempty"`
	mediaCheckView
	RootID         string        `json:"root_id"`
	Folder         string        `json:"rule_directory,omitempty"`
	Metrics        *mediaMetrics `json:"metrics,omitempty"`
	ProposedName   string        `json:"proposed_name,omitempty"`
	ProposedParent string        `json:"proposed_parent,omitempty"`
	LowSavings     bool          `json:"low_savings,omitempty"`
	Retention      *int          `json:"retention_hours,omitempty"`
	CanNotify      bool          `json:"can_notify,omitempty"`
	Path           string        `json:"path"`
	SourceBytes    int64         `json:"source_bytes"`
	OutputBytes    int64         `json:"output_bytes,omitempty"`
	Decision       string        `json:"decision,omitempty"`
	CanApprove     bool          `json:"can_approve,omitempty"`
	Manual         bool          `json:"manual,omitempty"`
	Placement      *store.Job    `json:"placement,omitempty"`
	MailStamp      int64         `json:"mail_stamp,omitempty"`
	ReviewMail     string        `json:"review_mail,omitempty"`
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

func (s *Server) mediaReviewSource(ctx context.Context, check store.MediaCheck, root *files.Root) (store.VideoAsset, string) {
	if check.AutomaticReview() {
		item, allowed, err := s.automaticSource(ctx, check, root)
		if err != nil {
			return store.VideoAsset{}, files.Code(err)
		}
		if !allowed {
			return store.VideoAsset{}, "source_changed"
		}
		return store.VideoAsset{Path: item.Path, SizeBytes: item.SizeBytes}, ""
	}
	source := check.Inputs.Source
	if source.RootID != check.RootID || !s.mediaPathsAllowed(check.RootID, source.Path) || !sharePathAllowed(source.Path) {
		return store.VideoAsset{}, "permission_denied"
	}
	file, code := s.openMediaInput(ctx, root, source)
	if code != "" {
		return store.VideoAsset{}, code
	}
	file.Close()
	return source, ""
}

func (s *Server) listAutomaticMedia(w http.ResponseWriter, r *http.Request) {
	rootID := r.URL.Query().Get("root")
	auth, _, ok := s.mediaManagerAccess(w, r, rootID)
	if !ok {
		return
	}
	ctx, cancel := files.Deadline(r.Context())
	defer cancel()
	q := r.URL.Query()
	page, err := strconv.Atoi(q.Get("page"))
	if q.Get("page") == "" {
		page = 1
		err = nil
	}
	limit, e := strconv.Atoi(q.Get("limit"))
	if q.Get("limit") == "" {
		limit = 20
		e = nil
	}
	status := q.Get("status")
	if err != nil || e != nil || page < 1 || page > 100000 || limit < 1 || limit > 100 || len(q.Get("q")) > 512 || !slices.Contains([]string{"", "approved", "pending", "rework", "failed"}, status) {
		fail(w, r, "invalid_request")
		return
	}
	plan := s.mediaFilters.Options()
	aggregate := plan == nil || plan.Aggregate == nil || *plan.Aggregate
	roots := []string{rootID}
	if aggregate && q.Get("all") == "1" && s.config.FileMonitoring != nil {
		for _, v := range s.config.FileMonitoring.Roots {
			if _, ok := s.monitor.Status(v.RootID); ok && s.mediaRootConfigured(v.RootID) && s.videoManagementActive(auth, v.RootID) && !slices.Contains(roots, v.RootID) {
				roots = append(roots, v.RootID)
			}
		}
	}
	result := mediaPage{status: status, search: strings.ToLower(strings.TrimSpace(q.Get("q"))), seen: map[string]bool{}, items: []automaticMediaView{}, limit: page * limit}
	for _, id := range roots {
		if code := s.readMediaRoot(ctx, auth, id, &result); code != "" {
			fail(w, r, code)
			return
		}
	}
	for _, id := range roots {
		if !s.videoManagementActive(auth, id) {
			fail(w, r, "permission_denied")
			return
		}
	}
	result.sort()
	first := min(len(result.items), (page-1)*limit)
	w.Header().Set("Cache-Control", "no-store")
	send(w, http.StatusOK, map[string]any{"items": result.items[first:min(len(result.items), first+limit)], "pending": result.pending, "total": result.total, "aggregate": aggregate, "root": rootID})
}

type mediaPage struct {
	search, status        string
	seen                  map[string]bool
	items                 []automaticMediaView
	total, pending, limit int
}

func (p *mediaPage) sort() {
	slices.SortFunc(p.items, func(a, b automaticMediaView) int {
		return cmp.Or(cmp.Compare(b.UpdatedMS, a.UpdatedMS), cmp.Compare(b.ID, a.ID))
	})
	if len(p.items) > p.limit {
		p.items = p.items[:p.limit]
	}
}
func (p *mediaPage) add(v automaticMediaView) {
	if p.seen[v.ID] {
		return
	}
	p.seen[v.ID] = true
	group := "pending"
	if v.Decision == "approved" || v.Decision == "rework" {
		group = v.Decision
	} else if v.Decision == "" && (v.Report != nil && (v.Report.Outcome == "input_failed" || v.Report.FailureCode != "") || v.State == "failed") {
		group = "failed"
	}
	if group == "pending" && v.OutputBytes > 0 {
		p.pending++
	}
	if p.status != "" && group != p.status || p.search != "" && !strings.Contains(strings.ToLower(v.Path), p.search) && !strings.Contains(strings.ToLower(v.TaskNumber), p.search) {
		return
	}
	p.total++
	p.items = append(p.items, v)
	if len(p.items) > p.limit+128 {
		p.sort()
	}
}
func (s *Server) readMediaRoot(ctx context.Context, auth requestAuth, rootID string, page *mediaPage) string {
	var root *files.Root
	for offset := 0; ; offset += 64 {
		checks, err := s.store.MediaReviewPage(ctx, rootID, auth.principal.ID, 64, offset)
		if err != nil {
			return "storage_failure"
		}
		if len(checks) == 0 {
			break
		}
		if root == nil {
			var release func()
			root, release, err = s.openRoot(ctx, auth.principal, rootID)
			if err != nil {
				return files.Code(err)
			}
			defer release()
		}
		for _, check := range checks {
			item, code := s.mediaReviewSource(ctx, check, root)
			switch code {
			case "permission_denied", "source_changed", "not_found", "unsupported_file_type":
				continue
			case "":
			default:
				return code
			}
			view, code := s.mediaReviewView(ctx, auth, check, item)
			if code != "" {
				return code
			}
			if !view.Manual || view.CanApprove {
				page.add(view)
			}
		}
		if len(checks) < 64 {
			break
		}
	}
	return ""
}

func reviewableEncoding(check store.MediaCheck) bool {
	return check.Kind == store.MediaKindEncode && check.State == "reported" && check.Report != nil && check.Report.Assessment == nil
}

func (s *Server) mediaReviewView(ctx context.Context, auth requestAuth, check store.MediaCheck, item store.VideoAsset) (automaticMediaView, string) {
	view := automaticMediaView{RootID: check.RootID, mediaCheckView: mediaCheckResponse(check),
		Path: item.Path, SourceBytes: item.SizeBytes, Manual: !check.AutomaticReview()}
	opt := s.mediaFilters.Options().Resolve(check.RootID, item.Path)
	view.fillPolicy(check, opt)
	if view.Manual {
		view.Retention = new(int)
	}
	if !reviewableEncoding(check) {
		return view, ""
	}
	out, err := s.store.GetMediaOutput(ctx, check)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		return view, "storage_failure"
	}
	if err == nil && out.State == "verified" {
		// Manual entries are counted only while their existing private output
		// can be opened with its verified identity.
		if view.Manual {
			if s.settingsAllowed(auth) && check.Owner == auth.principal.ID {
				h, e := s.store.OutputHold(ctx, check.ID, check.AttemptID)
				if e == nil {
					d, _ := s.discardPlan(h)
					if d.Placed {
						if j, e := s.store.SavedMediaJob(ctx, check.RootID, check.ID); e == nil {
							if _, out, ok := mediaPlacementReceipt(j); ok {
								d.SavedPath = out.TargetPath
							}
						}
					}
					view.Discard = &d
				}
			}
			file, code := s.openVerifiedVideoOutput(check.ID, check.AttemptID, out)
			if code != "" {
				if view.Discard == nil || view.Discard.Reason != "ready" {
					return view, ""
				}
			} else {
				file.Close()
			}
		}
		view.OutputBytes = out.SizeBytes
		view.LowSavings = belowMinimum(opt, item.SizeBytes, out.SizeBytes)
		view.CanNotify = !view.Manual && s.settingsAllowed(auth) && s.reviewRecipient(opt, check.Report.Outcome != "decoded" || view.LowSavings) != ""
		view.CanApprove = check.Report.Outcome == "decoded" || check.Report.Outcome == "needs_review"
	}
	review, err := s.store.ReadMediaReview(ctx, check.ID)
	if err != nil {
		return view, "storage_failure"
	}
	view.Decision = review.Decision
	if !view.Manual && out.State == "verified" {
		view.ReviewMail, view.MailStamp, _ = s.store.ReadMediaReviewMail(ctx, check.ID, out.Version)
	}
	if !view.CanNotify || review.Decision != "" {
		view.CanNotify, view.MailStamp = false, 0
	}
	placement, err := s.store.LatestMediaPlacement(ctx, auth.principal.ID, check.RootID, check.ID)
	if errors.Is(err, store.ErrNotFound) && check.AutomaticReview() {
		placement, err = s.store.LatestMediaPlacement(ctx, store.AutomaticPlacementOwner, check.RootID, check.ID)
	}
	if err == nil {
		view.Placement = &placement
	} else if !errors.Is(err, store.ErrNotFound) {
		return view, "storage_failure"
	}
	return view, ""
}

func (s *Server) reviewedMediaAccess(w http.ResponseWriter, r *http.Request, ctx context.Context, rootID string) (requestAuth, store.MediaCheck, store.MediaOutput, store.VideoAsset, bool) {
	auth, _, ok := s.mediaManagerAccess(w, r, rootID)
	empty := store.MediaOutput{}
	source := store.VideoAsset{}
	if !ok {
		return auth, store.MediaCheck{}, empty, source, false
	}
	check, err := s.store.MediaReviewCheck(ctx, rootID, r.PathValue("id"), auth.principal.ID)
	if err != nil {
		mediaCheckFailure(w, r, err)
		return auth, check, empty, source, false
	}
	if !reviewableEncoding(check) || !check.AutomaticReview() && check.Report.Outcome != "decoded" && check.Report.Outcome != "needs_review" {
		fail(w, r, "media_output_not_ready")
		return auth, check, empty, source, false
	}
	root, release, err := s.openRoot(ctx, auth.principal, rootID)
	if err != nil {
		fail(w, r, files.Code(err))
		return auth, check, empty, source, false
	}
	defer release()
	source, code := s.mediaReviewSource(ctx, check, root)
	if code != "" {
		fail(w, r, code)
		return auth, check, empty, source, false
	}
	out, err := s.store.GetMediaOutput(ctx, check)
	if err != nil || out.State != "verified" {
		fail(w, r, "media_output_not_ready")
		return auth, check, empty, source, false
	}
	return auth, check, out, source, true
}

func (s *Server) mediaReviewDetails(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := files.Deadline(r.Context())
	defer cancel()
	auth, check, out, source, ok := s.reviewedMediaAccess(w, r, ctx, r.URL.Query().Get("root"))
	if !ok {
		return
	}
	if check.AutomaticReview() {
		file, code := s.openVerifiedVideoOutput(check.ID, check.AttemptID, out)
		if code != "" {
			fail(w, r, code)
			return
		}
		file.Close()
	}
	view, code := s.mediaReviewView(ctx, auth, check, source)
	if code != "" {
		fail(w, r, code)
		return
	}
	if view.OutputBytes == 0 {
		fail(w, r, "media_output_not_ready")
		return
	}
	if !s.videoManagementActive(auth, check.RootID) {
		fail(w, r, "permission_denied")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	send(w, http.StatusOK, view)
}

func (s *Server) previewAutomaticMedia(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	timer := time.AfterFunc(30*time.Second, cancel)
	defer timer.Stop()
	r = r.WithContext(ctx)
	rootID := r.URL.Query().Get("root")
	auth, check, out, _, ok := s.reviewedMediaAccess(w, r, ctx, rootID)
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
	auth, check, out, _, ok := s.reviewedMediaAccess(w, r, ctx, input.Root)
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
	if !body.Confirm || body.Stamp <= 0 || s.config.MediaVerification == nil {
		fail(w, r, "invalid_request")
		return
	}
	ctx, cancel := files.Deadline(r.Context())
	defer cancel()
	_, check, out, _, ok := s.reviewedMediaAccess(w, r, ctx, body.Root)
	if !ok {
		return
	}
	if s.mailDestination(ctx, check) == "" {
		fail(w, r, "precondition_failed")
		return
	}
	file, code := s.openVerifiedVideoOutput(check.ID, check.AttemptID, out)
	if code != "" {
		fail(w, r, "precondition_failed")
		return
	}
	file.Close()
	err := s.store.RetryReviewMail(ctx, store.MediaReviewMail{TaskID: check.ID, OutputVersion: out.Version, CreatedMS: body.Stamp}, time.Now().UnixMilli())
	if err != nil {
		fail(w, r, "precondition_failed")
		return
	}
	send(w, 200, map[string]bool{"queued": true})
}
