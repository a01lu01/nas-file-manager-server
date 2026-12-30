package server

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/a01lu01/nas-file-manager-server/internal/config"
	"github.com/a01lu01/nas-file-manager-server/internal/files"
	"github.com/a01lu01/nas-file-manager-server/internal/store"
)

type mediaAssessmentContract struct {
	Criteria       config.VideoCriteria `json:"criteria,omitzero"`
	Early          bool                 `json:"early,omitempty"`
	RuleRevision   string               `json:"rule_revision"`
	SkipBitrateBPS int64                `json:"skip_bitrate_bps"`
}

func (s *Server) mediaAssessmentScope(root string) (store.MediaAssessmentScope, bool) {
	rule := s.config.FileMonitoring.AutomaticMediaFor(root)
	state, monitored := s.monitor.Status(root)
	if rule == nil || !monitored {
		return store.MediaAssessmentScope{}, false
	}
	plan := s.mediaFilters.Options()
	rootScope := store.MediaAssessmentScope{SinceMS: s.mediaSince[root], RootID: root, RootRevision: state.Revision}
	dirs := []string{rule.Directory}
	if plan != nil {
		for _, f := range plan.Folders {
			if f.Root == root && f.Directory != rule.Directory && config.InsideMedia(rule.Directory, f.Directory) {
				dirs = append(dirs, f.Directory)
			}
		}
	}
	// Removed overrides keep a cutoff until the next historical batch. Otherwise
	// returning to an automatic parent could retroactively process old recordings.
	for key := range s.mediaSince {
		if dir, ok := strings.CutPrefix(key, root+"/"); ok && dir != rule.Directory && config.InsideMedia(rule.Directory, dir) && !slices.Contains(dirs, dir) {
			dirs = append(dirs, dir)
		}
	}
	slices.Sort(dirs[1:])
	var parts []store.MediaAssessmentScope
	var signature string
	for _, dir := range dirs {
		scope := rootScope
		policy := *rule
		policy.Directory = dir
		opt := plan.Resolve(root, dir)
		opt.Apply(&policy)
		scope.Policy = &policy
		scope.Rule = policy
		scope.RuleRevision = policy.Revision()
		scope.ManualOnly = policy.Dispatch == "manual" && !s.mediaFilters.Assess(root)
		if opt.Mode != nil {
			scope.ManualOnly = *opt.Mode == "manual"
		}
		scope.NoHistory = opt.History != nil && !*opt.History
		scope.Early = config.Flag(opt.Early)
		if registry := s.fleet.registry.Load(); registry != nil {
			for _, p := range registry.Presets {
				if p.MediaEncodingProfile == policy.Profile {
					scope.Target = store.TargetMetrics{Encoder: p.Settings.Encoder, FPS: p.Settings.MaxFPS, Short: p.Settings.MaxShortEdge}
				}
			}
		}
		for _, child := range dirs {
			if dir != child && config.InsideMedia(dir, child) {
				scope.Children = append(scope.Children, child)
			}
		}
		if dir != rule.Directory {
			scope.SinceMS = max(scope.SinceMS, s.mediaSince[root+"/"+dir])
		}
		signature += scope.RuleRevision + strconv.FormatInt(scope.SinceMS, 10) + strconv.FormatBool(scope.ManualOnly)
		parts = append(parts, scope)
	}
	if len(parts) > 1 {
		for i := range parts {
			parts[i].ScopeRevision = config.KeyHash(signature)
			parts[i].ScopeSince = rootScope.SinceMS
		}
	}
	out := parts[0]
	out.Variants = parts[1:]
	return out, true
}

func (s *Server) mediaAssessmentScopes(worker config.MediaVerificationWorker, profiles []store.MediaEncodingProfile, automaticEncoding bool) []store.MediaAssessmentScope {
	var allowed []store.MediaAssessmentScope
	for _, root := range worker.RootIDs {
		scope, ok := s.mediaAssessmentScope(root)
		if !ok {
			continue
		}
		for _, part := range append([]store.MediaAssessmentScope{scope}, scope.Variants...) {
			scope := part
			if (scope.Rule.Dispatch != "automatic" || automaticEncoding && s.mediaOutput != nil) &&
				slices.Contains(profiles, scope.Rule.Profile) {
				allowed = append(allowed, scope)
			}
		}
	}
	return allowed
}

func scopeMatchesAssessment(scope store.MediaAssessmentScope, check store.MediaCheck) bool {
	input := check.Inputs.Assessment
	if input == nil || scope.RootID != check.RootID || scope.RootRevision != check.Inputs.Source.RootRevision {
		return false
	}
	if input.Policy == nil {
		// Legacy checks already carry the accepted profile and bitrate, but no
		// saved size filter. Revalidate the live subtree on every source open.
		return validVideoToken(input.RuleRevision, 64) && input.SkipBitrateBPS > 0 && check.Inputs.Profile.Valid()
	}
	// A lease pins thresholds and profile, never authorization or directory access.
	return input.Policy.Revision() == input.RuleRevision && input.Policy.Profile == check.Inputs.Profile &&
		config.InsideMedia(scope.Rule.Directory, input.Policy.Directory) && input.Policy.SkipBitrateBPS == input.SkipBitrateBPS
}

// Root IDs alone are insufficient when only a subtree has been authorized.
func (s *Server) mediaPathsAllowed(root string, names ...string) bool {
	if w, ok := s.mediaWatch(root); ok && w.DisableMonitoring {
		for _, name := range names {
			if !s.mediaOperation(root, name, "encoding") {
				return false
			}
		}
		return w.MediaReadable && !w.DisableEncoding
	}
	rule := s.config.FileMonitoring.VideoRegistrationFor(root)
	if rule == nil || rule.ManagedPrefix == "" {
		return !s.watchTemplateTarget(root) || s.explicitMediaRoot(root)
	}
	for _, name := range names {
		if _, err := files.Path(name, false); err != nil || !rule.Managed(name) || !sharePathAllowed(name) {
			return false
		}
	}
	return true
}

func (s *Server) explicitMediaRoot(root string) bool {
	if m := s.config.MediaVerification; m != nil {
		for _, w := range m.Workers {
			if slices.Contains(w.RootIDs, root) {
				return true
			}
		}
	}
	return false
}

func (s *Server) withinMediaTask(check store.MediaCheck) bool {
	if check.Kind == store.MediaKindEncode && !s.mediaOperation(check.RootID, check.Inputs.Source.Path, "encoding") {
		return false
	}
	if check.Inputs.Assessment != nil {
		scope, ok := s.mediaAssessmentScope(check.RootID)
		return ok && scopeMatchesAssessment(scope, check)
	}
	if check.Kind == store.MediaKindVerify && !s.mediaPathsAllowed(check.RootID, check.Inputs.Candidate.Path) {
		return false
	}
	return s.mediaPathsAllowed(check.RootID, check.Inputs.Source.Path)
}

func (s *Server) mediaTaskAccess(check store.MediaCheck) string {
	if !s.withinMediaTask(check) {
		return "media_check_lease_lost"
	}
	if check.Inputs.Assessment != nil {
		scope, ok := s.mediaAssessmentScope(check.RootID)
		if !ok || !scopeMatchesAssessment(scope, check) {
			return "media_check_lease_lost"
		}
		return ""
	}
	if _, ok := s.mediaOwner(check); !ok {
		return "media_check_owner_unavailable"
	}
	return ""
}

func (s *Server) openAssessmentSource(ctx context.Context, check store.MediaCheck) (files.File, string) {
	scope, enabled := s.mediaAssessmentScope(check.RootID)
	if !enabled || !scopeMatchesAssessment(scope, check) {
		return nil, "media_check_lease_lost"
	}
	source := check.Inputs.Source
	item, err := s.store.GetMonitorCandidate(ctx, check.RootID, source.RootRevision, check.Inputs.Assessment.CandidateID)
	if errors.Is(err, store.ErrNotFound) {
		return nil, "source_changed"
	}
	if err != nil {
		return nil, "storage_failure"
	}
	rule := scope.Rule
	if saved := check.Inputs.Assessment.Policy; saved != nil {
		rule = *saved
	} else {
		rule.MinBytes = 1
		rule.MaxBytes = 0
	}
	if !scope.Rule.IncludesPath(item.Path) || !item.MediaReady || item.Identity != source.Identity || item.Version != source.Version ||
		item.SizeBytes != source.SizeBytes || !rule.Includes(item.Path, item.SizeBytes) || !s.mediaPathsAllowed(check.RootID, item.Path) || !sharePathAllowed(item.Path) {
		return nil, "source_changed"
	}
	file, err := s.monitor.OpenVersion(item)
	if err != nil {
		return nil, files.Code(err)
	}
	return file, ""
}

func (s *Server) reportMediaAssessment(w http.ResponseWriter, r *http.Request, ctx context.Context, auth requestAuth, check store.MediaCheck, result store.MediaAssessment) {
	if code := s.mediaTaskAccess(check); code != "" {
		fail(w, r, code)
		return
	}
	if check.State != "reported" {
		active, stop := context.WithDeadline(ctx, time.UnixMilli(check.LeaseExpiresMS))
		defer stop()
		file, code := s.openAssessmentSource(active, check)
		if code != "" {
			fail(w, r, code)
			return
		}
		file.Close()
		ctx = active
	}
	if current, ok := s.mediaWorker(auth); !ok || !slices.Contains(current.RootIDs, check.RootID) {
		fail(w, r, "permission_denied")
		return
	}
	saved, err := s.store.SaveMediaAssessment(ctx, check.ID, check.WorkerID, check.AttemptID, result, time.Now().UnixMilli())
	if err != nil {
		mediaCheckFailure(w, r, err)
		return
	}
	s.rememberInput(saved)
	send(w, http.StatusOK, mediaCheckResponse(saved))
}

func (s *Server) mediaHistory(w http.ResponseWriter, r *http.Request) {
	if !s.settingsAccess(w, r) {
		return
	}
	var body struct {
		Root      string `json:"root"`
		Page      int    `json:"page,omitempty"`
		Confirm   bool   `json:"confirm,omitempty"`
		Directory string `json:"directory"`
		Action    string `json:"action"`
		Proof     string `json:"proof"`
	}
	if !decode(w, r, &body) {
		return
	}
	scope, ok := s.mediaAssessmentScope(body.Root)
	dir, err := files.Path(body.Directory, true)
	if !ok || !s.mediaRootConfigured(body.Root) || err != nil || !slices.Contains([]string{"start", "start_page", "preview", "stop", "pause", "resume", "discover", "cancel_scan"}, body.Action) {
		fail(w, r, "invalid_request")
		return
	}
	if body.Action == "start" || body.Action == "start_page" || body.Action == "resume" || body.Action == "discover" {
		state, online := s.monitor.Status(body.Root)
		raw, e := s.store.ReadSettings(r.Context())
		if !online || state.State != "watching" || state.GapCode != "" || e != nil || config.KeyHash(raw) != s.settingsRevision {
			fail(w, r, "precondition_failed")
			return
		}
	}
	ctx, cancel := files.Deadline(r.Context())
	defer cancel()
	if body.Action == "discover" || body.Action == "cancel_scan" {
		result, e := s.monitor.DiscoverHistory(ctx, scope, dir, body.Proof, body.Action == "cancel_scan")
		if e != nil {
			if errors.Is(e, store.ErrQueueFull) {
				fail(w, r, "queue_full")
			} else {
				fail(w, r, "precondition_failed")
			}
			return
		}
		send(w, 200, result)
		return
	}
	result, err := s.store.HistoryPage(ctx, scope, dir, body.Action, body.Proof, body.Page, body.Confirm)
	if errors.Is(err, store.ErrConflict) {
		fail(w, r, "precondition_failed")
		return
	}
	if err != nil {
		fail(w, r, "storage_failure")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	send(w, 200, result)
}
