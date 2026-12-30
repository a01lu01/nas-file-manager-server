package store

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/base64"
	"errors"
)

func (s *Store) migrateShareLinks() error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	_, err = tx.Exec(`CREATE TABLE IF NOT EXISTS share_links (
        code TEXT PRIMARY KEY, purpose TEXT NOT NULL, share_id TEXT NOT NULL, UNIQUE(purpose, share_id)
    );
    CREATE TABLE IF NOT EXISTS share_creation_requests (
        owner TEXT NOT NULL, request_key TEXT NOT NULL, fingerprint TEXT NOT NULL,
        kind TEXT NOT NULL, share_id TEXT NOT NULL, expires_ms INTEGER NOT NULL,
        PRIMARY KEY(owner, request_key)
    );
    CREATE INDEX IF NOT EXISTS share_creation_expiry ON share_creation_requests(expires_ms);
    PRAGMA user_version=17;`)
	if err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) ShareCode(ctx context.Context, purpose, id string, now int64) (string, error) {
	const lookup = "SELECT code FROM share_links WHERE purpose=? AND share_id=?"
	var code string
	err := s.db.QueryRowContext(ctx, lookup, purpose, id).Scan(&code)
	if !errors.Is(err, sql.ErrNoRows) {
		return code, err
	}

	var table string
	switch purpose {
	case "share":
		table = "video_shares"
	case "folder-share":
		table = "folder_shares"
	case "image-share":
		table = "image_shares"
	default:
		return "", ErrNotFound
	}
	var raw [16]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", err
	}
	if _, err := s.db.ExecContext(ctx, "INSERT INTO share_links(code,purpose,share_id) "+
		"SELECT ?,?,id FROM "+table+" WHERE id=? AND revoked_ms=0 AND expires_ms>? "+
		"ON CONFLICT(purpose,share_id) DO NOTHING",
		base64.RawURLEncoding.EncodeToString(raw[:]), purpose, id, now); err != nil {
		return "", err
	}
	err = s.db.QueryRowContext(ctx, lookup, purpose, id).Scan(&code)
	return code, err
}

func (s *Store) ResolveShareCode(ctx context.Context, code string) (purpose, id string, err error) {
	err = s.db.QueryRowContext(ctx, "SELECT purpose,share_id FROM share_links WHERE code=?", code).Scan(&purpose, &id)
	return
}

type ShareCreation struct {
	Key, Fingerprint, Policy string
	ReuseExisting            bool
	// Only for explicit application rules. Never persist the validator or its inputs.
	AcceptReuse func(policy string, expires int64) bool
}

var ErrShareRulesConflict = errors.New("share_rules_conflict")

var ErrShareRequestConflict = errors.New("share_request_conflict")

func lookupShareCreation(ctx context.Context, db publicationQuery, owner, kind string, input ShareCreation) (string, error) {
	if input.Key == "" {
		return "", nil
	}
	var storedKind, fingerprint, id string
	err := db.QueryRowContext(ctx, "SELECT kind,fingerprint,share_id FROM share_creation_requests WHERE owner=? AND request_key=?",
		owner, input.Key).Scan(&storedKind, &fingerprint, &id)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	if storedKind != kind || fingerprint != input.Fingerprint {
		return "", ErrShareRequestConflict
	}
	return id, nil
}

func (s *Store) PriorShareCreation(ctx context.Context, owner, kind string, input ShareCreation) (string, error) {
	return lookupShareCreation(ctx, s.db, owner, kind, input)
}

func recordShareCreation(ctx context.Context, tx *sql.Tx, owner, kind, id string, expires int64, input ShareCreation) error {
	if input.Key == "" {
		return nil
	}
	if input.Policy == "" && input.AcceptReuse != nil {
		var raw string
		err := tx.QueryRowContext(ctx, "SELECT value FROM metadata WHERE key=?", "share_access/"+id).Scan(&raw)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if !input.AcceptReuse(raw, expires) {
			return ErrShareRulesConflict
		}
	}
	if input.Policy != "" {
		if _, err := tx.ExecContext(ctx, "INSERT INTO metadata(key,value) VALUES(?,?)", "share_access/"+id, input.Policy); err != nil {
			return err
		}
	}
	_, err := tx.ExecContext(ctx, "INSERT INTO share_creation_requests(owner,request_key,fingerprint,kind,share_id,expires_ms) VALUES(?,?,?,?,?,?)",
		owner, input.Key, input.Fingerprint, kind, id, expires)
	return err
}
