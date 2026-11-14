package store

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

type Upload struct {
	ID              string `json:"id"`
	Owner           string `json:"-"`
	RootID          string `json:"root_id"`
	RootRevision    string `json:"-"`
	ParentIdentity  string `json:"-"`
	Path            string `json:"path"`
	TempPath        string `json:"temporary_path"`
	Identity        string `json:"-"`
	ExpectedSize    int64  `json:"expected_size"`
	State           string `json:"state"`
	FinalPath       string `json:"final_path,omitempty"`
	ErrorCode       string `json:"error_code,omitempty"`
	CreatedMS       int64  `json:"created_ms"`
	UpdatedMS       int64  `json:"updated_ms"`
	FinalVersion    string `json:"-"`
	FinalModifiedMS int64  `json:"-"`
	EventSequence   int64  `json:"-"`
}

const uploadColumns = `id,owner,root_id,root_revision,parent_identity,path,temp_path,identity,expected_size,state,final_path,error_code,created_ms,updated_ms,final_version,final_modified_ms,event_sequence`

func scanUpload(row scanner) (Upload, error) {
	var u Upload
	err := row.Scan(&u.ID, &u.Owner, &u.RootID, &u.RootRevision, &u.ParentIdentity, &u.Path, &u.TempPath, &u.Identity, &u.ExpectedSize, &u.State, &u.FinalPath, &u.ErrorCode, &u.CreatedMS, &u.UpdatedMS, &u.FinalVersion, &u.FinalModifiedMS, &u.EventSequence)
	if errors.Is(err, sql.ErrNoRows) {
		err = ErrNotFound
	}
	return u, err
}

func (s *Store) RegisterUpload(ctx context.Context, u Upload, key, fingerprint string, limit int) (Upload, bool, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Upload{}, false, err
	}
	defer tx.Rollback()
	var previousID, previousFingerprint string
	err = tx.QueryRowContext(ctx, "SELECT id,fingerprint FROM uploads WHERE owner=? AND idempotency_key=?", u.Owner, key).Scan(&previousID, &previousFingerprint)
	if err == nil {
		if fingerprint != previousFingerprint {
			return Upload{}, false, ErrConflict
		}
		previous, err := scanUpload(tx.QueryRowContext(ctx, "SELECT "+uploadColumns+" FROM uploads WHERE id=?", previousID))
		return previous, false, err
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return Upload{}, false, err
	}
	var count int
	if err = tx.QueryRowContext(ctx, `SELECT
	 (SELECT count(*) FROM uploads WHERE state NOT IN ('completed','cancelled','failed'))+
	 (SELECT count(*) FROM protocol_uploads WHERE state NOT IN ('completed','cancelled','failed'))`).Scan(&count); err != nil {
		return Upload{}, false, err
	}
	if count >= limit {
		return Upload{}, false, ErrQueueFull
	}
	u.State = "preparing"
	u.CreatedMS = time.Now().UnixMilli()
	u.UpdatedMS = u.CreatedMS
	_, err = tx.ExecContext(ctx, `INSERT INTO uploads(id,owner,root_id,root_revision,parent_identity,path,temp_path,identity,expected_size,state,created_ms,updated_ms,idempotency_key,fingerprint)
	 VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?)`, u.ID, u.Owner, u.RootID, u.RootRevision, u.ParentIdentity, u.Path, u.TempPath, u.Identity, u.ExpectedSize, u.State, u.CreatedMS, u.UpdatedMS, key, fingerprint)
	if err != nil {
		return Upload{}, false, err
	}
	return u, true, tx.Commit()
}

func (s *Store) GetUpload(ctx context.Context, id, owner string) (Upload, error) {
	return scanUpload(s.db.QueryRowContext(ctx, "SELECT "+uploadColumns+" FROM uploads WHERE id=? AND owner=?", id, owner))
}

func (s *Store) ListUploads(ctx context.Context, owner string) ([]Upload, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT "+uploadColumns+" FROM uploads WHERE owner=? ORDER BY created_ms DESC,id DESC LIMIT 100", owner)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := []Upload{}
	for rows.Next() {
		upload, err := scanUpload(rows)
		if err != nil {
			return nil, err
		}
		result = append(result, upload)
	}
	return result, rows.Err()
}

func (s *Store) SaveUpload(ctx context.Context, u Upload) error {
	statement := "UPDATE uploads SET temp_path=?,identity=?,state=?,final_path=?,error_code=?,updated_ms=?,final_version=?,final_modified_ms=? WHERE id=? AND owner=?"
	arguments := []any{u.TempPath, u.Identity, u.State, u.FinalPath, u.ErrorCode, time.Now().UnixMilli(), u.FinalVersion, u.FinalModifiedMS, u.ID, u.Owner}
	if u.State != "completed" || !s.UploadEventsEnabled(u.RootID) || u.FinalVersion == "" {
		_, err := s.db.ExecContext(ctx, statement, arguments...)
		return err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var previous int64
	if err = tx.QueryRowContext(ctx, "SELECT event_sequence FROM uploads WHERE id=? AND owner=?", u.ID, u.Owner).Scan(&previous); err != nil {
		return err
	}
	event := UploadEvent{SourceKind: "http_upload", SourceID: u.ID, Owner: u.Owner, RootID: u.RootID, RootRevision: u.RootRevision, Path: u.FinalPath, ObjectID: eventObject(u.RootRevision, u.Identity), Version: u.FinalVersion, SizeBytes: u.ExpectedSize, ModifiedMS: u.FinalModifiedMS}
	sequence, err := s.appendUploadEvent(ctx, tx, event, previous)
	if err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, statement, arguments...); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, "UPDATE uploads SET event_sequence=? WHERE id=? AND owner=?", sequence, u.ID, u.Owner); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) HasActiveUpload(ctx context.Context, root, source string) (bool, error) {
	var active bool
	err := s.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM uploads WHERE root_id=? AND state NOT IN ('completed','cancelled','failed') AND (path=? OR instr(path,?)=1))
	 OR EXISTS(SELECT 1 FROM protocol_uploads WHERE root_id=? AND state NOT IN ('completed','cancelled','failed') AND (path=? OR instr(path,?)=1))`, root, source, source+"/", root, source, source+"/").Scan(&active)
	return active, err
}
