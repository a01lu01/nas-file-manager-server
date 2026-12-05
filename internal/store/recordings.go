package store

import (
	"context"
	"encoding/json"

	"github.com/a01lu01/nas-file-manager-server/internal/config"
)

// RecordingDiscovery reserves a video ID while a monitored file is observed.
// It is never proof of a playable container, a completed write, or a grant.
type RecordingDiscovery struct {
	ID       string
	RunID    string
	GapCount int64
}

func eligibleRecording(item MonitorCandidate) bool {
	return (item.State == "writing" || item.State == "awaiting_verification") && item.Identity != "" && item.Version != "" &&
		config.RecordingExtension(item.Path) != ""
}

func recordVideoDiscovery(state MonitorState, item, previous MonitorCandidate, sameObject, sameVersion bool) *RecordingDiscovery {
	recording := &RecordingDiscovery{RunID: state.RunID, GapCount: state.GapCount}
	if old := previous.Recording; old != nil && sameObject {
		sameWrite := previous.State == "writing" && previous.Path == item.Path &&
			old.RunID == state.RunID && old.GapCount == state.GapCount
		if sameVersion || sameWrite {
			recording.ID = old.ID
		}
	}
	if recording.ID == "" {
		recording.ID = ID()
	}
	return recording
}

// ListRecordingSources looks up exact relative stems. Extension comparison
// alone is case-insensitive. The caller still verifies current access and
// object identity through the relevant filesystem before exposing results.
func (s *Store) ListRecordingSources(ctx context.Context, output MonitorCandidate, stems []string, before int64, beforeID string, limit int) ([]MonitorCandidate, error) {
	wanted, err := json.Marshal(stems)
	if err != nil {
		return nil, err
	}
	rows, err := s.db.QueryContext(ctx, `SELECT record_json FROM monitor_candidates INDEXED BY monitor_recording_stems
	 WHERE root_id=? AND revision=? AND id<>?
	 AND lower(substr(path,-4)) IN ('.mov','.mp4')
	 AND substr(path,1,length(path)-4) IN (SELECT value FROM json_each(?))
	 AND (?=0 OR updated_ms<? OR (updated_ms=? AND id<?))
	 ORDER BY updated_ms DESC,id DESC LIMIT ?`,
		output.RootID, output.Revision, output.ID, string(wanted), before, before, before, beforeID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []MonitorCandidate{}
	for rows.Next() {
		item, err := scanMonitorCandidate(rows)
		if err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return items, rows.Err()
}
