package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
)

const oaGrantSchema = `BEGIN;
CREATE TABLE IF NOT EXISTS oa_grants(
 id TEXT PRIMARY KEY, owner TEXT NOT NULL, request_key TEXT NOT NULL, scope TEXT NOT NULL,
 expires INTEGER NOT NULL, state TEXT NOT NULL, record TEXT NOT NULL,
 UNIQUE(owner,request_key));
CREATE INDEX IF NOT EXISTS oa_grant_scope ON oa_grants(scope,state);
CREATE INDEX IF NOT EXISTS oa_grant_expiry ON oa_grants(state,expires);
PRAGMA user_version=28;COMMIT;`

type TemporaryGrant struct {
	ID, Owner, Key, Intent, Scope                               string
	User, Principal, Root, Revision, Name, Identity, Base, Mode string
	Created, Expires, Verified                                  int64
	State, Actor, Ticket                                        string
	Baseline                                                    json.RawMessage `json:",omitempty"`
	Before, After                                               string
	Revoke                                                      bool
}

func (s *Store) SaveGrants(ctx context.Context, items []TemporaryGrant) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, v := range items {
		raw, err := json.Marshal(v)
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO oa_grants(id,owner,request_key,scope,expires,state,record) VALUES(?,?,?,?,?,?,?)
 ON CONFLICT(id) DO UPDATE SET state=excluded.state,record=excluded.record`, v.ID, v.Owner, v.Key, v.Scope, v.Expires, v.State, string(raw))
		if err != nil {
			return err
		}
	}
	return tx.Commit()
}
func (s *Store) TemporaryGrant(ctx context.Context, owner, id, key string) (v TemporaryGrant, err error) {
	var raw string
	by, arg := "id", id
	if key != "" {
		by, arg = "request_key", key
	}
	err = s.db.QueryRowContext(ctx, "SELECT record FROM oa_grants WHERE owner=? AND "+by+"=?", owner, arg).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		err = ErrNotFound
	} else if err == nil {
		err = json.Unmarshal([]byte(raw), &v)
	}
	return
}
func (s *Store) OpenGrants(ctx context.Context, scope string) ([]TemporaryGrant, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT record FROM oa_grants WHERE scope=? AND state NOT IN ('expired','revoked') ORDER BY expires,id", scope)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []TemporaryGrant
	for rows.Next() {
		var raw string
		var v TemporaryGrant
		if err = rows.Scan(&raw); err != nil {
			return nil, err
		}
		if err = json.Unmarshal([]byte(raw), &v); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}
func (s *Store) PendingGrantScopes(ctx context.Context, now int64, all bool) ([]string, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT DISTINCT scope FROM oa_grants WHERE state IN ('pending','revoking') OR state='active' AND (expires<=? OR ?)`, now, all)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var key string
		if err := rows.Scan(&key); err != nil {
			return nil, err
		}
		out = append(out, key)
	}
	return out, rows.Err()
}
