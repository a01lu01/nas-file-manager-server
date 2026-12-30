package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"time"

	"github.com/a01lu01/nas-file-manager-server/internal/config"
)

type MonitorState struct {
	TaskNumber                                              string `json:",omitempty"`
	StartedMS, FirstWatchMS, RegisteredMS, VerifiedMS       int64
	PreviousComplete, WaitingDirectories, Restored, Checked int
	RunDropped, RunOverflows                                int64
	YieldReason                                             string
	SaveWaitUS, SaveWorkUS, SaveCommitUS                    int64
	RecoveryRequired                                        bool
	RootID                                                  string
	Revision                                                string
	RunID                                                   string
	State                                                   string
	WatchCount                                              int
	PendingCount                                            int
	GapCount                                                int64
	OverflowCount                                           int64
	CoalescedCount                                          int64
	QueueDroppedCount                                       int64
	KernelOverflowCount                                     int64
	HistoryDroppedCount                                     int64
	EventQueueDepth                                         int
	DroppedCount                                            int64
	ScannedEntries                                          int64
	ReconciliationPending                                   bool
	ScanPaused                                              bool
	GapCode                                                 string
	ErrorCode                                               string
	UpdatedMS                                               int64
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
	WriteClosed   bool `json:",omitempty"`
	ErrorCode     string
	Inspection    *MonitorInspection  `json:",omitempty"`
	Recording     *RecordingDiscovery `json:",omitempty"`
	// ReadVersion is supplied by the caller after checking its NAS handle.
	ReadVersion  string `json:"-"`
	FirstMediaMS int64  `json:",omitempty"`
	MediaReady   bool   `json:",omitempty"`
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
	return s.SaveMonitorMeasured(ctx, &state, items, changes, policy)
}

// SaveMonitorMeasured keeps progress-only writes independent of history size.
func (s *Store) SaveMonitorMeasured(ctx context.Context, sample *MonitorState, items []MonitorCandidate, changes []MonitorChange, policy config.FileMonitoring) (int64, error) {
	state := *sample
	start := time.Now()
	tx, err := s.db.BeginTx(ctx, nil)
	sample.SaveWaitUS = time.Since(start).Microseconds()
	work := time.Now()
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	registration := policy.VideoRegistrationFor(state.RootID)
	automatic := policy.AutomaticMediaFor(state.RootID)
	if registration != nil && registration.ManagedPrefix != "" && (len(changes) > 0 || len(items) > 0) {
		if _, err := tx.ExecContext(ctx, `DELETE FROM watch_removals WHERE root_id=? AND (run_id<>? OR gap<>? OR rowid IN
         (SELECT rowid FROM watch_removals WHERE root_id=? ORDER BY rowid DESC LIMIT -1 OFFSET 256))`, state.RootID, state.RunID, state.GapCount, state.RootID); err != nil {
			return 0, err
		}
	}
	prior := make(map[string]MonitorCandidate)
	for _, change := range changes {
		if change.Directory || !isRemoval(change) || !registration.Managed(change.OldPath) || config.RecordingExtension(change.OldPath) == "" {
			continue
		}
		old, err := scanMonitorCandidate(tx.QueryRowContext(ctx, `SELECT record_json FROM monitor_candidates
          WHERE root_id=? AND revision=? AND path=? AND json_extract(record_json,'$.State')!='missing' ORDER BY updated_ms DESC LIMIT 1`,
			state.RootID, state.Revision, change.OldPath))
		if err != nil && !errors.Is(err, ErrNotFound) {
			return 0, err
		}
		if err == nil {
			prior[change.ID] = old
		}
	}
	for _, item := range items {
		if item.RootID != state.RootID || item.Revision != state.Revision || item.ID == "" {
			return 0, errors.New("invalid_monitor_candidate")
		}
		discover := registration != nil && eligibleRecording(item)
		item.Recording = nil
		item.MediaReady = false
		item.FirstMediaMS = 0
		mediaPath := automatic != nil && automatic.IncludesPath(item.Path)
		if item.State != "awaiting_verification" {
			item.Inspection = nil
		}
		if discover || item.State == "awaiting_verification" || mediaPath {
			previous, err := scanMonitorCandidate(tx.QueryRowContext(ctx, `SELECT record_json FROM monitor_candidates WHERE id=?`, item.ID))
			if err != nil && !errors.Is(err, ErrNotFound) {
				return 0, err
			}
			sameObject := previous.RootID == item.RootID && previous.Revision == item.Revision && previous.Identity == item.Identity
			sameVersion := sameObject && previous.Version == item.Version && previous.SizeBytes == item.SizeBytes && previous.ModifiedMS == item.ModifiedMS
			if item.State == "awaiting_verification" && sameVersion {
				item.Inspection = previous.Inspection
			}
			if discover {
				item.Recording = recordVideoDiscovery(state, item, previous, sameObject, sameVersion)
			}
			if mediaPath {
				// Completion is evidence about a version, independent of current size filters.
				item.FirstMediaMS = item.ObservedMS
				if sameVersion {
					item.FirstMediaMS = previous.FirstMediaMS
					if item.FirstMediaMS == 0 {
						item.FirstMediaMS = previous.ObservedMS
					}
				}
			}
			if mediaPath && item.State == "awaiting_verification" {
				item.MediaReady, err = completedMediaObservation(ctx, tx, item, sameVersion && previous.MediaReady)
				if err != nil {
					return 0, err
				}
			}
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
	var dropped int64
	if len(items) > 0 {
		result, err := tx.ExecContext(ctx, `DELETE FROM monitor_candidates WHERE root_id=? AND id IN
	 (SELECT id FROM monitor_candidates WHERE root_id=? ORDER BY updated_ms DESC,id DESC LIMIT -1 OFFSET ?)`, state.RootID, state.RootID, policy.MaxCandidates)
		if err != nil {
			return 0, err
		}
		dropped, err = result.RowsAffected()
		if err != nil {
			return 0, err
		}
		if dropped > 0 {
			state.DroppedCount += dropped
			state.ReconciliationPending = true
			state.GapCode = "candidate_limit"
		}
	}
	var videoCursor videoEventCursor
	if len(changes) > 0 {
		videoCursor, err = loadVideoEventCursor(ctx, tx, state)
		if err != nil {
			return 0, err
		}
	}
	scoped := slices.ContainsFunc(policy.Roots, func(root config.MonitorRoot) bool {
		return root.RootID == state.RootID && len(root.WatchDirectories) != 0
	})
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
			if registration != nil && registration.ManagedPrefix != "" {
				if err = moveWatchedPath(ctx, tx, change); err != nil {
					return 0, err
				}
			}
			if err = moveReferences(ctx, tx, change, false); err != nil {
				return 0, err
			}
			if err = applyVideoChange(ctx, tx, change, scoped); err != nil {
				return 0, err
			}
			if registration != nil && registration.ManagedPrefix != "" {
				err = rememberWatchRemoval(ctx, tx, state, change, prior[change.ID], registration)
			} else {
				err = rememberAutomaticRemoval(ctx, tx, change, registration)
			}
			if err != nil {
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
	if len(changes) > 0 || state.State == "stopped" {
		if err := pruneMonitorChanges(ctx, tx, state.RootID, policy, time.Now()); err != nil {
			return 0, err
		}
	}
	body, err := json.Marshal(state)
	if err != nil {
		return 0, err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO monitor_roots(root_id,record_json) VALUES(?,?) ON CONFLICT(root_id) DO UPDATE SET record_json=excluded.record_json`, state.RootID, string(body))
	if err != nil {
		return 0, err
	}
	sample.SaveWorkUS = time.Since(work).Microseconds()
	commit := time.Now()
	err = tx.Commit()
	sample.SaveCommitUS = time.Since(commit).Microseconds()
	return dropped, err
}

func (s *Store) ListMonitorCandidates(ctx context.Context, root, revision string, before int64, beforeID string, limit int) ([]MonitorCandidate, error) {
	return s.FilterMonitorCandidates(ctx, root, revision, before, beforeID, limit, RecordFilter{})
}

func (s *Store) FilterMonitorCandidates(ctx context.Context, root, revision string, before int64, beforeID string, limit int, filter RecordFilter) ([]MonitorCandidate, error) {
	clause, args := filter.conditions([]string{"path"}, "updated_ms")
	args = append([]any{root, revision, before, before, before, beforeID}, args...)
	rows, err := s.db.QueryContext(ctx, `SELECT record_json FROM monitor_candidates WHERE root_id=? AND revision=?
     AND (?=0 OR updated_ms<? OR (updated_ms=? AND id<?))`+clause+" ORDER BY updated_ms DESC,id DESC LIMIT ?", append(args, limit)...)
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
