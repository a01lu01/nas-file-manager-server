package store

import (
	"context"
	"database/sql"
	"encoding/hex"
	"errors"
)

type VideoShare struct {
	ID, Owner, RootID, VideoID      string
	CreatedMS, ExpiresMS, RevokedMS int64
}

func (s *Store) VideoShareKey(ctx context.Context) ([]byte, error) {
	return s.persistentSecret(ctx, "video_share_key")
}

func (s *Store) DeferredUploadKey(ctx context.Context) ([]byte, error) {
	return s.persistentSecret(ctx, "deferred_upload_key")
}

func (s *Store) persistentSecret(ctx context.Context, key string) ([]byte, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO metadata(key,value) VALUES(?,?)`, key, ID()+ID()); err != nil {
		return nil, err
	}
	var text string
	if err := tx.QueryRowContext(ctx, `SELECT value FROM metadata WHERE key=?`, key).Scan(&text); err != nil {
		return nil, err
	}
	secret, err := hex.DecodeString(text)
	if err != nil || len(secret) != 32 {
		return nil, errors.New("signing_key_invalid")
	}
	return secret, tx.Commit()
}

const shareColumns = "id,owner,root_id,video_id,created_ms,expires_ms,revoked_ms"

func scanVideoShare(row scanner) (VideoShare, error) {
	var share VideoShare
	err := row.Scan(&share.ID, &share.Owner, &share.RootID, &share.VideoID, &share.CreatedMS, &share.ExpiresMS, &share.RevokedMS)
	if errors.Is(err, sql.ErrNoRows) {
		err = ErrNotFound
	}
	return share, err
}

const activeShare = `SELECT ` + shareColumns + ` FROM video_shares
 WHERE owner=? AND root_id=? AND video_id=? AND revoked_ms=0 AND expires_ms>? ORDER BY expires_ms DESC LIMIT 1`

func (s *Store) ActiveVideoShare(ctx context.Context, owner, root, video string, now int64) (VideoShare, error) {
	return scanVideoShare(s.db.QueryRowContext(ctx, activeShare, owner, root, video, now))
}

func (s *Store) GetVideoShare(ctx context.Context, id string, now int64) (VideoShare, error) {
	return scanVideoShare(s.db.QueryRowContext(ctx, "SELECT "+shareColumns+" FROM video_shares WHERE id=? AND revoked_ms=0 AND expires_ms>?", id, now))
}

func (s *Store) CreateVideoShare(ctx context.Context, expected Video, owner string, now, expires int64) (VideoShare, bool, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return VideoShare{}, false, err
	}
	defer tx.Rollback()
	v, err := currentVideoForPublication(ctx, tx, expected)
	if err != nil {
		return VideoShare{}, false, err
	}
	if v.PublishedAssetID == "" || expires <= now {
		return VideoShare{}, false, ErrVideoPublicationUnavailable
	}
	share, created, err := createVideoShare(ctx, tx, v, owner, now, expires, ShareCreation{})
	if err != nil {
		return VideoShare{}, false, err
	}
	return share, created, tx.Commit()
}

func createVideoShare(ctx context.Context, tx *sql.Tx, v Video, owner string, now, expires int64, creation ShareCreation) (VideoShare, bool, error) {
	if creation.Key == "" || creation.ReuseExisting {
		share, err := scanVideoShare(tx.QueryRowContext(ctx, activeShare, owner, v.Asset.RootID, v.ID, now))
		if err == nil {
			creation.Policy = ""
			return share, false, recordShareCreation(ctx, tx, owner, "video", share.ID, share.ExpiresMS, creation)
		}
		if !errors.Is(err, ErrNotFound) {
			return VideoShare{}, false, err
		}
	}
	share := VideoShare{ID: ID(), Owner: owner, RootID: v.Asset.RootID, VideoID: v.ID, CreatedMS: now, ExpiresMS: expires}
	_, err := tx.ExecContext(ctx, "INSERT INTO video_shares("+shareColumns+") VALUES(?,?,?,?,?,?,0)",
		share.ID, share.Owner, share.RootID, share.VideoID, share.CreatedMS, share.ExpiresMS)
	if err != nil {
		return VideoShare{}, false, err
	}
	if err := recordShareCreation(ctx, tx, owner, "video", share.ID, expires, creation); err != nil {
		return VideoShare{}, false, err
	}
	return share, true, nil
}

func (s *Store) RevokeVideoShare(ctx context.Context, id, owner, root, video string, now int64) error {
	result, err := s.db.ExecContext(ctx, `UPDATE video_shares SET revoked_ms=CASE WHEN revoked_ms=0 THEN ? ELSE revoked_ms END
	 WHERE id=? AND owner=? AND root_id=? AND video_id=?`, now, id, owner, root, video)
	if err != nil {
		return err
	}
	affected, err := result.RowsAffected()
	if err == nil && affected == 0 {
		return ErrNotFound
	}
	return err
}
