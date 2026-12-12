package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"
)

type GalleryDerivative struct {
	ID, Owner, RootID, Path, ReadRevision, Identity, Version, Variant string
	State, Worker, Attempt                                            string
	Size, ExpiresMS                                                   int64
	Width, Height                                                     int
}

const HEIFExport = "heif_export"

const derivativeColumns = "id,owner,root_id,path,read_revision,identity,version,variant,state,worker,attempt,size,expires_ms,width,height"

func (s *Store) migrateGalleryDerivatives() error {
	_, err := s.db.Exec(`CREATE TABLE IF NOT EXISTS gallery_derivatives(
		id TEXT PRIMARY KEY,owner TEXT NOT NULL,root_id TEXT NOT NULL,path TEXT NOT NULL,read_revision TEXT NOT NULL,
		identity TEXT NOT NULL,version TEXT NOT NULL,variant TEXT NOT NULL,size INTEGER NOT NULL,
		state TEXT NOT NULL DEFAULT 'queued',worker TEXT NOT NULL DEFAULT '',attempt TEXT NOT NULL DEFAULT '',attempts INTEGER NOT NULL DEFAULT 0,
		expires_ms INTEGER NOT NULL DEFAULT 0,width INTEGER NOT NULL DEFAULT 0,height INTEGER NOT NULL DEFAULT 0,
		image BLOB,updated_ms INTEGER NOT NULL
	);
	CREATE INDEX IF NOT EXISTS gallery_derivatives_dispatch ON gallery_derivatives(root_id,state,updated_ms);
	PRAGMA user_version=20;`)
	return err
}

func scanGalleryDerivative(row scanner) (GalleryDerivative, error) {
	var d GalleryDerivative
	err := row.Scan(&d.ID, &d.Owner, &d.RootID, &d.Path, &d.ReadRevision, &d.Identity, &d.Version, &d.Variant,
		&d.State, &d.Worker, &d.Attempt, &d.Size, &d.ExpiresMS, &d.Width, &d.Height)
	if errors.Is(err, sql.ErrNoRows) {
		err = ErrNotFound
	}
	return d, err
}

func settleImageLeases(ctx context.Context, tx *sql.Tx, now int64) error {
	_, err := tx.ExecContext(ctx, `UPDATE gallery_derivatives SET state='attempts_exhausted',
		worker='',attempt='',expires_ms=0,updated_ms=?
		WHERE state='leased' AND attempts>=3 AND expires_ms<=?`, now, now)
	return err
}

func (s *Store) QueueGalleryDerivative(ctx context.Context, d GalleryDerivative, now int64) (GalleryDerivative, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return d, err
	}
	defer tx.Rollback()
	if err := settleImageLeases(ctx, tx, now); err != nil {
		return d, err
	}
	// A manual export is persistent work. Only disposable previews can
	// expire or transparently restart under the same key.
	if _, err := tx.ExecContext(ctx, `DELETE FROM gallery_derivatives
		WHERE id=? AND variant<>'heif_export' AND state IN ('failed','attempts_exhausted') AND updated_ms<?`,
		d.ID, now-600000); err != nil {
		return d, err
	}
	current, err := scanGalleryDerivative(tx.QueryRowContext(ctx, "SELECT "+derivativeColumns+" FROM gallery_derivatives WHERE id=?", d.ID))
	if err == nil {
		return current, tx.Commit()
	}
	if !errors.Is(err, ErrNotFound) {
		return d, err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM gallery_derivatives
		WHERE variant<>'heif_export' AND (state IN ('queued','failed','attempts_exhausted') OR state='leased' AND expires_ms<=?) AND updated_ms<?`, now, now-3600000); err != nil {
		return d, err
	}
	result, err := tx.ExecContext(ctx, `INSERT INTO gallery_derivatives(id,owner,root_id,path,read_revision,identity,version,variant,size,updated_ms)
		SELECT ?,?,?,?,?,?,?,?,?,? WHERE (SELECT count(*) FROM gallery_derivatives WHERE state IN ('queued','leased') AND (variant='heif_export')=?)<64`,
		d.ID, d.Owner, d.RootID, d.Path, d.ReadRevision, d.Identity, d.Version, d.Variant, d.Size, now, d.Variant == HEIFExport)
	if err != nil {
		return d, err
	}
	if inserted, err := result.RowsAffected(); err != nil || inserted != 1 {
		return d, ErrQueueFull
	}
	d.State = "queued"
	return d, tx.Commit()
}

func (s *Store) ClaimGalleryDerivative(ctx context.Context, worker string, roots []string, now, expires int64) (GalleryDerivative, error) {
	return s.ClaimImageTask(ctx, worker, roots, now, expires, false)
}

func (s *Store) ClaimImageTask(ctx context.Context, worker string, roots []string, now, expires int64, heif bool) (GalleryDerivative, error) {
	return s.ClaimImageTaskWithin(ctx, worker, roots, now, expires, heif, -1, nil)
}

// A missing NAS session or a full disk must not consume a conversion attempt.
func (s *Store) ClaimImageTaskWithin(ctx context.Context, worker string, roots []string, now, expires int64, heif bool, maxInput int64, nasOwners []string, skipPreview ...bool) (GalleryDerivative, error) {
	allowed, _ := json.Marshal(roots)
	owners, _ := json.Marshal(nasOwners)
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return GalleryDerivative{}, err
	}
	defer tx.Rollback()
	if err := settleImageLeases(ctx, tx, now); err != nil {
		return GalleryDerivative{}, err
	}
	noMatch := func() (GalleryDerivative, error) {
		if err := tx.Commit(); err != nil {
			return GalleryDerivative{}, err
		}
		return GalleryDerivative{}, ErrNotFound
	}
	var active int
	if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM gallery_derivatives WHERE worker=? AND state='leased' AND expires_ms>?`,
		worker, now).Scan(&active); err != nil {
		return GalleryDerivative{}, err
	}
	if active > 0 {
		return noMatch()
	}
	d, err := scanGalleryDerivative(tx.QueryRowContext(ctx, "SELECT "+derivativeColumns+` FROM gallery_derivatives
		WHERE root_id IN (SELECT value FROM json_each(?)) AND attempts<3
		AND (state='queued' OR state='leased' AND expires_ms<=?) AND (? OR variant<>'heif_export') AND (? OR variant='heif_export')
		AND (?<0 OR size<=?) AND (owner NOT LIKE 'nas-%' OR owner IN (SELECT value FROM json_each(?)))
		ORDER BY variant='heif_export' DESC,updated_ms,id LIMIT 1`, string(allowed), now, heif, len(skipPreview) == 0 || !skipPreview[0], maxInput, maxInput, string(owners)))
	if errors.Is(err, ErrNotFound) {
		return noMatch()
	}
	if err != nil {
		return d, err
	}
	d.State, d.Worker, d.Attempt, d.ExpiresMS = "leased", worker, ID(), expires
	_, err = tx.ExecContext(ctx, `UPDATE gallery_derivatives SET state=?,worker=?,attempt=?,attempts=attempts+1,expires_ms=?,updated_ms=?
		WHERE id=?`, d.State, d.Worker, d.Attempt, d.ExpiresMS, now, d.ID)
	if err != nil {
		return d, err
	}
	return d, tx.Commit()
}

func (s *Store) GalleryDerivativeLease(ctx context.Context, id, worker, attempt string, now int64) (GalleryDerivative, error) {
	return scanGalleryDerivative(s.db.QueryRowContext(ctx, "SELECT "+derivativeColumns+` FROM gallery_derivatives
		WHERE id=? AND worker=? AND attempt=? AND state='leased' AND expires_ms>?`, id, worker, attempt, now))
}

func (s *Store) GalleryDerivativeBytes(ctx context.Context, id string) ([]byte, error) {
	var data []byte
	err := s.db.QueryRowContext(ctx, "SELECT image FROM gallery_derivatives WHERE id=? AND state='ready'", id).Scan(&data)
	return data, err
}

func (s *Store) FinishGalleryDerivative(ctx context.Context, d GalleryDerivative, state string, width, height int, data []byte, now int64) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	result, err := tx.ExecContext(ctx, `UPDATE gallery_derivatives SET state=?,width=?,height=?,image=?,updated_ms=?
		WHERE id=? AND worker=? AND attempt=? AND state='leased' AND expires_ms>?`,
		state, width, height, data, now, d.ID, d.Worker, d.Attempt, now)
	if err != nil {
		return err
	}
	if updated, err := result.RowsAffected(); err != nil || updated != 1 {
		return ErrMediaLeaseLost
	}
	if state == "ready" {
		if _, err := tx.ExecContext(ctx, `DELETE FROM gallery_derivatives WHERE id IN
			(SELECT id FROM gallery_derivatives WHERE state='ready' AND variant<>'heif_export' ORDER BY updated_ms DESC,id DESC LIMIT -1 OFFSET 16)`); err != nil {
			return err
		}
	}
	return tx.Commit()
}

type GalleryDerivativeActivity struct {
	ID, RootID, Path, State, Variant string
	UpdatedMS                        int64
}

func (s *Store) ListGalleryDerivatives(ctx context.Context, owner string) ([]GalleryDerivativeActivity, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id,root_id,path,
	    CASE WHEN state='leased' AND attempts>=3 AND expires_ms<=? THEN 'attempts_exhausted' ELSE state END,
	    variant,updated_ms FROM gallery_derivatives WHERE owner=? AND (variant<>'heif_export' OR state<>'ready')
		ORDER BY (variant='heif_export' AND state IN ('queued','leased')) DESC,updated_ms DESC,id DESC LIMIT 96`, time.Now().UnixMilli(), owner)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var result []GalleryDerivativeActivity
	for rows.Next() {
		var item GalleryDerivativeActivity
		if err := rows.Scan(&item.ID, &item.RootID, &item.Path, &item.State, &item.Variant, &item.UpdatedMS); err != nil {
			return nil, err
		}
		result = append(result, item)
	}
	return result, rows.Err()
}
