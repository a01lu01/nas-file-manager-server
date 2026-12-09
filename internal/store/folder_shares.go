package store

import (
	"context"
	"database/sql"
	"errors"
)

type SharedFolder struct {
	RootID, RootRevision, Identity   string
	ReadRevision, ReadIdentity, Path string
}

type FolderShare struct {
	SharedFolder
	ID, Owner                       string
	CreatedMS, ExpiresMS, RevokedMS int64
}

func (s *Store) migrateFolderShares() error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`CREATE TABLE IF NOT EXISTS folder_shares(
	 id TEXT PRIMARY KEY, owner TEXT NOT NULL, root_id TEXT NOT NULL, root_revision TEXT NOT NULL,
	 identity TEXT NOT NULL, read_revision TEXT NOT NULL, read_identity TEXT NOT NULL, path TEXT NOT NULL,
	 created_ms INTEGER NOT NULL, expires_ms INTEGER NOT NULL, revoked_ms INTEGER NOT NULL DEFAULT 0);
	 CREATE INDEX IF NOT EXISTS folder_share_owner ON folder_shares(owner,root_id,root_revision,identity,read_revision,read_identity,expires_ms) WHERE revoked_ms=0;
	 PRAGMA user_version=14;`); err != nil {
		return err
	}
	return tx.Commit()
}

const folderShareColumns = "id,owner,root_id,root_revision,identity,read_revision,read_identity,path,created_ms,expires_ms,revoked_ms"

func scanFolderShare(row scanner) (FolderShare, error) {
	var s FolderShare
	err := row.Scan(&s.ID, &s.Owner, &s.RootID, &s.RootRevision, &s.Identity, &s.ReadRevision, &s.ReadIdentity, &s.Path, &s.CreatedMS, &s.ExpiresMS, &s.RevokedMS)
	if errors.Is(err, sql.ErrNoRows) {
		err = ErrNotFound
	}
	return s, err
}

func activeFolderShare(ctx context.Context, db publicationQuery, owner string, f SharedFolder, now int64) (FolderShare, error) {
	return scanFolderShare(db.QueryRowContext(ctx, "SELECT "+folderShareColumns+` FROM folder_shares
	 WHERE owner=? AND root_id=? AND root_revision=? AND identity=? AND read_revision=? AND read_identity=?
	 AND revoked_ms=0 AND expires_ms>? ORDER BY expires_ms DESC LIMIT 1`,
		owner, f.RootID, f.RootRevision, f.Identity, f.ReadRevision, f.ReadIdentity, now))
}

func (s *Store) ActiveFolderShare(ctx context.Context, owner string, f SharedFolder, now int64) (FolderShare, error) {
	return activeFolderShare(ctx, s.db, owner, f, now)
}

func (s *Store) CreateFolderShare(ctx context.Context, owner string, f SharedFolder, now, expires int64, rules ...ShareCreation) (FolderShare, bool, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return FolderShare{}, false, err
	}
	defer tx.Rollback()
	var creation ShareCreation
	if len(rules) > 0 {
		creation = rules[0]
	}
	existingID, err := lookupShareCreation(ctx, tx, owner, "folder", creation)
	if err != nil {
		return FolderShare{}, false, err
	}
	if existingID != "" {
		share, err := scanFolderShare(tx.QueryRowContext(ctx, "SELECT "+folderShareColumns+" FROM folder_shares WHERE id=? AND revoked_ms=0 AND expires_ms>?", existingID, now))
		return share, false, err
	}
	if creation.Key == "" || creation.ReuseExisting {
		share, err := activeFolderShare(ctx, tx, owner, f, now)
		if err == nil {
			if share.Path != f.Path {
				if _, err := tx.ExecContext(ctx, "UPDATE folder_shares SET path=? WHERE id=?", f.Path, share.ID); err != nil {
					return FolderShare{}, false, err
				}
				share.Path = f.Path
			}
			creation.Policy = ""
			if err := recordShareCreation(ctx, tx, owner, "folder", share.ID, share.ExpiresMS, creation); err != nil {
				return FolderShare{}, false, err
			}
			return share, false, tx.Commit()
		}
		if !errors.Is(err, ErrNotFound) {
			return FolderShare{}, false, err
		}
	}
	share := FolderShare{SharedFolder: f, ID: ID(), Owner: owner, CreatedMS: now, ExpiresMS: expires}
	_, err = tx.ExecContext(ctx, "INSERT INTO folder_shares("+folderShareColumns+") VALUES(?,?,?,?,?,?,?,?,?,?,0)",
		share.ID, share.Owner, f.RootID, f.RootRevision, f.Identity, f.ReadRevision, f.ReadIdentity, f.Path, now, expires)
	if err != nil {
		return FolderShare{}, false, err
	}
	if err := recordShareCreation(ctx, tx, owner, "folder", share.ID, expires, creation); err != nil {
		return FolderShare{}, false, err
	}
	return share, true, tx.Commit()
}

func (s *Store) GetFolderShare(ctx context.Context, id string, now int64) (FolderShare, error) {
	return scanFolderShare(s.db.QueryRowContext(ctx, "SELECT "+folderShareColumns+" FROM folder_shares WHERE id=? AND revoked_ms=0 AND expires_ms>?", id, now))
}

func (s *Store) RevokeFolderShare(ctx context.Context, id, owner, root string, now int64) error {
	result, err := s.db.ExecContext(ctx, `UPDATE folder_shares SET revoked_ms=CASE WHEN revoked_ms=0 THEN ? ELSE revoked_ms END WHERE id=? AND owner=? AND root_id=?`,
		now, id, owner, root)
	if err != nil {
		return err
	}
	count, err := result.RowsAffected()
	if err == nil && count == 0 {
		return ErrNotFound
	}
	return err
}
