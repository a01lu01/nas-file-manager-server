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

type mediaReportSummary struct {
	Outcome      string   `json:"outcome"`
	Observations []string `json:"observations"`
	FailedInput  string   `json:"failed_input,omitempty"`
	FailureCode  string   `json:"failure_code,omitempty"`
	ReceivedMS   int64    `json:"received_ms"`
}

func (s *Server) reportMediaCheck(w http.ResponseWriter, r *http.Request) {
	auth, worker, ok := s.mediaWorkerAccess(w, r)
	if !ok {
		return
	}
	var input struct {
		Attempt    string                 `json:"attempt_id"`
		Report     *store.MediaReport     `json:"report"`
		Assessment *store.MediaAssessment `json:"assessment"`
	}
	if !decode(w, r, &input) {
		return
	}
	id := r.PathValue("id")
	if !validVideoToken(id, 32) || !validVideoToken(input.Attempt, 32) || r.URL.RawQuery != "" ||
		(input.Report == nil) == (input.Assessment == nil) {
		fail(w, r, "invalid_request")
		return
	}
	ctx, cancel := files.Deadline(r.Context())
	defer cancel()
	check, err := s.store.MediaReportAttempt(ctx, id, worker.PrincipalID, input.Attempt, time.Now().UnixMilli())
	if err != nil {
		mediaCheckFailure(w, r, err)
		return
	}
	if !slices.Contains(worker.RootIDs, check.RootID) {
		fail(w, r, "permission_denied")
		return
	}
	if (input.Assessment != nil && check.Inputs.Assessment == nil) ||
		(input.Assessment == nil && check.Kind == store.MediaKindAssess) {
		fail(w, r, "media_report_invalid")
		return
	}
	if input.Report != nil && input.Report.Backend != "" && worker.NodeProtocol != "managed" {
		fail(w, r, "media_report_invalid")
		return
	}
	if input.Assessment != nil {
		s.reportMediaAssessment(w, r, ctx, auth, check, *input.Assessment)
		return
	}
	if check.State != "reported" {
		active, stop := context.WithDeadline(ctx, time.UnixMilli(check.LeaseExpiresMS))
		defer stop()
		if code := s.recheckMediaEvidence(active, check, *input.Report); code != "" {
			fail(w, r, code)
			return
		}
		ctx = active
	}
	if current, ok := s.mediaWorker(auth); !ok || !slices.Contains(current.RootIDs, check.RootID) {
		fail(w, r, "permission_denied")
		return
	}
	opt, observedPath, allowed := s.reviewOptions(ctx, check)
	notify := allowed && s.reviewRecipient(opt, true) != ""
	issuesOnly := config.Flag(opt.NotifyOnlyIssues) && !belowMinimum(opt, check.Inputs.Source.SizeBytes, input.Report.Candidate.SizeBytes)
	placement := s.automaticPlacement(check, *input.Report, opt, observedPath)
	saved, err := s.store.SaveMediaReportWithEffects(ctx, id, worker.PrincipalID, input.Attempt, *input.Report, time.Now().UnixMilli(),
		store.MediaReportEffects{Notify: notify, IssuesOnly: issuesOnly,
			AutoSave: placement, PlacementLimit: s.config.MaxQueuedJobs})
	if err != nil {
		mediaCheckFailure(w, r, err)
		return
	}
	if placement != nil {
		s.wakeJobs()
	}
	s.rememberInput(saved)
	send(w, http.StatusOK, mediaCheckResponse(saved))
}

func (s *Server) recheckMediaEvidence(ctx context.Context, check store.MediaCheck, report store.MediaReport) string {
	if check.Inputs.Assessment != nil {
		file, code := s.openAssessmentSource(ctx, check)
		if code != "" {
			return code
		}
		file.Close()
	} else {
		owner, ok := s.mediaOwner(check)
		if !ok {
			return "media_check_owner_unavailable"
		}
		root, release, err := s.openRoot(ctx, owner, check.RootID)
		if err != nil {
			return files.Code(err)
		}
		defer release()
		inputs := []store.VideoAsset{check.Inputs.Source}
		if check.Kind == store.MediaKindVerify {
			inputs = append(inputs, check.Inputs.Candidate)
		}
		for _, asset := range inputs {
			file, code := s.openMediaInput(ctx, root, asset)
			if code != "" {
				return code
			}
			file.Close()
		}
	}
	if check.Kind == store.MediaKindEncode && report.FailedInput != "source" {
		output, err := s.store.GetMediaOutput(ctx, check)
		if errors.Is(err, store.ErrNotFound) {
			return "media_output_not_ready"
		}
		if err != nil {
			return "storage_failure"
		}
		file, code := s.openReadyOutput(check, output)
		if code != "" {
			return code
		}
		file.Close()
	}
	return s.mediaTaskAccess(check)
}
