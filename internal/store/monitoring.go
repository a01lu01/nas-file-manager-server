package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/a01lu01/nas-file-manager-server/internal/config"
)

type MonitorState struct {
	RootID                string
	Revision              string
	RunID                 string
	State                 string
	WatchCount            int
	PendingCount          int
	GapCount              int64
	OverflowCount         int64
	CoalescedCount        int64
	QueueDroppedCount     int64
	KernelOverflowCount   int64
	HistoryDroppedCount   int64
	EventQueueDepth       int
	DroppedCount          int64
	ScannedEntries        int64
	ReconciliationPending bool
	ScanPaused            bool
	GapCode               string
	ErrorCode             string
	UpdatedMS             int64
}

type MonitorCandidate struct {
	ID            string
	RootID        string
	Revision      string
	Path          string
	Identity      string
	Version       string
	SizeBytes     int64
	ModifiedMS    int64
	ObservedMS    int64
	StableSinceMS int64
	State         string
	Signal        string
	ErrorCode     string
	Inspection    *MonitorInspection `json:",omitempty"`
}

func (s *Store) LoadMonitorState(ctx context.Context, root string) (MonitorState, error) {
	var body string
	err := s.db.QueryRowContext(ctx, "SELECT record_json FROM monitor_roots WHERE root_id=?", root).Scan(&body)
	if errors.Is(err, sql.ErrNoRows) {
		return MonitorState{}, ErrNotFound
	}
	if err != nil {
		return MonitorState{}, err
	}
	var state MonitorState
	err = json.Unmarshal([]byte(body), &state)
	return state, err
}

func (s *Store) SaveMonitorBatch(ctx context.Context, state MonitorState, items []MonitorCandidate, changes []MonitorChange, policy config.FileMonitoring) (int64, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	for _, item := range items {
		if item.RootID != state.RootID || item.Revision != state.Revision || item.ID == "" {
			return 0, errors.New("invalid_monitor_candidate")
		}
		if item.State == "awaiting_verification" {
			previous, err := scanMonitorCandidate(tx.QueryRowContext(ctx, `SELECT record_json FROM monitor_candidates WHERE id=?`, item.ID))
			if err != nil && !errors.Is(err, ErrNotFound) {
				return 0, err
			}
			if err == nil && previous.RootID == item.RootID && previous.Revision == item.Revision && previous.Identity == item.Identity &&
				previous.Version == item.Version && previous.SizeBytes == item.SizeBytes && previous.ModifiedMS == item.ModifiedMS {
				item.Inspection = previous.Inspection
			}
		} else {
			item.Inspection = nil
		}
		body, err := json.Marshal(item)
		if err != nil {
			return 0, err
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO monitor_candidates(id,root_id,revision,path,updated_ms,record_json) VALUES(?,?,?,?,?,?)
		 ON CONFLICT(id) DO UPDATE SET path=excluded.path,updated_ms=excluded.updated_ms,record_json=excluded.record_json`, item.ID, item.RootID, item.Revision, item.Path, item.ObservedMS, string(body))
		if err != nil {
			return 0, err
		}
		if err = applyVideoObservation(ctx, tx, item); err != nil {
			return 0, err
		}
	}
	result, err := tx.ExecContext(ctx, `DELETE FROM monitor_candidates WHERE root_id=? AND id IN
	 (SELECT id FROM monitor_candidates WHERE root_id=? ORDER BY updated_ms DESC,id DESC LIMIT -1 OFFSET ?)`, state.RootID, state.RootID, policy.MaxCandidates)
	if err != nil {
		return 0, err
	}
	dropped, err := result.RowsAffected()
	if err != nil {
		return 0, err
	}
	if dropped > 0 {
		state.DroppedCount += dropped
		state.ReconciliationPending = true
		state.GapCode = "candidate_limit"
	}
	var videoCursor videoEventCursor
	if len(changes) > 0 {
		videoCursor, err = loadVideoEventCursor(ctx, tx, state)
		if err != nil {
			return 0, err
		}
	}
	cursorChanged := false
	for _, change := range changes {
		if change.ID == "" || change.RootID != state.RootID || change.Revision != state.Revision || change.RunID == "" {
			return 0, errors.New("invalid_monitor_change")
		}
		if change.RunSequence > 0 && change.RunID != state.RunID {
			return 0, errors.New("invalid_monitor_change")
		}
		body, err := json.Marshal(change)
		if err != nil {
			return 0, err
		}
		result, err := tx.ExecContext(ctx, `INSERT INTO monitor_changes(id,root_id,revision,observed_ms,record_json) VALUES(?,?,?,?,?) ON CONFLICT(id) DO NOTHING`, change.ID, change.RootID, change.Revision, change.ObservedMS, string(body))
		if err != nil {
			return 0, err
		}
		count, err := result.RowsAffected()
		if err != nil {
			return 0, err
		}
		if count > 0 && (change.RunSequence == 0 || change.RunSequence > videoCursor.Sequence) {
			if err = applyVideoChange(ctx, tx, change); err != nil {
				return 0, err
			}
			if change.RunSequence > videoCursor.Sequence {
				videoCursor.Sequence = change.RunSequence
				cursorChanged = true
			}
		}
	}
	if cursorChanged {
		if err = saveVideoEventCursor(ctx, tx, state.RootID, videoCursor); err != nil {
			return 0, err
		}
	}
	if err := pruneMonitorChanges(ctx, tx, state.RootID, policy, time.Now()); err != nil {
		return 0, err
	}
	body, err := json.Marshal(state)
	if err != nil {
		return 0, err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO monitor_roots(root_id,record_json) VALUES(?,?) ON CONFLICT(root_id) DO UPDATE SET record_json=excluded.record_json`, state.RootID, string(body))
	if err != nil {
		return 0, err
	}
	return dropped, tx.Commit()
}

func (s *Store) ListMonitorCandidates(ctx context.Context, root, revision string, before int64, beforeID string, limit int) ([]MonitorCandidate, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT record_json FROM monitor_candidates WHERE root_id=? AND revision=?
	 AND (?=0 OR updated_ms<? OR (updated_ms=? AND id<?)) ORDER BY updated_ms DESC,id DESC LIMIT ?`, root, revision, before, before, before, beforeID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := []MonitorCandidate{}
	for rows.Next() {
		var body string
		if err = rows.Scan(&body); err != nil {
			return nil, err
		}
		var item MonitorCandidate
		if err = json.Unmarshal([]byte(body), &item); err != nil {
			return nil, err
		}
		result = append(result, item)
	}
	return result, rows.Err()
}

func (s *Store) MonitorCandidatesAt(ctx context.Context, root, revision, name string, descendants bool, limit int) ([]MonitorCandidate, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT record_json FROM monitor_candidates WHERE root_id=? AND revision=? AND (path=? OR (? AND instr(path,?)=1)) LIMIT ?`, root, revision, name, descendants, name+"/", limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var result []MonitorCandidate
	for rows.Next() {
		var body string
		if err = rows.Scan(&body); err != nil {
			return nil, err
		}
		var item MonitorCandidate
		if err = json.Unmarshal([]byte(body), &item); err != nil {
			return nil, err
		}
		result = append(result, item)
	}
	return result, rows.Err()
}

func (s *Store) ConfirmedPublication(ctx context.Context, root, revision, identity, version string) (string, error) {
	var owner string
	err := s.db.QueryRowContext(ctx, `SELECT owner FROM upload_events WHERE root_id=? AND root_revision=? AND object_id=? AND version=? ORDER BY sequence DESC LIMIT 1`, root, revision, eventObject(revision, identity), version).Scan(&owner)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return owner, err
}
