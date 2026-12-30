package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"
)

type IntakePolicy struct {
	RestoredFrom  int64    `json:"restored_from,omitempty"`
	WatchRoot     string   `json:"watch_root,omitempty"`
	WatchRevision string   `json:"watch_revision,omitempty"`
	Batch         string   `json:"batch_id,omitempty"`
	Item          string   `json:"item_id,omitempty"`
	Mode          string   `json:"mode,omitempty"`
	Commit        string   `json:"commit_mode,omitempty"`
	Max           int64    `json:"max_size_bytes,omitempty"`
	Allowed       []string `json:"allowed_mime_types,omitempty"`
	Validate      bool     `json:"validate_content,omitempty"`
	Unpacked      int64    `json:"max_unpacked_bytes,omitempty"`
	Attachment    string   `json:"attachment_id,omitempty"`
	Grant         string   `json:"grant_id,omitempty"`
	Detected      string   `json:"detected_mime,omitempty"`
	Seal          string   `json:"sealed_version,omitempty"`
	Last          int64    `json:"last_activity_ms,omitempty"`
	Ready         int64    `json:"ready_ms,omitempty"`
	Cleanup       string   `json:"cleanup_state,omitempty"`
	CleanupDue    int64    `json:"cleanup_due_ms,omitempty"`
	Cleaned       int64    `json:"cleanup_completed_ms,omitempty"`
}
type Upload struct {
	Policy          *IntakePolicy `json:"-"`
	TaskNumber      string        `json:"task_number,omitempty"`
	ID              string        `json:"id"`
	Owner           string        `json:"-"`
	RootID          string        `json:"root_id"`
	RootRevision    string        `json:"-"`
	ParentIdentity  string        `json:"-"`
	Path            string        `json:"path"`
	TempPath        string        `json:"temporary_path"`
	Identity        string        `json:"-"`
	ExpectedSize    int64         `json:"expected_size"`
	State           string        `json:"state"`
	FinalPath       string        `json:"final_path,omitempty"`
	ErrorCode       string        `json:"error_code,omitempty"`
	CreatedMS       int64         `json:"created_ms"`
	UpdatedMS       int64         `json:"updated_ms"`
	FinalVersion    string        `json:"-"`
	FinalModifiedMS int64         `json:"-"`
	EventSequence   int64         `json:"-"`
}

const uploadColumns = `id,owner,root_id,root_revision,parent_identity,path,temp_path,identity,expected_size,state,final_path,error_code,created_ms,updated_ms,final_version,final_modified_ms,event_sequence,task_number,coalesce((select policy from oa_intake where upload_id=uploads.id),'')`

func scanUpload(row scanner) (Upload, error) {
	var u Upload
	var raw string
	err := row.Scan(&u.ID, &u.Owner, &u.RootID, &u.RootRevision, &u.ParentIdentity, &u.Path, &u.TempPath, &u.Identity, &u.ExpectedSize, &u.State, &u.FinalPath, &u.ErrorCode, &u.CreatedMS, &u.UpdatedMS, &u.FinalVersion, &u.FinalModifiedMS, &u.EventSequence, &u.TaskNumber, &raw)
	if err == nil && raw != "" {
		err = json.Unmarshal([]byte(raw), &u.Policy)
		if err == nil && u.Policy == nil {
			err = ErrConflict
		}
	}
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
	if u.Policy != nil {
		if err = tx.QueryRowContext(ctx, "SELECT COUNT(*) FROM oa_intake WHERE owner=? AND batch_id=?", u.Owner, u.Policy.Batch).Scan(&count); err != nil {
			return Upload{}, false, err
		}
		if count >= 100 {
			return Upload{}, false, ErrQueueFull
		}
	}
	if err = tx.QueryRowContext(ctx, `SELECT
	 (SELECT count(*) FROM uploads WHERE state NOT IN ('completed','cancelled','failed','expired'))+
	 (SELECT count(*) FROM protocol_uploads WHERE state NOT IN ('completed','cancelled','failed','expired'))`).Scan(&count); err != nil {
		return Upload{}, false, err
	}
	if count >= limit {
		return Upload{}, false, ErrQueueFull
	}
	u.State = "preparing"
	u.CreatedMS = time.Now().UnixMilli()
	u.UpdatedMS = u.CreatedMS
	u.TaskNumber, err = nextTaskNumber(ctx, tx, "U", u.CreatedMS)
	if err != nil {
		return Upload{}, false, err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO uploads(task_number,id,owner,root_id,root_revision,parent_identity,path,temp_path,identity,expected_size,state,created_ms,updated_ms,idempotency_key,fingerprint)
	 VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`, u.TaskNumber, u.ID, u.Owner, u.RootID, u.RootRevision, u.ParentIdentity, u.Path, u.TempPath, u.Identity, u.ExpectedSize, u.State, u.CreatedMS, u.UpdatedMS, key, fingerprint)
	if err != nil {
		return Upload{}, false, err
	}
	if p := u.Policy; p != nil {
		p.Last = u.CreatedMS
		raw, _ := json.Marshal(p)
		if _, e := tx.ExecContext(ctx, "INSERT INTO oa_intake(upload_id,owner,batch_id,item_id,policy) VALUES(?,?,?,?,?)", u.ID, u.Owner, p.Batch, p.Item, string(raw)); e != nil {
			return Upload{}, false, e
		}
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
	emit := u.State == "completed" && s.UploadEventsEnabled(u.RootID) && u.FinalVersion != ""
	if u.Policy == nil && !emit {
		_, err := s.db.ExecContext(ctx, statement, arguments...)
		return err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if u.Policy != nil {
		if u.State == "completed" && u.Policy.Attachment != "" {
			if err = appendAttachment(ctx, tx, u); err != nil {
				return err
			}
		}
		raw, _ := json.Marshal(u.Policy)
		res, e := tx.ExecContext(ctx, "UPDATE oa_intake SET policy=? WHERE upload_id=? AND owner=?", string(raw), u.ID, u.Owner)
		if e != nil {
			return e
		}
		if n, e := res.RowsAffected(); e != nil || n != 1 {
			return ErrConflict
		}
		if !emit {
			if _, e = tx.ExecContext(ctx, statement, arguments...); e != nil {
				return e
			}
			return tx.Commit()
		}
	}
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
	err := s.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM uploads WHERE root_id=? AND state NOT IN ('completed','cancelled','failed','expired') AND (path=? OR instr(path,?)=1))
	 OR EXISTS(SELECT 1 FROM protocol_uploads WHERE root_id=? AND state NOT IN ('completed','cancelled','failed','expired') AND (path=? OR instr(path,?)=1))`, root, source, source+"/", root, source, source+"/").Scan(&active)
	return active, err
}

func (s *Store) Intakes(ctx context.Context, owner, batch string, now int64) ([]Upload, error) {
	q := "SELECT " + uploadColumns + " FROM uploads WHERE id IN (SELECT upload_id FROM oa_intake WHERE owner=? AND batch_id=?) ORDER BY created_ms,id LIMIT 101"
	args := []any{owner, batch}
	if owner == "" {
		q = "SELECT " + uploadColumns + ` FROM uploads WHERE id IN(SELECT upload_id FROM oa_intake)
        AND (state IN ('validating','committing','cancelling','preparing') OR
          id IN (SELECT upload_id FROM oa_intake WHERE json_extract(policy,'$.cleanup_state')='pending') OR
          state IN ('registered','receiving','ready') AND (updated_ms<=? OR created_ms<=? OR id IN (SELECT upload_id FROM oa_intake WHERE coalesce(json_extract(policy,'$.ready_ms'),json_extract(policy,'$.last_activity_ms'))<=?)))
        ORDER BY updated_ms LIMIT 256`
		args = []any{now - 60000, now - 7*86400000, now - 86400000}
	}
	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Upload{}
	for rows.Next() {
		u, err := scanUpload(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, u)
	}
	return out, rows.Err()
}
