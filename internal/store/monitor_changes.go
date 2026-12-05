package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"time"

	"github.com/a01lu01/nas-file-manager-server/internal/config"
)

type MonitorChange struct {
	ID                  string
	Sequence            int64
	RootID              string
	Revision            string
	RunID               string
	Kind                string
	Directory           bool
	OldPath             string
	NewPath             string
	OldParentIdentity   string
	NewParentIdentity   string
	ObservedMS          int64
	Reason              string
	DestinationIdentity string `json:",omitempty"`
	DestinationVersion  string `json:",omitempty"`
	RunSequence         uint64 `json:",omitempty"`
}

type MonitorChangePage struct {
	Changes []MonitorChange
	Removed int64
}

func pruneMonitorChanges(ctx context.Context, tx *sql.Tx, root string, policy config.FileMonitoring, now time.Time) error {
	cutoff := now.Add(-time.Duration(policy.ChangeRetentionDays) * 24 * time.Hour).UnixMilli()
	result, err := tx.ExecContext(ctx, `DELETE FROM monitor_changes WHERE root_id=? AND observed_ms<?`, root, cutoff)
	if err != nil {
		return err
	}
	removed, err := result.RowsAffected()
	if err != nil {
		return err
	}
	result, err = tx.ExecContext(ctx, `DELETE FROM monitor_changes WHERE root_id=? AND sequence IN
	 (SELECT sequence FROM monitor_changes WHERE root_id=? ORDER BY sequence DESC LIMIT -1 OFFSET ?)`, root, root, policy.MaxChanges)
	if err != nil {
		return err
	}
	count, err := result.RowsAffected()
	if err != nil {
		return err
	}
	removed += count
	if removed == 0 {
		return nil
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO metadata(key,value) VALUES(?,?) ON CONFLICT(key) DO UPDATE SET value=CAST(value AS INTEGER)+excluded.value`, "monitor_changes_removed/"+root, removed)
	return err
}

func (s *Store) ListMonitorChanges(ctx context.Context, root, revision string, before int64, limit int, policy config.FileMonitoring) (MonitorChangePage, error) {
	return s.FilterMonitorChanges(ctx, root, revision, before, limit, policy, RecordFilter{})
}

func (s *Store) FilterMonitorChanges(ctx context.Context, root, revision string, before int64, limit int, policy config.FileMonitoring, filter RecordFilter) (MonitorChangePage, error) {
	page := MonitorChangePage{Changes: []MonitorChange{}}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return page, err
	}
	defer tx.Rollback()
	if err = pruneMonitorChanges(ctx, tx, root, policy, time.Now()); err != nil {
		return page, err
	}
	clause, args := filter.conditions([]string{"json_extract(record_json,'$.OldPath')", "json_extract(record_json,'$.NewPath')"}, "observed_ms")
	args = append([]any{root, revision, before, before}, args...)
	if filter.State != "" {
		clause += " AND json_extract(record_json,'$.Kind')=?"
		args = append(args, filter.State)
	}
	rows, err := tx.QueryContext(ctx, `SELECT sequence,record_json FROM monitor_changes WHERE root_id=? AND revision=? AND (?=0 OR sequence<?)`+clause+" ORDER BY sequence DESC LIMIT ?", append(args, limit)...)
	if err != nil {
		return page, err
	}
	for rows.Next() {
		var sequence int64
		var body string
		if err = rows.Scan(&sequence, &body); err != nil {
			break
		}
		var change MonitorChange
		if err = json.Unmarshal([]byte(body), &change); err != nil {
			break
		}
		change.Sequence = sequence
		page.Changes = append(page.Changes, change)
	}
	if err == nil {
		err = rows.Err()
	}
	rows.Close()
	if err != nil {
		return page, err
	}
	err = tx.QueryRowContext(ctx, `SELECT COALESCE((SELECT CAST(value AS INTEGER) FROM metadata WHERE key=?),0)`, "monitor_changes_removed/"+root).Scan(&page.Removed)
	if err != nil {
		return page, err
	}
	return page, tx.Commit()
}
