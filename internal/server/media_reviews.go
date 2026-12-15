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
	if p.status != "" && group != p.status || p.search != "" && !strings.Contains(strings.ToLower(v.Path), p.search) {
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
		checks, err := s.store.AutomaticMediaPage(ctx, rootID, 64, offset)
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
			item, allowed, err := s.automaticSource(ctx, check, root)
			if err != nil {
				return files.Code(err)
			}
			if !allowed {
				continue
			}
			view := automaticMediaView{RootID: rootID, mediaCheckView: mediaCheckResponse(check), Path: item.Path, SourceBytes: item.SizeBytes}
			opt := s.mediaFilters.Options().Resolve(rootID, item.Path)
			view.fillPolicy(check, opt)
			if check.Kind == store.MediaKindEncode && check.State == "reported" && check.Report != nil && check.Report.Assessment == nil {
				out, err := s.store.GetMediaOutput(ctx, check)
				if err == nil && out.State == "verified" {
					view.OutputBytes = out.SizeBytes
					view.LowSavings = belowMinimum(opt, item.SizeBytes, out.SizeBytes)
					view.CanNotify = s.reviewRecipient(opt, check.Report.Outcome != "decoded" || view.LowSavings) != ""
					view.CanApprove = check.Report.Outcome == "decoded" || check.Report.Outcome == "needs_review"
				}
				if err != nil && !errors.Is(err, store.ErrNotFound) {
					return "storage_failure"
				}
				review, err := s.store.ReadMediaReview(ctx, check.ID)
				if err != nil {
					return "storage_failure"
				}
				view.Decision = review.Decision
				if review.Decision == "" {
					view.ReviewMail, view.MailStamp, _ = s.store.ReadMediaReviewMail(ctx, check.ID)
				}
				placement, err := s.store.LatestMediaPlacement(ctx, auth.principal.ID, rootID, check.ID)
				if err == nil {
					view.Placement = &placement
				}
				if err != nil && !errors.Is(err, store.ErrNotFound) {
					return "storage_failure"
				}
			}
			page.add(view)
		}
		if len(checks) < 64 {
			break
		}
	}
	return ""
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
	if !body.Confirm || body.Stamp <= 0 || s.config.MediaVerification == nil {
		fail(w, r, "invalid_request")
		return
	}
	ctx, cancel := files.Deadline(r.Context())
	defer cancel()
	_, check, out, ok := s.reviewedMediaAccess(w, r, ctx, body.Root)
	if !ok {
		return
	}
	if s.mailDestination(ctx, check) == "" {
		fail(w, r, "precondition_failed")
		return
	}
	err := s.store.RetryReviewMail(ctx, store.MediaReviewMail{TaskID: check.ID, OutputVersion: out.Version, CreatedMS: body.Stamp}, time.Now().UnixMilli())
	if err != nil {
		fail(w, r, "precondition_failed")
		return
	}
	send(w, 200, map[string]bool{"queued": true})
}
