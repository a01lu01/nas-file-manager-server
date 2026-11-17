package server

import (
	"context"
	"encoding/hex"
	"errors"
	"net/http"
	"time"

	"github.com/a01lu01/nas-file-manager-server/internal/files"
	"github.com/a01lu01/nas-file-manager-server/internal/media"
	"github.com/a01lu01/nas-file-manager-server/internal/store"
)

type inspectionView struct {
	media.Result
	Revision  int   `json:"revision"`
	CheckedMS int64 `json:"checked_ms"`
}

func inspectionReady(item store.MonitorCandidate, observed, readable files.Info) bool {
	return item.State == "awaiting_verification" && observed.Version == item.Version && observed.Identity == item.Identity &&
		observed.Size == item.SizeBytes && readable.Size == item.SizeBytes &&
		observed.ModifiedMS == item.ModifiedMS && readable.ModifiedMS == item.ModifiedMS
}

func currentInspection(item store.MonitorCandidate, observed, readable files.Info) *inspectionView {
	inspection := item.Inspection
	if inspection == nil || !inspectionReady(item, observed, readable) || inspection.Revision != media.InspectionRevision ||
		inspection.LocalVersion != observed.Version || inspection.ReadVersion != readable.Version {
		return nil
	}
	return &inspectionView{Result: inspection.Result, Revision: inspection.Revision, CheckedMS: inspection.CheckedMS}
}

func (s *Server) inspectCandidate(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Root    string `json:"root_id"`
		Version string `json:"version"`
	}
	if !decode(w, r, &input) {
		return
	}
	auth, state, ok := s.monitorAccess(w, r, input.Root)
	if !ok {
		return
	}
	id := r.PathValue("id")
	if _, err := hex.DecodeString(id); err != nil || len(id) != 64 || len(input.Version) != 64 {
		fail(w, r, "invalid_request")
		return
	}
	if _, err := hex.DecodeString(input.Version); err != nil {
		fail(w, r, "invalid_request")
		return
	}
	select {
	case s.inspectionSlot <- struct{}{}:
		defer func() { <-s.inspectionSlot }()
	default:
		fail(w, r, "queue_full")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	item, err := s.store.GetMonitorCandidate(ctx, state.RootID, state.Revision, id)
	if err != nil {
		code := "storage_failure"
		if errors.Is(err, store.ErrNotFound) {
			code = "not_found"
		}
		fail(w, r, code)
		return
	}
	if item.State != "awaiting_verification" {
		fail(w, r, "candidate_not_ready")
		return
	}
	observed, err := s.monitor.Current(item)
	if err != nil || observed.Directory || observed.Identity != item.Identity || observed.Version != item.Version {
		fail(w, r, "source_changed")
		return
	}
	root, release, err := s.openRoot(ctx, auth.principal, state.RootID)
	if err != nil {
		fail(w, r, files.Code(err))
		return
	}
	defer release()
	file, info, err := root.OpenRegular(item.Path)
	if err != nil {
		fail(w, r, files.Code(err))
		return
	}
	defer file.Close()
	if info.Version != input.Version {
		fail(w, r, "precondition_failed")
		return
	}
	if info.Size != item.SizeBytes || info.ModifiedMS != item.ModifiedMS {
		fail(w, r, "source_changed")
		return
	}
	unchanged := func() string {
		if ctx.Err() != nil {
			return files.Code(ctx.Err())
		}
		if !s.active(auth, state.RootID, "read") {
			return "permission_denied"
		}
		local, err := s.monitor.Current(item)
		if err != nil || local.Identity != item.Identity || local.Version != item.Version {
			return "source_changed"
		}
		current, err := root.Stat(item.Path)
		if err != nil {
			return files.Code(err)
		}
		held, err := file.Stat()
		if err != nil {
			return files.Code(err)
		}
		if current.Identity != info.Identity || current.Version != info.Version || files.Describe(held).Version != info.Version {
			return "source_changed"
		}
		return ""
	}
	if cached := currentInspection(item, observed, info); cached != nil {
		if code := unchanged(); code != "" {
			fail(w, r, code)
			return
		}
		send(w, http.StatusOK, map[string]any{"inspection": cached, "cached": true})
		return
	}
	result, err := media.Inspect(ctx, file)
	if err != nil {
		fail(w, r, files.Code(err))
		return
	}
	if code := unchanged(); code != "" {
		fail(w, r, code)
		return
	}
	inspection := store.MonitorInspection{
		LocalVersion: item.Version, ReadVersion: info.Version, Revision: media.InspectionRevision,
		CheckedMS: time.Now().UnixMilli(), Result: result,
	}
	if err = s.store.SaveMonitorInspection(ctx, item, inspection); err != nil {
		code := "storage_failure"
		if errors.Is(err, store.ErrConflict) || errors.Is(err, store.ErrNotFound) {
			code = "source_changed"
		} else if ctx.Err() != nil {
			code = files.Code(ctx.Err())
		}
		fail(w, r, code)
		return
	}
	send(w, http.StatusOK, map[string]any{"inspection": inspectionView{Result: result, Revision: inspection.Revision, CheckedMS: inspection.CheckedMS}, "cached": false})
}
