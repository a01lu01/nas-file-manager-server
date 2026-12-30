package server

import (
	"context"
	"crypto/subtle"
	"encoding/hex"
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

const mediaLeaseDuration = 2 * time.Minute
const mediaRangeLimit = 8 << 20

type mediaCheckView struct {
	Targets         []string                   `json:"target_nodes,omitempty"`
	TaskNumber      string                     `json:"task_number,omitempty"`
	ID              string                     `json:"id"`
	VideoID         string                     `json:"video_id"`
	ReplacementID   string                     `json:"replacement_id,omitempty"`
	MappingRevision int64                      `json:"mapping_revision"`
	State           string                     `json:"state"`
	Attempts        int                        `json:"attempts"`
	UpdatedMS       int64                      `json:"updated_ms"`
	Report          *mediaReportSummary        `json:"report,omitempty"`
	Kind            string                     `json:"kind"`
	Profile         store.MediaEncodingProfile `json:"profile,omitzero"`
	Assessment      *mediaAssessmentContract   `json:"assessment,omitempty"`
}

type mediaInputView struct {
	Bytes     int64  `json:"size_bytes"`
	Version   string `json:"version"`
	MediaType string `json:"media_type"`
}

func mediaCheckResponse(check store.MediaCheck) mediaCheckView {
	view := mediaCheckView{TaskNumber: check.TaskNumber, ID: check.ID, VideoID: check.VideoID, ReplacementID: check.ReplacementID, MappingRevision: check.MappingRevision,
		State: check.State, Attempts: check.Attempts, UpdatedMS: check.UpdatedMS, Kind: check.Kind, Profile: check.Inputs.Profile}
	if check.Inputs.TargetBindings != "" {
		view.Targets = strings.Split(check.Inputs.TargetBindings, ",")
	}
	if assessment := check.Inputs.Assessment; assessment != nil {
		view.ReplacementID = ""
		view.Assessment = &mediaAssessmentContract{RuleRevision: assessment.RuleRevision, SkipBitrateBPS: assessment.SkipBitrateBPS, Early: assessment.Early}
		if assessment.Policy != nil {
			view.Assessment.Criteria = assessment.Policy.Criteria
		}
	}
	if report := check.Report; report != nil {
		view.Report = &mediaReportSummary{report.Outcome, report.Observations, report.Evidence.FailedInput, report.Evidence.FailureCode, report.ReceivedMS}
	}
	return view
}

func mediaInputResponse(asset store.VideoAsset) mediaInputView {
	return mediaInputView{asset.SizeBytes, asset.ReadVersion, asset.MediaType}
}

func mediaCheckFailure(w http.ResponseWriter, r *http.Request, err error) {
	code := "storage_failure"
	switch {
	case errors.Is(err, store.ErrMediaCheckActive):
		code = "media_check_active"
	case errors.Is(err, store.ErrMediaLeaseLost):
		code = "media_check_lease_lost"
	case errors.Is(err, store.ErrMediaCheckUnavailable):
		code = "media_check_unavailable"
	case errors.Is(err, store.ErrMediaReportInvalid):
		code = "media_report_invalid"
	case errors.Is(err, store.ErrMediaReportConflict):
		code = "media_report_conflict"
	case errors.Is(err, store.ErrMediaOutputChanged):
		code = "media_output_changed"
	case errors.Is(err, store.ErrConflict):
		code = "conflict"
	case errors.Is(err, store.ErrNotFound):
		code = "not_found"
	case errors.Is(err, store.ErrQueueFull):
		code = "queue_full"
	case errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded):
		code = files.Code(err)
	}
	fail(w, r, code)
}

func (s *Server) mediaWorker(auth requestAuth) (config.MediaVerificationWorker, bool) {
	if s.config.MediaVerification == nil || auth.token != "" || auth.principal.Kind != "worker" {
		return config.MediaVerificationWorker{}, false
	}
	current, ok := s.credential(auth.principal.ID)
	expected, _ := hex.DecodeString(current.KeySHA256)
	if !ok || !current.Enabled || current.Kind != "worker" || len(expected) != 32 || subtle.ConstantTimeCompare(auth.hash[:], expected) != 1 {
		return config.MediaVerificationWorker{}, false
	}
	worker, exists := s.configuredWorker(current.ID)
	if !exists || s.fleet.registry.Load().Policies[current.ID].State == "disabled" {
		return config.MediaVerificationWorker{}, false
	}
	return worker, true
}

func (s *Server) mediaRootConfigured(rootID string) bool {
	if s.config.MediaVerification != nil {
		for _, worker := range s.config.MediaVerification.Workers {
			if slices.Contains(s.workerScope(worker), rootID) {
				return true
			}
		}
	}
	return false
}

func (s *Server) mediaManagerAccess(w http.ResponseWriter, r *http.Request, rootID string) (requestAuth, store.MonitorState, bool) {
	auth, state, ok := s.videoAccess(w, r, rootID)
	if !ok {
		return auth, state, false
	}
	if !s.videoManagementActive(auth, rootID) {
		fail(w, r, "permission_denied")
		return auth, state, false
	}
	if id := r.PathValue("id"); id != "" && !validVideoToken(id, 32) {
		fail(w, r, "invalid_request")
		return auth, state, false
	}
	if !s.mediaRootConfigured(rootID) {
		fail(w, r, "capability_unavailable")
		return auth, state, false
	}
	return auth, state, true
}

func (s *Server) queueMediaCheck(w http.ResponseWriter, r *http.Request) {
	var input struct {
		RootID        string `json:"root_id"`
		ReplacementID string `json:"replacement_id"`
		Revision      int64  `json:"mapping_revision"`
	}
	if !decode(w, r, &input) {
		return
	}
	auth, state, ok := s.mediaManagerAccess(w, r, input.RootID)
	if !ok {
		return
	}
	key := r.Header.Get("Idempotency-Key")
	if len(key) < 8 || len(key) > 128 || input.Revision < 1 || !validVideoToken(input.ReplacementID, 32) {
		fail(w, r, "invalid_request")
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
	if !source.sourceReady {
		fail(w, r, "video_location_unavailable")
		return
	}
	replacement, err := s.store.LatestVideoReplacement(ctx, input.RootID, source.video.ID)
	if errors.Is(err, store.ErrNotFound) || err == nil && (replacement.ID != input.ReplacementID || replacement.State != store.VideoReplacementPending) {
		fail(w, r, "media_check_candidate_required")
		return
	}
	if err != nil {
		mediaCheckFailure(w, r, err)
		return
	}
	output, code := s.checkedReplacementOutput(ctx, auth, source, replacement)
	if code != "" {
		fail(w, r, code)
		return
	}
	if !s.mediaPathsAllowed(input.RootID, source.checkedAsset.Path, output.Path) || !s.videoManagementActive(auth, input.RootID) {
		fail(w, r, "permission_denied")
		return
	}
	check, created, err := s.store.QueueMediaCheck(ctx, auth.principal.ID, key, source.video, replacement,
		store.MediaCheckInputs{Source: source.checkedAsset, Candidate: output}, time.Now().UnixMilli())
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

func (s *Server) getMediaCheck(w http.ResponseWriter, r *http.Request) {
	root := r.URL.Query().Get("root")
	auth, _, ok := s.mediaManagerAccess(w, r, root)
	if !ok {
		return
	}
	ctx, cancel := files.Deadline(r.Context())
	defer cancel()
	check, err := s.store.LatestMediaCheck(ctx, auth.principal.ID, root, r.PathValue("id"), time.Now().UnixMilli())
	if errors.Is(err, store.ErrNotFound) {
		send(w, http.StatusOK, map[string]any{"check": nil})
		return
	}
	if err != nil {
		mediaCheckFailure(w, r, err)
		return
	}
	send(w, http.StatusOK, map[string]mediaCheckView{"check": mediaCheckResponse(check)})
}

func (s *Server) cancelMediaCheck(w http.ResponseWriter, r *http.Request) {
	var input struct {
		RootID string `json:"root_id"`
	}
	if !decode(w, r, &input) {
		return
	}
	auth, _, ok := s.mediaManagerAccess(w, r, input.RootID)
	if !ok {
		return
	}
	id := r.PathValue("check")
	if !validVideoToken(id, 32) {
		fail(w, r, "invalid_request")
		return
	}
	check, err := s.store.CancelMediaCheck(r.Context(), auth.principal.ID, input.RootID, r.PathValue("id"), id, time.Now().UnixMilli())
	if err != nil {
		mediaCheckFailure(w, r, err)
		return
	}
	send(w, http.StatusOK, mediaCheckResponse(check))
}

func (s *Server) mediaOwner(check store.MediaCheck) (config.Principal, bool) {
	principal, ok := s.owner(check.Owner)
	return principal, ok && permitted(principal, check.RootID, "read") && permitted(principal, check.RootID, "list") &&
		permitted(principal, check.RootID, config.VideoManage)
}

func (s *Server) mediaWorkerAccess(w http.ResponseWriter, r *http.Request) (requestAuth, config.MediaVerificationWorker, bool) {
	auth, ok := s.authenticate(w, r)
	if !ok {
		return requestAuth{}, config.MediaVerificationWorker{}, false
	}
	worker, ok := s.mediaWorker(auth)
	if ok && nodeProtocol(worker) {
		p := s.fleet.registry.Load().Policies[worker.PrincipalID]
		ok = p.State != "disabled" && p.ID != "" && (worker.NodeProtocol != "managed" || p.ID == r.Header.Get("X-NFM-Node-ID"))
	}
	if !ok {
		fail(w, r, "permission_denied")
	}
	return auth, worker, ok
}

// Worker budgets describe payload bytes, excluding its disk reserve, other
// slots and local metadata. A missing header keeps older workers compatible.
func fitsMediaBudget(check store.MediaCheck, budget int64) bool {
	if budget < 0 {
		return true
	}
	source, second := check.Inputs.Source.SizeBytes, check.Inputs.Candidate.SizeBytes
	if check.Kind == store.MediaKindEncode {
		second = source
	}
	return source > 0 && source <= budget && second >= 0 && second <= budget-source
}

func limitMediaScopes(scopes []store.MediaAssessmentScope, budget int64) []store.MediaAssessmentScope {
	if budget < 0 {
		return scopes
	}
	// Narrow only this query. The configured rule revision stays unchanged.
	eligible := scopes[:0]
	for _, scope := range scopes {
		limit := budget
		if scope.Rule.Dispatch == "automatic" {
			limit /= 2
		}
		if limit < 1 || limit < scope.Rule.MinBytes {
			continue
		}
		if scope.Rule.MaxBytes == 0 || scope.Rule.MaxBytes > limit {
			scope.Rule.MaxBytes = limit
		}
		eligible = append(eligible, scope)
	}
	return eligible
}

func workerBudget(r *http.Request) (int64, bool) {
	value := r.Header.Get("X-NFM-Work-Bytes")
	if value == "" {
		return -1, true
	}
	n, err := strconv.ParseInt(value, 10, 64)
	return n, err == nil && n >= 0
}

func (s *Server) claimMediaCheck(w http.ResponseWriter, r *http.Request) {
	auth, worker, ok := s.mediaWorkerAccess(w, r)
	var input struct {
		Profiles          []store.MediaEncodingProfile `json:"profiles,omitempty"`
		Assessments       bool                         `json:"assessments,omitempty"`
		AutomaticEncoding bool                         `json:"automatic_encoding,omitempty"`
		PreferredCheckID  string                       `json:"preferred_check_id,omitempty"`
	}
	if !ok || !decode(w, r, &input) {
		return
	}
	if len(input.Profiles) > 16 || slices.ContainsFunc(input.Profiles, func(p store.MediaEncodingProfile) bool { return !p.Valid() }) || (input.PreferredCheckID != "" && !validVideoToken(input.PreferredCheckID, 32)) {
		fail(w, r, "invalid_request")
		return
	}
	kinds, ok := readWorkerKinds(w, r)
	if !ok {
		return
	}
	budget, valid := workerBudget(r)
	if !valid {
		fail(w, r, "invalid_request")
		return
	}
	grant, ready := s.admission(worker, time.Now())
	if !ready || nodeProtocol(worker) && budget <= 0 {
		w.Header().Set("Retry-After", "5")
		w.WriteHeader(204)
		return
	}
	if nodeProtocol(worker) {
		budget = min(budget, *grant.snapshot.Report.Budget)
		if worker.NodeProtocol == "managed" {
			input.Profiles = slices.DeleteFunc(input.Profiles, func(p config.MediaEncodingProfile) bool { return grant.profile(p) == nil })
		}
		input.Assessments = input.Assessments && grant.snapshot.Report.Intake == "auto"
	}
	input.Assessments = input.Assessments && kinds.allows(grant, "assessment")
	input.AutomaticEncoding = input.AutomaticEncoding && kinds.allows(grant, "automatic_encoding")
	var scopes []store.MediaAssessmentScope
	if input.Assessments && input.PreferredCheckID == "" {
		scopes = limitMediaScopes(s.mediaAssessmentScopes(worker, input.Profiles, input.AutomaticEncoding), budget)
		modern := r.Header.Get("X-NFM-Video-Policy") == "1"
		scopes = slices.DeleteFunc(scopes, func(v store.MediaAssessmentScope) bool {
			return v.Rule.Criteria != (config.VideoCriteria{}) && (!modern || v.Target.Encoder == "")
		})
		for i := range scopes {
			scopes[i].Early = scopes[i].Early && modern
		}
	}
	now := time.Now()
	limit := max(1, s.config.MediaVerification.MaxNodeLeases)
	if nodeProtocol(worker) {
		limit = min(limit, grant.snapshot.Report.Slots)
	}
	preferPeer := s.preferredInputs(worker.PrincipalID, now)
	waiting := false
	eligible := func(candidate store.MediaCheck) bool {
		if !targetsMatch(candidate, grant.policy) {
			return false
		}
		kind := workerCheckKind(candidate)
		if !s.withinMediaTask(candidate) || !kinds.allows(grant, kind) || !slices.Contains(worker.RootIDs, candidate.RootID) || !fitsMediaBudget(candidate, budget) {
			return false
		}
		if candidate.Inputs.TargetBindings == "" && input.PreferredCheckID == "" && preferPeer(candidate) {
			waiting = true
			return false
		}
		if candidate.Inputs.Assessment != nil {
			if a := candidate.Inputs.Assessment; r.Header.Get("X-NFM-Video-Policy") != "1" && (a.Early || a.Policy != nil && a.Policy.Criteria != (config.VideoCriteria{})) {
				return false
			}
			return (input.PreferredCheckID != "" || input.Assessments) && slices.Contains(input.Profiles, candidate.Inputs.Profile) &&
				(candidate.Kind != store.MediaKindEncode || (input.PreferredCheckID != "" || input.AutomaticEncoding) && s.mediaOutput != nil)
		}
		if candidate.Kind == store.MediaKindEncode && (s.mediaOutput == nil || !slices.Contains(input.Profiles, candidate.Inputs.Profile)) {
			return false
		}
		_, allowed := s.mediaOwner(candidate)
		return allowed
	}
	var check store.MediaCheck
	var err error
	s.fleet.intake.RLock()
	if !s.acceptingClaims(auth, worker) {
		s.fleet.intake.RUnlock()
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if input.PreferredCheckID != "" {
		check, err = s.store.ClaimMediaCheckByID(r.Context(), worker.PrincipalID, limit, input.PreferredCheckID,
			now.UnixMilli(), now.Add(mediaLeaseDuration).UnixMilli(), eligible)
	} else {
		check, err = s.store.ClaimMediaCheck(r.Context(), worker.PrincipalID, limit,
			now.UnixMilli(), now.Add(mediaLeaseDuration).UnixMilli(), eligible)
	}
	if err == nil && check.ID == "" && input.PreferredCheckID == "" && len(scopes) != 0 {
		check, err = s.store.ClaimNewMediaAssessment(r.Context(), worker.PrincipalID, limit, scopes,
			now.UnixMilli(), now.Add(mediaLeaseDuration).UnixMilli())
	}
	s.fleet.intake.RUnlock()
	if err != nil {
		mediaCheckFailure(w, r, err)
		return
	}
	if current, ok := s.mediaWorker(auth); !ok || check.ID != "" && !slices.Contains(current.RootIDs, check.RootID) {
		fail(w, r, "permission_denied")
		return
	}
	if check.ID == "" {
		if waiting {
			w.Header().Set("Retry-After", "6")
		} else {
			w.Header().Set("Retry-After", "30")
		}
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if code := s.mediaTaskAccess(check); code != "" {
		fail(w, r, code)
		return
	}
	result := map[string]any{"check": mediaCheckResponse(check), "attempt_id": check.AttemptID,
		"lease_expires_ms": check.LeaseExpiresMS, "max_range_bytes": mediaRangeLimit,
		"source": mediaInputResponse(check.Inputs.Source)}
	if check.Kind == store.MediaKindVerify {
		result["candidate"] = mediaInputResponse(check.Inputs.Candidate)
	}
	if worker.NodeProtocol == "managed" {
		result["dispatch"] = grant.dispatch(r.Context(), s, check)
	}
	send(w, http.StatusOK, result)
}

func (s *Server) verifyMediaLease(ctx context.Context, auth requestAuth, worker config.MediaVerificationWorker, id, attempt string) (store.MediaCheck, string) {
	check, err := s.store.MediaCheckLease(ctx, id, worker.PrincipalID, attempt, time.Now().UnixMilli())
	if err != nil {
		if errors.Is(err, store.ErrMediaLeaseLost) {
			return store.MediaCheck{}, "media_check_lease_lost"
		}
		if ctx.Err() != nil {
			return store.MediaCheck{}, files.Code(ctx.Err())
		}
		return store.MediaCheck{}, "storage_failure"
	}
	if current, ok := s.mediaWorker(auth); !ok || !slices.Contains(current.RootIDs, check.RootID) {
		return store.MediaCheck{}, "permission_denied"
	}
	if code := s.mediaTaskAccess(check); code != "" {
		return store.MediaCheck{}, code
	}
	return check, ""
}

func (s *Server) renewMediaCheck(w http.ResponseWriter, r *http.Request) {
	auth, worker, ok := s.mediaWorkerAccess(w, r)
	if !ok {
		return
	}
	var input struct {
		AttemptID string `json:"attempt_id"`
	}
	if !decode(w, r, &input) {
		return
	}
	id := r.PathValue("id")
	if !validVideoToken(id, 32) || !validVideoToken(input.AttemptID, 32) {
		fail(w, r, "invalid_request")
		return
	}
	if _, code := s.verifyMediaLease(r.Context(), auth, worker, id, input.AttemptID); code != "" {
		fail(w, r, code)
		return
	}
	s.fleet.intake.RLock()
	if _, ok := s.mediaWorker(auth); !ok {
		s.fleet.intake.RUnlock()
		fail(w, r, "permission_denied")
		return
	}
	now := time.Now()
	expiry, err := s.store.RenewMediaCheck(r.Context(), id, worker.PrincipalID, input.AttemptID,
		now.UnixMilli(), now.Add(mediaLeaseDuration).UnixMilli())
	s.fleet.intake.RUnlock()
	if err != nil {
		mediaCheckFailure(w, r, err)
		return
	}
	send(w, http.StatusOK, map[string]int64{"lease_expires_ms": expiry})
}
