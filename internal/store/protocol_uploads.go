package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"
)

// ProtocolUpload is the private durable record. Handlers return an explicit
// public view so that local identities and ACL snapshots stay on the NAS.
type ProtocolUpload struct {
	TaskNumber              string `json:",omitempty"`
	ID                      string
	Deferred                bool   `json:",omitempty"`
	DeferredCleanup         string `json:",omitempty"`
	Owner                   string
	ClientID                string
	RootID                  string
	Protocol                string
	Path                    string
	ExpectedSize            int64
	State                   string
	ErrorCode               string
	CreatedMS               int64
	UpdatedMS               int64
	UID                     uint32
	RootRevision            string
	LocalRevision           string
	ParentIdentity          string
	Namespace               string
	NamespaceIdentity       string
	RemoteNamespaceIdentity string
	ProbePath               string
	ProbeIdentity           string
	MarkerIdentity          string
	TemplateACL             []byte
	StageDirectory          string
	StagedNamespace         string
	DataIdentity            string
	RemoteDataIdentity      string
	DataModifiedNS          int64
	FinalPath               string
	ACLRestored             bool
	CleanupError            string
	FinalVersion            string
	FinalModifiedMS         int64
	EventSequence           int64
}

func scanProtocolUpload(row scanner) (ProtocolUpload, error) {
	var record string
	err := row.Scan(&record)
	if errors.Is(err, sql.ErrNoRows) {
		return ProtocolUpload{}, ErrNotFound
	}
	if err != nil {
		return ProtocolUpload{}, err
	}
	var result ProtocolUpload
	err = json.Unmarshal([]byte(record), &result)
	return result, err
}

func (s *Store) RegisterProtocolUpload(ctx context.Context, u ProtocolUpload, key, fingerprint string, limit int) (ProtocolUpload, bool, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return ProtocolUpload{}, false, err
	}
	defer tx.Rollback()
	var previous, previousFingerprint string
	err = tx.QueryRowContext(ctx, "SELECT record_json,fingerprint FROM protocol_uploads WHERE owner=? AND idempotency_key=?", u.Owner, key).Scan(&previous, &previousFingerprint)
	if err == nil {
		if fingerprint != previousFingerprint {
			return ProtocolUpload{}, false, ErrConflict
		}
		var stored ProtocolUpload
		err = json.Unmarshal([]byte(previous), &stored)
		return stored, false, err
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return ProtocolUpload{}, false, err
	}
	var count int
	err = tx.QueryRowContext(ctx, `SELECT
	 (SELECT count(*) FROM uploads WHERE state NOT IN ('completed','cancelled','failed'))+
	 (SELECT count(*) FROM protocol_uploads WHERE state NOT IN ('completed','cancelled','failed'))`).Scan(&count)
	if err != nil {
		return ProtocolUpload{}, false, err
	}
	if count >= limit && u.DeferredCleanup == "" {
		return ProtocolUpload{}, false, ErrQueueFull
	}
	u.State = "preparing"
	if u.DeferredCleanup != "" {
		u.State = "cancelled"
	}
	u.CreatedMS = time.Now().UnixMilli()
	u.UpdatedMS = u.CreatedMS
	u.TaskNumber, err = nextTaskNumber(ctx, tx, "U", u.CreatedMS)
	if err != nil {
		return ProtocolUpload{}, false, err
	}
	body, err := json.Marshal(u)
	if err != nil {
		return ProtocolUpload{}, false, err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO protocol_uploads(id,owner,idempotency_key,fingerprint,root_id,path,state,record_json,created_ms,updated_ms) VALUES(?,?,?,?,?,?,?,?,?,?)`, u.ID, u.Owner, key, fingerprint, u.RootID, u.Path, u.State, string(body), u.CreatedMS, u.UpdatedMS)
	if err != nil {
		return ProtocolUpload{}, false, err
	}
	return u, true, tx.Commit()
}

func (s *Store) GetProtocolUpload(ctx context.Context, id, owner string) (ProtocolUpload, error) {
	return scanProtocolUpload(s.db.QueryRowContext(ctx, "SELECT record_json FROM protocol_uploads WHERE id=? AND owner=?", id, owner))
}

func (s *Store) ListProtocolUploads(ctx context.Context, owner string) ([]ProtocolUpload, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT record_json FROM protocol_uploads WHERE owner=? AND json_extract(record_json,'$.DeferredCleanup') IS NULL ORDER BY created_ms DESC,id DESC LIMIT 100", owner)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := []ProtocolUpload{}
	for rows.Next() {
		upload, err := scanProtocolUpload(rows)
		if err != nil {
			return nil, err
		}
		result = append(result, upload)
	}
	return result, rows.Err()
}

func (s *Store) SaveProtocolUpload(ctx context.Context, u ProtocolUpload) error {
	u.UpdatedMS = time.Now().UnixMilli()
	statement := "UPDATE protocol_uploads SET state=?,record_json=?,updated_ms=? WHERE id=? AND owner=?"
	if u.State == "completed" && s.UploadEventsEnabled(u.RootID) && u.FinalVersion != "" {
		tx, err := s.db.BeginTx(ctx, nil)
		if err != nil {
			return err
		}
		defer tx.Rollback()
		previous, err := scanProtocolUpload(tx.QueryRowContext(ctx, "SELECT record_json FROM protocol_uploads WHERE id=? AND owner=?", u.ID, u.Owner))
		if err != nil {
			return err
		}
		event := UploadEvent{SourceKind: "protocol_upload", SourceID: u.ID, Owner: u.Owner, RootID: u.RootID, RootRevision: u.RootRevision, Path: u.FinalPath, ObjectID: eventObject(u.RootRevision, u.RemoteDataIdentity), Version: u.FinalVersion, SizeBytes: u.ExpectedSize, ModifiedMS: u.FinalModifiedMS, TransportHint: u.Protocol}
		if !u.ACLRestored {
			return errors.New("upload_acl_not_verified")
		}
		u.EventSequence, err = s.appendUploadEvent(ctx, tx, event, previous.EventSequence)
		if err != nil {
			return err
		}
		body, err := json.Marshal(u)
		if err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, statement, u.State, string(body), u.UpdatedMS, u.ID, u.Owner); err != nil {
			return err
		}
		return tx.Commit()
	}
	body, err := json.Marshal(u)
	if err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx, statement, u.State, string(body), u.UpdatedMS, u.ID, u.Owner)
	return err
}
