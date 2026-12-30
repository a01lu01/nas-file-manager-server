package store

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

func (s *Store) migrateMediaReviewMail() error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	_, err = tx.Exec(`CREATE TABLE IF NOT EXISTS media_review_mail(
		task_id TEXT NOT NULL, output_version TEXT NOT NULL, created_ms INTEGER NOT NULL,
		state TEXT NOT NULL DEFAULT 'pending', PRIMARY KEY(task_id,output_version)
	);
	CREATE INDEX IF NOT EXISTS media_review_mail_pending ON media_review_mail(state,created_ms);
	PRAGMA user_version=21;`)
	if err != nil {
		return err
	}
	return tx.Commit()
}

type MediaReviewMail struct {
	TaskID, OutputVersion string
	CreatedMS             int64
}

const reviewMailMaxAge = 7 * 24 * time.Hour
const reviewMailResultTimeout = 2 * time.Minute

// Claim once. An interrupted SMTP transaction can have been accepted by the
// remote server, so a sending row stays visible for verification.
func (s *Store) ClaimMediaReviewMail(ctx context.Context, now int64) (notice MediaReviewMail, err error) {
	cutoff := now - reviewMailMaxAge.Milliseconds()
	err = s.db.QueryRowContext(ctx, `UPDATE media_review_mail SET state='sending',created_ms=MAX(created_ms+1,?)
	    WHERE rowid=(SELECT n.rowid FROM media_review_mail n
	    JOIN media_checks m ON m.id=n.task_id
	    JOIN media_outputs o ON o.task_id=m.id AND o.attempt_id=m.attempt_id AND o.version=n.output_version AND o.state='verified'
	    WHERE n.state='pending' AND m.state='reported' AND n.created_ms>=? AND NOT EXISTS(
	    SELECT 1 FROM metadata WHERE key=?||n.task_id)
	    ORDER BY n.created_ms,n.task_id LIMIT 1)
	    RETURNING task_id,output_version,created_ms`, now, cutoff, autoReviewPrefix).Scan(&notice.TaskID, &notice.OutputVersion, &notice.CreatedMS)
	if errors.Is(err, sql.ErrNoRows) {
		err = ErrNotFound
	}
	return
}

func (s *Store) RecordMediaReviewMail(ctx context.Context, notice MediaReviewMail, state string) error {
	switch state {
	case "sent", "failed", "needs_verification", "not_sent":
	default:
		return ErrConflict
	}
	result, err := s.db.ExecContext(ctx, `UPDATE media_review_mail SET state=? WHERE task_id=? AND output_version=? AND state='sending' AND created_ms=?`,
		state, notice.TaskID, notice.OutputVersion, notice.CreatedMS)
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err == nil && n != 1 {
		return ErrConflict
	}
	return err
}

// Called once before starting the single sender. Interrupted SMTP may
// already have delivered the email, so it must never be replayed on startup.
func (s *Store) MarkInterruptedReviewMail(ctx context.Context) error {
	_, err := s.db.ExecContext(ctx, "UPDATE media_review_mail SET state='needs_verification' WHERE state='sending'")
	return err
}

func (s *Store) ReadMediaReviewMail(ctx context.Context, task, version string) (string, int64, error) {
	var state string
	var stamp int64
	err := s.db.QueryRowContext(ctx, "SELECT state,created_ms FROM media_review_mail WHERE task_id=? AND output_version=?", task, version).Scan(&state, &stamp)
	if errors.Is(err, sql.ErrNoRows) {
		return "", 0, nil
	}
	now := time.Now()
	if state == "pending" && stamp < now.Add(-reviewMailMaxAge).UnixMilli() {
		state = "not_sent"
	}
	if state == "sending" && stamp <= now.Add(-reviewMailResultTimeout).UnixMilli() {
		state = "needs_verification"
	}
	if state != "needs_verification" && state != "failed" {
		stamp = 0
	}
	return state, stamp, err
}
func (s *Store) RetryReviewMail(ctx context.Context, notice MediaReviewMail, now int64) error {
	if now <= notice.CreatedMS || notice.CreatedMS <= 0 {
		return ErrConflict
	}
	row, err := s.db.ExecContext(ctx, `UPDATE media_review_mail SET state='pending',created_ms=?
 WHERE task_id=? AND output_version=? AND created_ms=? AND
 (state IN ('failed','needs_verification') OR (state='sending' AND created_ms<=?))
 AND NOT EXISTS(SELECT 1 FROM metadata WHERE key=?||media_review_mail.task_id)
 AND EXISTS(SELECT 1 FROM media_outputs o JOIN media_checks m ON m.id=o.task_id AND m.attempt_id=o.attempt_id
 WHERE o.task_id=media_review_mail.task_id AND o.version=media_review_mail.output_version AND o.state='verified' AND m.state='reported')`,
		now, notice.TaskID, notice.OutputVersion, notice.CreatedMS, now-reviewMailResultTimeout.Milliseconds(), autoReviewPrefix)
	if err != nil {
		return err
	}
	n, err := row.RowsAffected()
	if err != nil {
		return err
	}
	if n != 1 {
		return ErrConflict
	}
	return nil
}
