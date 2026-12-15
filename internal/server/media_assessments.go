package server

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"time"

	"github.com/a01lu01/nas-file-manager-server/internal/config"
	"github.com/a01lu01/nas-file-manager-server/internal/files"
	"github.com/a01lu01/nas-file-manager-server/internal/store"
)

type mediaAssessmentContract struct {
	RuleRevision   string `json:"rule_revision"`
	SkipBitrateBPS int64  `json:"skip_bitrate_bps"`
}

func (s *Server) mediaAssessmentScope(root string) (store.MediaAssessmentScope, bool) {
	rule := s.config.FileMonitoring.AutomaticMediaFor(root)
	state, monitored := s.monitor.Status(root)
	if rule == nil || !monitored {
		return store.MediaAssessmentScope{}, false
	}
	return store.MediaAssessmentScope{RootID: root, RootRevision: state.Revision, RuleRevision: rule.Revision(), Rule: *rule}, true
}

func (s *Server) mediaAssessmentScopes(worker config.MediaVerificationWorker, profiles []store.MediaEncodingProfile, automaticEncoding bool) []store.MediaAssessmentScope {
	var allowed []store.MediaAssessmentScope
	for _, root := range worker.RootIDs {
		scope, ok := s.mediaAssessmentScope(root)
		if ok && scope.Rule.Dispatch != "manual" &&
			(scope.Rule.Dispatch != "automatic" || automaticEncoding && s.mediaOutput != nil) &&
			slices.Contains(profiles, scope.Rule.Profile) {
			allowed = append(allowed, scope)
		}
	}
	return allowed
}

func scopeMatchesAssessment(scope store.MediaAssessmentScope, check store.MediaCheck) bool {
	input := check.Inputs.Assessment
	return input != nil && scope.RootID == check.RootID && scope.RootRevision == check.Inputs.Source.RootRevision &&
		scope.RuleRevision == input.RuleRevision && scope.Rule.Profile == check.Inputs.Profile
}

// Root IDs alone are insufficient when only a subtree has been authorized.
func (s *Server) mediaPathsAllowed(root string, names ...string) bool {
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
	if !item.MediaReady || item.Identity != source.Identity || item.Version != source.Version ||
		item.SizeBytes != source.SizeBytes || !scope.Rule.Includes(item.Path, item.SizeBytes) || !sharePathAllowed(item.Path) {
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
