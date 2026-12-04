package server

import (
	"context"
	"errors"
	"path"

	"github.com/a01lu01/nas-file-manager-server/internal/files"
	"github.com/a01lu01/nas-file-manager-server/internal/store"
)

// recordingSources uses names only to suggest possible sources. Output and
// source entries still go through the same read and local identity checks as
// regular monitoring results.
func (s *Server) recordingSources(ctx context.Context, root *files.Root, state store.MonitorState, outputID string, before int64, beforeID string) ([]store.MonitorCandidate, string) {
	policy := s.config.FileMonitoring.VideoRegistrationFor(state.RootID)
	if policy == nil {
		return nil, "capability_unavailable"
	}
	output, err := s.store.GetMonitorCandidate(ctx, state.RootID, state.Revision, outputID)
	if errors.Is(err, store.ErrNotFound) {
		return nil, "not_found"
	}
	if err != nil {
		return nil, "storage_failure"
	}
	stems := policy.SourceStems(output.Path)
	if len(stems) == 0 || output.Recording == nil {
		return nil, "not_found"
	}
	if _, err := files.Path(output.Path, false); err != nil {
		return nil, "not_found"
	}
	observed, err := s.monitor.Current(output)
	if err != nil || observed.Directory || observed.Identity != output.Identity {
		return nil, "not_found"
	}
	if observed.Version != output.Version {
		return nil, "source_changed"
	}
	file, current, err := root.OpenRegular(output.Path)
	if err != nil {
		return nil, files.Code(err)
	}
	file.Close()
	if current.Size != observed.Size || current.ModifiedMS != observed.ModifiedMS {
		return nil, "source_changed"
	}
	if _, err := videoParent(root, path.Dir(output.Path)); err != nil {
		return nil, files.Code(err)
	}
	items, err := s.store.ListRecordingSources(ctx, output, stems, before, beforeID, 100)
	if err != nil {
		return nil, "storage_failure"
	}
	return items, ""
}
