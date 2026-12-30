package store

import (
	"context"
	"database/sql"
	"fmt"
	"time"
	_ "time/tzdata" // The scratch image has no zoneinfo tree.
)

// Historical jobs keep an empty display number. Do not infer a creation order
// from retained rows: some have already been pruned or contain only update time.
func (s *Store) migrateTaskNumbers() error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err = tx.Exec(`CREATE TABLE IF NOT EXISTS daily_task_counters(
 day TEXT NOT NULL, category TEXT NOT NULL, last INTEGER NOT NULL,
 PRIMARY KEY(day, category)) WITHOUT ROWID`); err != nil {
		return err
	}
	for _, table := range []string{"jobs", "uploads", "media_checks", "gallery_derivatives", "gallery_indexes"} {
		var count int
		if err = tx.QueryRow("SELECT count(*) FROM pragma_table_info(?) WHERE name='task_number'", table).Scan(&count); err != nil {
			return err
		}
		if count == 0 {
			if _, err = tx.Exec("ALTER TABLE " + table + " ADD COLUMN task_number TEXT NOT NULL DEFAULT ''"); err != nil {
				return err
			}
		}
	}
	if _, err = tx.Exec("PRAGMA user_version=22"); err != nil {
		return err
	}
	return tx.Commit()
}

// Called inside the transaction that inserts the logical task, after the
// idempotency check. One UPSERT, even across simultaneous dispatch requests.
func nextTaskNumber(ctx context.Context, tx *sql.Tx, category string, ms int64) (string, error) {
	day := time.UnixMilli(ms).In(time.Local).Format("20060102")
	var ordinal int64
	err := tx.QueryRowContext(ctx, `INSERT INTO daily_task_counters(day,category,last) VALUES(?,?,1)
 ON CONFLICT(day,category) DO UPDATE SET last=last+1 RETURNING last`, day, category).Scan(&ordinal)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%s%s%03d-%s", category, day[4:], ordinal, day[:4]), nil
}

// Scans are queued in memory. Allocate only when a new run is admitted.
func (s *Store) NewScanNumber(ctx context.Context, now int64) (string, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return "", err
	}
	defer tx.Rollback()
	n, err := nextTaskNumber(ctx, tx, "I", now)
	if err != nil {
		return "", err
	}
	return n, tx.Commit()
}
