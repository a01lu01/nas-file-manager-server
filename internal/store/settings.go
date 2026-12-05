package store

import (
	"context"
	"database/sql"
	"errors"
)

const settingsKey = "web_administration_settings"

func (s *Store) ReadSettings(ctx context.Context) (string, error) {
	return s.ReadMetadata(ctx, settingsKey)
}

func (s *Store) ReadMetadata(ctx context.Context, key string) (string, error) {
	var value string
	err := s.db.QueryRowContext(ctx, "SELECT value FROM metadata WHERE key=?", key).Scan(&value)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return value, err
}

func (s *Store) WriteSettings(ctx context.Context, before, next string) (bool, error) {
	return s.WriteMetadata(ctx, settingsKey, before, next)
}

func (s *Store) WriteMetadata(ctx context.Context, key, before, next string) (bool, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	current := ""
	err = tx.QueryRowContext(ctx, "SELECT value FROM metadata WHERE key=?", key).Scan(&current)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return false, err
	}
	if current != before {
		return false, nil
	}
	_, err = tx.ExecContext(ctx, "INSERT INTO metadata(key,value) VALUES(?,?) ON CONFLICT(key) DO UPDATE SET value=excluded.value", key, next)
	if err != nil {
		return false, err
	}
	return true, tx.Commit()
}
