package server

import (
	"encoding/hex"
	"errors"
	"net/http"
	"path"
	"strconv"
	"strings"

	"github.com/a01lu01/nas-file-manager-server/internal/config"
	"github.com/a01lu01/nas-file-manager-server/internal/files"
	"github.com/a01lu01/nas-file-manager-server/internal/store"
)

type monitoringView struct {
	RootID                string `json:"root_id"`
	State                 string `json:"state"`
	WatchCount            int    `json:"watch_count"`
	PendingCount          int    `json:"pending_count"`
	GapCount              int64  `json:"gap_count"`
	OverflowCount         int64  `json:"overflow_count"`
	CoalescedCount        int64  `json:"coalesced_count"`
	QueueDroppedCount     int64  `json:"queue_dropped_count"`
	KernelOverflowCount   int64  `json:"kernel_overflow_count"`
	HistoryDroppedCount   int64  `json:"history_dropped_count"`
	EventQueueDepth       int    `json:"event_queue_depth"`
	DroppedCount          int64  `json:"dropped_count"`
	ScannedEntries        int64  `json:"scanned_entries"`
	ReconciliationPending bool   `json:"reconciliation_pending"`
	ScanPaused            bool   `json:"scan_paused"`
	GapCode               string `json:"gap_code,omitempty"`
	ErrorCode             string `json:"error_code,omitempty"`
	UpdatedMS             int64  `json:"updated_ms"`
}

func monitoringState(state store.MonitorState) monitoringView {
	return monitoringView{
		RootID: state.RootID, State: state.State, WatchCount: state.WatchCount,
		PendingCount: state.PendingCount, GapCount: state.GapCount,
		OverflowCount: state.OverflowCount, DroppedCount: state.DroppedCount,
		CoalescedCount: state.CoalescedCount, QueueDroppedCount: state.QueueDroppedCount,
		KernelOverflowCount: state.KernelOverflowCount, HistoryDroppedCount: state.HistoryDroppedCount,
		EventQueueDepth: state.EventQueueDepth,
		ScannedEntries:  state.ScannedEntries, ReconciliationPending: state.ReconciliationPending,
		ScanPaused: state.ScanPaused, GapCode: state.GapCode, ErrorCode: state.ErrorCode,
		UpdatedMS: state.UpdatedMS,
	}
}

func (s *Server) monitorAccess(w http.ResponseWriter, r *http.Request, root string) (requestAuth, store.MonitorState, bool) {
	auth, ok := s.authenticate(w, r)
	if !ok {
		return requestAuth{}, store.MonitorState{}, false
	}
	if auth.principal.Kind == "worker" || !permitted(auth.principal, root, "read") {
		fail(w, r, "permission_denied")
		return requestAuth{}, store.MonitorState{}, false
	}
	state, ok := s.monitor.Status(root)
	if !ok {
		fail(w, r, "capability_unavailable")
		return requestAuth{}, store.MonitorState{}, false
	}
	return auth, state, true
}

func (s *Server) monitoringStatus(w http.ResponseWriter, r *http.Request) {
	_, state, ok := s.monitorAccess(w, r, r.URL.Query().Get("root"))
	if !ok {
		return
	}
	send(w, http.StatusOK, monitoringState(state))
}

func (s *Server) resumeMonitoring(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Root string `json:"root_id"`
	}
	if !decode(w, r, &input) {
		return
	}
	_, state, ok := s.monitorAccess(w, r, input.Root)
	if !ok {
		return
	}
	if !state.ReconciliationPending {
		send(w, http.StatusOK, map[string]bool{"requested": false})
		return
	}
	s.monitor.Resume(input.Root)
	send(w, http.StatusAccepted, map[string]bool{"requested": true})
}

type candidateView struct {
	ID              string          `json:"id"`
	Path            string          `json:"path"`
	State           string          `json:"state"`
	Size            int64           `json:"size_bytes"`
	ModifiedMS      int64           `json:"modified_ms"`
	ObservedMS      int64           `json:"observed_ms"`
	Signal          string          `json:"signal"`
	Reason          string          `json:"reason,omitempty"`
	Version         string          `json:"version"`
	Uploader        string          `json:"uploader"`
	Inspection      *inspectionView `json:"inspection,omitempty"`
	InspectionReady bool            `json:"inspection_ready"`
	VideoID         string          `json:"video_id,omitempty"`
	VideoRevision   int64           `json:"video_revision,omitempty"`
	VideoState      string          `json:"video_state,omitempty"`
	RecordingID     string          `json:"recording_id,omitempty"`
}

func parseMonitorCursor(value string) (int64, string, bool) {
	if value == "" {
		return 0, "", true
	}
	parts := strings.Split(value, ":")
	if len(parts) != 2 || len(parts[1]) != 64 {
		return 0, "", false
	}
	stamp, err := strconv.ParseInt(parts[0], 10, 64)
	if err != nil || stamp < 1 {
		return 0, "", false
	}
	if _, err = hex.DecodeString(parts[1]); err != nil {
		return 0, "", false
	}
	return stamp, parts[1], true
}

func (s *Server) monitoringCandidates(w http.ResponseWriter, r *http.Request) {
	auth, state, ok := s.monitorAccess(w, r, r.URL.Query().Get("root"))
	if !ok {
		return
	}
	purpose := r.URL.Query().Get("purpose")
	if purpose != "" && purpose != "video_replacement" {
		fail(w, r, "invalid_request")
		return
	}
	forReplacement := purpose == "video_replacement"
	outputID := r.URL.Query().Get("recording_output_id")
	if outputID != "" {
		if forReplacement || !validVideoToken(outputID, 64) {
			fail(w, r, "invalid_request")
			return
		}
		if !s.active(auth, state.RootID, "list") {
			fail(w, r, "permission_denied")
			return
		}
	}
	videoID := r.URL.Query().Get("video_id")
	if videoID != "" && (!forReplacement || !validVideoToken(videoID, 32)) {
		fail(w, r, "invalid_request")
		return
	}
	if forReplacement && !s.videoManagementActive(auth, state.RootID) {
		fail(w, r, "permission_denied")
		return
	}
	filter, ok := recordFilter(w, r)
	if !ok {
		return
	}
	before, id, ok := parseMonitorCursor(r.URL.Query().Get("before"))
	if !ok {
		fail(w, r, "invalid_request")
		return
	}
	ctx, cancel := files.Deadline(r.Context())
	defer cancel()
	root, release, err := s.openRoot(ctx, auth.principal, state.RootID)
	if err != nil {
		fail(w, r, files.Code(err))
		return
	}
	defer release()
	var items []store.MonitorCandidate
	if outputID == "" {
		items, err = s.store.FilterMonitorCandidates(ctx, state.RootID, state.Revision, before, id, 100, filter)
		if err != nil {
			fail(w, r, "storage_failure")
			return
		}
	} else {
		var code string
		items, code = s.recordingSources(ctx, root, state, outputID, before, id)
		if code != "" {
			fail(w, r, code)
			return
		}
	}
	discoveryEnabled := s.config.FileMonitoring.VideoRegistrationFor(state.RootID) != nil
	visible := []candidateView{}
	next := ""
	more := false
	for index, item := range items {
		if !s.active(auth, state.RootID, "read") {
			fail(w, r, "permission_denied")
			return
		}
		if ctx.Err() != nil {
			fail(w, r, files.Code(ctx.Err()))
			return
		}
		next = strconv.FormatInt(item.ObservedMS, 10) + ":" + item.ID
		if forReplacement && config.RecordingExtension(item.Path) != ".mp4" {
			continue
		}
		if videoID != "" {
			kept, err := s.store.WasVideoOutputKept(ctx, videoID, item)
			if err != nil {
				fail(w, r, videoErrorCode(err))
				return
			}
			if kept {
				continue
			}
		}
		if _, err := files.Path(item.Path, false); err != nil {
			continue
		}
		observed, err := s.monitor.Current(item)
		if err != nil || observed.Directory || observed.Identity != item.Identity {
			continue
		}
		file, info, err := root.OpenRegular(item.Path)
		if err != nil {
			code := files.Code(err)
			if code != "not_found" && code != "permission_denied" && code != "unsupported_file_type" {
				fail(w, r, code)
				return
			}
			continue
		}
		file.Close()
		inspected := currentInspection(item, observed, info)
		settled := inspectionReady(item, observed, info)
		if forReplacement && !settled {
			continue
		}
		current := item.State
		reason := item.ErrorCode
		if info.Size != item.SizeBytes || info.ModifiedMS != item.ModifiedMS || observed.Version != item.Version {
			current = "writing"
			reason = "changed_since_observation"
		}
		if current == "missing" {
			current = "awaiting_verification"
			reason = "changed_since_observation"
		}
		uploader := "unknown"
		owner, err := s.store.ConfirmedPublication(ctx, state.RootID, root.Revision, info.Identity, info.Version)
		if err != nil {
			fail(w, r, "storage_failure")
			return
		}
		if owner != "" {
			current = "confirmed_upload"
			reason = ""
			uploader = "nfm_account"
			if owner == auth.principal.ID {
				uploader = "current_account"
			}
		}
		view := candidateView{ID: item.ID, Path: item.Path, State: current, Size: info.Size, ModifiedMS: info.ModifiedMS, ObservedMS: item.ObservedMS, Signal: item.Signal, Reason: reason, Version: info.Version, Uploader: uploader, Inspection: inspected, InspectionReady: settled}
		if settled && config.RecordingExtension(item.Path) != "" && permitted(auth.principal, state.RootID, "list") {
			video, err := s.store.VideoForObject(ctx, state.RootID, state.Revision, item.Identity, item.Version)
			if err != nil && !errors.Is(err, store.ErrNotFound) {
				fail(w, r, "storage_failure")
				return
			}
			if err == nil && video.Asset.ReadRevision == root.Revision && video.Asset.ReadIdentity == info.Identity && video.Asset.ReadVersion == info.Version {
				view.VideoID, view.VideoRevision, view.VideoState = video.ID, video.MappingRevision, video.Asset.State
			}
		}
		if view.VideoID == "" && discoveryEnabled && item.Recording != nil && permitted(auth.principal, state.RootID, "list") &&
			observed.Version == item.Version && observed.Size == info.Size && observed.ModifiedMS == info.ModifiedMS {
			view.RecordingID = item.Recording.ID
		}
		if outputID != "" && view.RecordingID == "" && view.VideoID == "" {
			continue
		}
		if forReplacement {
			if view.VideoID != "" {
				continue
			}
			if _, err := videoParent(root, path.Dir(item.Path)); err != nil {
				code := files.Code(err)
				if code != "not_found" && code != "permission_denied" && code != "unsupported_file_type" {
					fail(w, r, code)
					return
				}
				continue
			}
		}
		if !visibleRecordMatches(filter, view.State, view.Path) {
			continue
		}
		visible = append(visible, view)
		if len(visible) == 20 {
			more = index+1 < len(items) || len(items) == 100
			break
		}
	}
	if len(items) == 100 {
		more = true
	}
	if !more {
		next = ""
	}
	if (forReplacement && !s.videoManagementActive(auth, state.RootID)) ||
		(outputID != "" && (!s.active(auth, state.RootID, "read") || !s.active(auth, state.RootID, "list"))) {
		fail(w, r, "permission_denied")
		return
	}
	send(w, http.StatusOK, map[string]any{"candidates": visible, "next_before": next, "more": more})
}
