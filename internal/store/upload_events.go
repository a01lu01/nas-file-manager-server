package store

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"time"
)

var ErrEventCursorExpired = errors.New("event_cursor_expired")

type UploadEventPolicy struct {
	RootIDs       []string
	MaxRecords    int
	RetentionDays int
}

// UploadEvent describes a confirmed publication. The transport hint on a
// protocol upload is supplied at registration, without observing its writer.
type UploadEvent struct {
	Sequence      int64  `json:"sequence"`
	SourceKind    string `json:"source_kind"`
	SourceID      string `json:"source_id"`
	Owner         string `json:"-"`
	RootID        string `json:"root_id"`
	RootRevision  string `json:"root_revision"`
	Path          string `json:"path"`
	ObjectID      string `json:"object_id"`
	Version       string `json:"version"`
	SizeBytes     int64  `json:"size_bytes"`
	ModifiedMS    int64  `json:"modified_ms"`
	CommittedMS   int64  `json:"committed_ms"`
	TransportHint string `json:"transport_hint,omitempty"`
}

type UploadEventPage struct {
	Events         []UploadEvent `json:"events"`
	NextAfter      int64         `json:"next_after"`
	More           bool          `json:"more"`
	RemovedThrough int64         `json:"removed_through"`
	RemovedCount   int64         `json:"removed_count"`
}

func eventObject(rootRevision, identity string) string {
	if identity == "" {
		return ""
	}
	value := sha256.Sum256([]byte(rootRevision + "\x00" + identity))
	return hex.EncodeToString(value[:])
}

// AddUploadEventRoots extends an existing retention policy after loading
// persisted directory settings. Called only during startup, before workers.
func (s *Store) AddUploadEventRoots(roots []string) {
	if s.eventLimit == 0 || s.eventRetention == 0 {
		return
	}
	for _, root := range roots {
		s.eventRoots[root] = true
	}
}

func (s *Store) UploadEventsEnabled(root string) bool { return s.eventRoots[root] }

func (s *Store) appendUploadEvent(ctx context.Context, tx *sql.Tx, event UploadEvent, previous int64) (int64, error) {
	if previous != 0 {
		return previous, nil
	}
	if event.Owner == "" || event.RootRevision == "" || event.Path == "" || event.ObjectID == "" || event.SizeBytes < 0 {
		return 0, errors.New("invalid_upload_event")
	}
	event.CommittedMS = time.Now().UnixMilli()
	result, err := tx.ExecContext(ctx, `INSERT INTO upload_events(source_kind,source_id,owner,root_id,root_revision,path,object_id,version,size_bytes,modified_ms,committed_ms,transport_hint)
	 VALUES(?,?,?,?,?,?,?,?,?,?,?,?)`, event.SourceKind, event.SourceID, event.Owner, event.RootID, event.RootRevision, event.Path, event.ObjectID, event.Version, event.SizeBytes, event.ModifiedMS, event.CommittedMS, event.TransportHint)
	if err != nil {
		return 0, err
	}
	sequence, err := result.LastInsertId()
	if err != nil {
		return 0, err
	}
	if err = s.pruneUploadEvents(ctx, tx); err != nil {
		return 0, err
	}
	return sequence, nil
}

func (s *Store) pruneUploadEvents(ctx context.Context, tx *sql.Tx) error {
	cutoff := time.Now().Add(-s.eventRetention).UnixMilli()
	condition := `committed_ms < ? OR sequence IN (SELECT sequence FROM upload_events ORDER BY sequence DESC LIMIT -1 OFFSET ?)`
	_, err := tx.ExecContext(ctx, `INSERT INTO upload_event_retention(owner,root_id,removed_through,removed_count)
	 SELECT owner,root_id,MAX(sequence),COUNT(*) FROM upload_events WHERE `+condition+` GROUP BY owner,root_id
	 ON CONFLICT(owner,root_id) DO UPDATE SET removed_through=MAX(removed_through,excluded.removed_through),removed_count=removed_count+excluded.removed_count`, cutoff, s.eventLimit)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, "DELETE FROM upload_events WHERE "+condition, cutoff, s.eventLimit)
	return err
}

func (s *Store) ListUploadEvents(ctx context.Context, owner, root string, after int64, limit int) (UploadEventPage, error) {
	page := UploadEventPage{Events: []UploadEvent{}, NextAfter: after}
	if !s.UploadEventsEnabled(root) || after < 0 || limit < 1 || limit > 200 {
		return page, errors.New("invalid_event_query")
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return page, err
	}
	defer tx.Rollback()
	if err = s.pruneUploadEvents(ctx, tx); err != nil {
		return page, err
	}
	err = tx.QueryRowContext(ctx, "SELECT removed_through,removed_count FROM upload_event_retention WHERE owner=? AND root_id=?", owner, root).Scan(&page.RemovedThrough, &page.RemovedCount)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return page, err
	}
	var latest int64
	if err = tx.QueryRowContext(ctx, "SELECT COALESCE((SELECT seq FROM sqlite_sequence WHERE name='upload_events'),0)").Scan(&latest); err != nil {
		return page, err
	}
	if after > latest || after > 0 && after < page.RemovedThrough {
		// Commit retention accounting even when the supplied cursor has expired.
		if err = tx.Commit(); err != nil {
			return page, err
		}
		return page, ErrEventCursorExpired
	}
	rows, err := tx.QueryContext(ctx, `SELECT sequence,source_kind,source_id,root_id,root_revision,path,object_id,version,size_bytes,modified_ms,committed_ms,transport_hint
	 FROM upload_events WHERE owner=? AND root_id=? AND sequence>? ORDER BY sequence LIMIT ?`, owner, root, after, limit+1)
	if err != nil {
		return page, err
	}
	for rows.Next() {
		var event UploadEvent
		err = rows.Scan(&event.Sequence, &event.SourceKind, &event.SourceID, &event.RootID, &event.RootRevision, &event.Path, &event.ObjectID, &event.Version, &event.SizeBytes, &event.ModifiedMS, &event.CommittedMS, &event.TransportHint)
		if err != nil {
			rows.Close()
			return page, err
		}
		page.Events = append(page.Events, event)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return page, err
	}
	if len(page.Events) > limit {
		page.More = true
		page.Events = page.Events[:limit]
	}
	if len(page.Events) > 0 {
		page.NextAfter = page.Events[len(page.Events)-1].Sequence
	}
	return page, tx.Commit()
}
