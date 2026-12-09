package store

import (
	"context"
	"database/sql"
	"errors"
)

type SharedImage struct {
	RootID, ReadRevision, ReadIdentity, Path, Version, Kind string
}

type ImageShare struct {
	SharedImage
	ID, Owner                       string
	CreatedMS, ExpiresMS, RevokedMS int64
}

func (s *Store) migrateImageShares() error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	_, err = tx.Exec(`CREATE TABLE IF NOT EXISTS image_shares (
        id TEXT PRIMARY KEY,owner TEXT NOT NULL,root_id TEXT NOT NULL,read_revision TEXT NOT NULL,
        read_identity TEXT NOT NULL,path TEXT NOT NULL,version TEXT NOT NULL,created_ms INTEGER NOT NULL,
        expires_ms INTEGER NOT NULL,revoked_ms INTEGER NOT NULL DEFAULT 0);
        CREATE INDEX IF NOT EXISTS image_share_owner ON image_shares(owner,root_id,read_revision,read_identity,path,version,expires_ms)
        WHERE revoked_ms=0;
        PRAGMA user_version=16;`)
	if err != nil {
		return err
	}
	return tx.Commit()
}

const imageShareColumns = "id,owner,root_id,read_revision,read_identity,path,version,created_ms,expires_ms,revoked_ms,resource_kind"

func scanImageShare(row scanner) (ImageShare, error) {
	var s ImageShare
	err := row.Scan(&s.ID, &s.Owner, &s.RootID, &s.ReadRevision, &s.ReadIdentity, &s.Path, &s.Version, &s.CreatedMS, &s.ExpiresMS, &s.RevokedMS, &s.Kind)
	if errors.Is(err, sql.ErrNoRows) {
		err = ErrNotFound
	}
	return s, err
}

func activeImageShare(ctx context.Context, db publicationQuery, owner string, target SharedImage, now int64) (ImageShare, error) {
	return scanImageShare(db.QueryRowContext(ctx, "SELECT "+imageShareColumns+` FROM image_shares WHERE owner=? AND root_id=? AND
        read_revision=? AND read_identity=? AND path=? AND version=? AND resource_kind=? AND revoked_ms=0 AND expires_ms>? ORDER BY expires_ms DESC LIMIT 1`,
		owner, target.RootID, target.ReadRevision, target.ReadIdentity, target.Path, target.Version, directShareKind(target.Kind), now))
}

func directShareKind(kind string) string {
	if kind == "office" || kind == "file" {
		return kind
	}
	return "image"
}

func (s *Store) ActiveImageShare(ctx context.Context, owner string, target SharedImage, now int64) (ImageShare, error) {
	return activeImageShare(ctx, s.db, owner, target, now)
}

func (s *Store) CreateImageShare(ctx context.Context, owner string, target SharedImage, now, expires int64, rules ...ShareCreation) (ImageShare, bool, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return ImageShare{}, false, err
	}
	defer tx.Rollback()
	var creation ShareCreation
	if len(rules) > 0 {
		creation = rules[0]
	}
	kind := directShareKind(target.Kind)
	target.Kind = kind
	existingID, err := lookupShareCreation(ctx, tx, owner, kind, creation)
	if err != nil {
		return ImageShare{}, false, err
	}
	if existingID != "" {
		share, err := scanImageShare(tx.QueryRowContext(ctx, "SELECT "+imageShareColumns+" FROM image_shares WHERE id=? AND revoked_ms=0 AND expires_ms>?", existingID, now))
		return share, false, err
	}
	if creation.Key == "" || creation.ReuseExisting {
		previous, err := activeImageShare(ctx, tx, owner, target, now)
		if err == nil {
			creation.Policy = ""
			if err := recordShareCreation(ctx, tx, owner, kind, previous.ID, previous.ExpiresMS, creation); err != nil {
				return ImageShare{}, false, err
			}
			return previous, false, tx.Commit()
		}
		if !errors.Is(err, ErrNotFound) {
			return ImageShare{}, false, err
		}
	}
	share := ImageShare{SharedImage: target, ID: ID(), Owner: owner, CreatedMS: now, ExpiresMS: expires}
	_, err = tx.ExecContext(ctx, "INSERT INTO image_shares("+imageShareColumns+") VALUES(?,?,?,?,?,?,?,?,?,0,?)",
		share.ID, share.Owner, share.RootID, share.ReadRevision, share.ReadIdentity, share.Path, share.Version, now, expires, kind)
	if err != nil {
		return ImageShare{}, false, err
	}
	if err := recordShareCreation(ctx, tx, owner, kind, share.ID, expires, creation); err != nil {
		return ImageShare{}, false, err
	}
	if err := tx.Commit(); err != nil {
		return ImageShare{}, false, err
	}
	return share, true, nil
}

func (s *Store) GetImageShare(ctx context.Context, id string, now int64) (ImageShare, error) {
	return scanImageShare(s.db.QueryRowContext(ctx, "SELECT "+imageShareColumns+" FROM image_shares WHERE id=? AND revoked_ms=0 AND expires_ms>?", id, now))
}

func (s *Store) RevokeImageShare(ctx context.Context, id, owner, root string, now int64) error {
	result, err := s.db.ExecContext(ctx, `UPDATE image_shares SET revoked_ms=CASE WHEN revoked_ms=0 THEN ? ELSE revoked_ms END WHERE id=? AND owner=? AND root_id=?`, now, id, owner, root)
	if err != nil {
		return err
	}
	count, err := result.RowsAffected()
	if err == nil && count == 0 {
		return ErrNotFound
	}
	return err
}
