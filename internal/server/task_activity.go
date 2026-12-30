package server

import (
	"cmp"
	"context"
	"net/http"
	"slices"

	"github.com/a01lu01/nas-file-manager-server/internal/store"
)

type taskActivityView struct {
	TaskNumber     string `json:"task_number,omitempty"`
	ID             string `json:"id"`
	Kind           string `json:"kind"`
	State          string `json:"state"`
	Label          string `json:"label,omitempty"`
	Path           string `json:"path,omitempty"`
	Protocol       string `json:"protocol,omitempty"`
	ErrorCode      string `json:"error_code,omitempty"`
	CleanupError   string `json:"cleanup_error_code,omitempty"`
	ExpectedSize   *int64 `json:"expected_size,omitempty"`
	ScannedEntries *int64 `json:"scanned_entries,omitempty"`
	UpdatedMS      int64  `json:"updated_ms"`
	OtherAccount   bool   `json:"other_account,omitempty"`
}

func (s *Server) listTaskActivity(w http.ResponseWriter, r *http.Request) {
	auth, ok := s.authenticate(w, r)
	if !ok {
		return
	}
	if auth.principal.Kind == "worker" {
		fail(w, r, "permission_denied")
		return
	}
	items, err := s.taskActivity(r.Context(), auth)
	if err != nil {
		fail(w, r, "storage_failure")
		return
	}
	send(w, http.StatusOK, map[string]any{"items": items})
}

func (s *Server) taskActivity(ctx context.Context, auth requestAuth) ([]taskActivityView, error) {
	administrator := s.settingsAllowed(auth)
	items := []taskActivityView{}
	var administrationRoots, mediaRoots []string
	for _, root := range s.config.Roots {
		if !s.active(auth, root.ID, "list") || !s.active(auth, root.ID, "read") {
			continue
		}
		if administrator {
			administrationRoots = append(administrationRoots, root.ID)
		}
		if s.videoManagementActive(auth, root.ID) && s.mediaRootConfigured(root.ID) {
			mediaRoots = append(mediaRoots, root.ID)
		}
		state, ok := s.monitor.Status(root.ID)
		if !ok {
			continue
		}
		phase := state.State
		switch {
		case state.ScanPaused:
			phase = "monitor_scan_paused"
		case phase == "initializing" || phase == "reconciling":
			phase = "monitor_" + phase
		case phase == "degraded":
			phase = "monitor_degraded"
		case state.ReconciliationPending:
			phase = "queued"
		default:
			continue
		}
		items = append(items, taskActivityView{
			TaskNumber: state.TaskNumber, ID: "monitor:" + root.ID, Kind: "monitor_scan", State: phase, Label: s.taskRootLabel(root.ID),
			UpdatedMS: state.UpdatedMS, ErrorCode: state.ErrorCode, ScannedEntries: &state.ScannedEntries,
		})
	}

	records, err := s.store.ListTaskActivity(ctx, auth.principal.ID, administrationRoots)
	if err != nil {
		return nil, err
	}
	for _, record := range records {
		row := taskActivityView{
			TaskNumber: record.TaskNumber, ID: record.ID, Kind: record.Kind, State: record.State, Label: s.taskRootLabel(record.RootID),
			Path: record.Path, Protocol: record.Protocol, ErrorCode: record.ErrorCode, CleanupError: record.CleanupError,
			UpdatedMS: record.UpdatedMS, OtherAccount: record.OtherAccount,
		}
		if !record.OtherAccount {
			row.ExpectedSize = &record.ExpectedSize
		}
		items = append(items, row)
	}

	media, err := s.store.ListManualMediaChecks(ctx, auth.principal.ID, mediaRoots, administrator)
	if err != nil {
		return nil, err
	}
	for _, task := range media {
		phase, code := task.State, ""
		if task.State == "reported" && task.Report != nil {
			switch task.Report.Outcome {
			case "input_failed":
				phase, code = "failed", task.Report.Evidence.FailureCode
			case "needs_review":
				phase = "needs_review"
			default:
				phase = "completed"
			}
		}
		items = append(items, taskActivityView{
			TaskNumber: task.TaskNumber, ID: task.ID, Kind: "media_" + task.Kind, State: phase, Label: s.taskRootLabel(task.RootID), ErrorCode: code,
			UpdatedMS: task.UpdatedMS, OtherAccount: task.Owner != auth.principal.ID,
		})
	}

	derivatives, err := s.store.ListGalleryDerivatives(ctx, auth.principal.ID)
	if err != nil {
		return nil, err
	}
	for _, record := range derivatives {
		if !s.active(auth, record.RootID, "read") {
			continue
		}
		phase := record.State
		if phase == "ready" {
			phase = "completed"
		}
		kind := "gallery_image"
		if record.Variant == store.HEIFExport {
			kind = "heif_export"
		}
		items = append(items, taskActivityView{TaskNumber: record.TaskNumber, ID: record.ID, Kind: kind, State: phase, Path: record.Path,
			Label: s.taskRootLabel(record.RootID), UpdatedMS: record.UpdatedMS})
	}
	for _, gallery := range s.indexedGalleries(auth, "") {
		key := galleryQueueKey{auth.principal.ID, gallery.Scope}
		s.galleryQueue.mu.Lock()
		status := s.galleryQueue.status[key]
		s.galleryQueue.mu.Unlock()
		var phase string
		var updatedMS int64
		switch {
		case status.pending && !status.startedAt.IsZero():
			phase, updatedMS = "running", status.startedAt.UnixMilli()
		case status.pending:
			phase, updatedMS = "queued", status.queuedAt.UnixMilli()
		case !status.failedAt.IsZero():
			phase, updatedMS = "failed", status.failedAt.UnixMilli()
		default:
			checkpoint, err := s.store.GalleryIndex(ctx, key.owner, key.scope)
			updatedMS, status.number = checkpoint.UpdatedMS, checkpoint.Number
			if err != nil {
				return nil, err
			}
			if updatedMS == 0 {
				continue
			}
			phase = "completed"
		}
		items = append(items, taskActivityView{
			TaskNumber: status.number, ID: "gallery:" + gallery.ID, Kind: "gallery_scan", State: phase, ErrorCode: status.failure, Label: gallery.Label, UpdatedMS: updatedMS,
		})
	}

	slices.SortFunc(items, func(a, b taskActivityView) int {
		if a.UpdatedMS != b.UpdatedMS {
			return cmp.Compare(b.UpdatedMS, a.UpdatedMS)
		}
		return cmp.Compare(a.ID, b.ID)
	})
	return items, nil
}

func (s *Server) taskRootLabel(rootID string) string {
	if root, ok := s.definition(rootID); ok && root.Label != "" {
		return root.Label
	}
	return rootID
}
