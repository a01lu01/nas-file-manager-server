package store

import (
	"context"
	"time"
)

func (s *Store) GetGalleryDerivative(ctx context.Context, id, owner string) (GalleryDerivative, error) {
	return scanGalleryDerivative(s.db.QueryRowContext(ctx, "SELECT "+derivativeColumns+
		" FROM gallery_derivatives WHERE id=? AND owner=?", id, owner))
}

// The image and its placement job are committed in one transaction. Only a
// small bounded set of completed conversions can wait for placement.
func (s *Store) FinishHEIFExport(ctx context.Context, d GalleryDerivative, output []byte, job Job, limit int) (Job, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Job{}, err
	}
	defer tx.Rollback()
	now := time.Now().UnixMilli()
	// A cancelled or interrupted placement no longer reserves a JPEG slot.
	if _, err := tx.ExecContext(ctx, `UPDATE gallery_derivatives AS d SET image=NULL
		WHERE d.variant=? AND d.image IS NOT NULL AND NOT EXISTS(SELECT 1 FROM jobs j
		WHERE j.owner=d.owner AND j.idempotency_key='heif-export-'||d.id AND j.state IN ('queued','running','stopping'))`, HEIFExport); err != nil {
		return Job{}, err
	}
	var waiting int
	if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM gallery_derivatives WHERE variant=? AND state='ready' AND image IS NOT NULL`, HEIFExport).Scan(&waiting); err != nil {
		return Job{}, err
	}
	if waiting >= 4 {
		return Job{}, ErrQueueFull
	}
	result, err := tx.ExecContext(ctx, `UPDATE gallery_derivatives SET state='ready',image=?,updated_ms=?
		WHERE id=? AND variant=? AND worker=? AND attempt=? AND state='leased' AND expires_ms>?`,
		output, now, d.ID, HEIFExport, d.Worker, d.Attempt, now)
	if err != nil {
		return Job{}, err
	}
	if affected, err := result.RowsAffected(); err != nil || affected != 1 {
		return Job{}, ErrMediaLeaseLost
	}
	job, _, err = submitJob(ctx, tx, job, "heif-export-"+d.ID, d.ID, limit)
	if err != nil {
		return Job{}, err
	}
	return job, tx.Commit()
}

func (s *Store) ReleaseHEIFExport(id string) {
	_, _ = s.db.Exec("UPDATE gallery_derivatives SET image=NULL WHERE id=? AND variant=?", id, HEIFExport)
}
