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
}

// Claim once. An interrupted SMTP transaction can have been accepted by the
// remote server, so a sending row stays visible for verification.
func (s *Store) ClaimMediaReviewMail(ctx context.Context, now int64) (notice MediaReviewMail, err error) {
	cutoff := now - (7 * 24 * time.Hour).Milliseconds()
	err = s.db.QueryRowContext(ctx, `UPDATE media_review_mail SET state='sending'
	    WHERE rowid=(SELECT n.rowid FROM media_review_mail n
	    JOIN media_checks m ON m.id=n.task_id
	    JOIN media_outputs o ON o.task_id=m.id AND o.attempt_id=m.attempt_id AND o.version=n.output_version AND o.state='verified'
	    WHERE n.state='pending' AND n.created_ms>=? AND NOT EXISTS(
	    SELECT 1 FROM metadata WHERE key=?||n.task_id)
	    ORDER BY n.created_ms,n.task_id LIMIT 1)
	    RETURNING task_id,output_version`, cutoff, autoReviewPrefix).Scan(&notice.TaskID, &notice.OutputVersion)
	if errors.Is(err, sql.ErrNoRows) {
		err = ErrNotFound
	}
	return
}

func (s *Store) RecordMediaReviewMail(ctx context.Context, notice MediaReviewMail, sent bool) error {
	state := "needs_verification"
	if sent {
		state = "sent"
	}
	_, err := s.db.ExecContext(ctx, `UPDATE media_review_mail SET state=? WHERE task_id=? AND output_version=? AND state='sending'`,
		state, notice.TaskID, notice.OutputVersion)
	return err
}

func (s *Store) ReadMediaReviewMail(ctx context.Context, task string) (string, error) {
	var state string
	err := s.db.QueryRowContext(ctx, `SELECT state FROM media_review_mail WHERE task_id=? ORDER BY created_ms DESC LIMIT 1`, task).Scan(&state)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	if state == "sending" {
		state = "needs_verification"
	}
	return state, err
}
