package store

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"time"

	_ "modernc.org/sqlite"
)

var ErrConflict = errors.New("idempotency_conflict")
var ErrQueueFull = errors.New("queue_full")
var ErrNotFound = errors.New("not_found")

type Store struct {
	db         *sql.DB
	InstanceID string
}

type Job struct {
	ID              string          `json:"id"`
	Owner           string          `json:"-"`
	Kind            string          `json:"kind"`
	State           string          `json:"state"`
	Request         json.RawMessage `json:"request"`
	RootRevision    string          `json:"-"`
	Result          json.RawMessage `json:"result,omitempty"`
	ErrorCode       string          `json:"error_code,omitempty"`
	CreatedMS       int64           `json:"created_ms"`
	UpdatedMS       int64           `json:"updated_ms"`
	CancelRequested bool            `json:"cancel_requested"`
	ConfirmedItems  int64           `json:"confirmed_items"`
	ConfirmedBytes  int64           `json:"confirmed_bytes"`
}

func ID() string {
	var value [16]byte
	if _, err := rand.Read(value[:]); err != nil {
		panic(err)
	}
	return hex.EncodeToString(value[:])
}

func Open(directory string) (*Store, error) {
	if err := os.MkdirAll(directory, 0700); err != nil {
		return nil, err
	}
	db, err := sql.Open("sqlite", filepath.Join(directory, "nfm.db"))
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	s := &Store{db: db}
	if err = s.initialize(); err != nil {
		db.Close()
		return nil, err
	}
	return s, nil
}

func (s *Store) initialize() error {
	var schema int
	if err := s.db.QueryRow("PRAGMA user_version").Scan(&schema); err != nil {
		return err
	}
	if schema > 1 {
		return errors.New("database_version_unsupported")
	}
	_, err := s.db.Exec(`PRAGMA journal_mode=WAL; PRAGMA synchronous=FULL; PRAGMA busy_timeout=5000;
	PRAGMA journal_size_limit=67108864; PRAGMA max_page_count=131072;
	CREATE TABLE IF NOT EXISTS metadata (key TEXT PRIMARY KEY,value TEXT NOT NULL);
	CREATE TABLE IF NOT EXISTS jobs (
	 id TEXT PRIMARY KEY, owner TEXT NOT NULL, idempotency_key TEXT NOT NULL,
	 fingerprint TEXT NOT NULL, kind TEXT NOT NULL, state TEXT NOT NULL,
	 request_json TEXT NOT NULL, root_revision TEXT NOT NULL, result_json TEXT NOT NULL DEFAULT '{}',
	 error_code TEXT NOT NULL DEFAULT '', created_ms INTEGER NOT NULL, updated_ms INTEGER NOT NULL,
	 cancel_requested INTEGER NOT NULL DEFAULT 0, confirmed_items INTEGER NOT NULL DEFAULT 0,
	 confirmed_bytes INTEGER NOT NULL DEFAULT 0, UNIQUE(owner,idempotency_key));
	CREATE INDEX IF NOT EXISTS jobs_queue ON jobs(state,created_ms);
	CREATE INDEX IF NOT EXISTS jobs_owner ON jobs(owner,created_ms DESC);
	CREATE TABLE IF NOT EXISTS uploads (
	 id TEXT PRIMARY KEY,owner TEXT NOT NULL,root_id TEXT NOT NULL,root_revision TEXT NOT NULL,
	 path TEXT NOT NULL,temp_path TEXT NOT NULL,identity TEXT NOT NULL,expected_size INTEGER NOT NULL,
	 state TEXT NOT NULL,final_path TEXT NOT NULL DEFAULT '',error_code TEXT NOT NULL DEFAULT '',
	 created_ms INTEGER NOT NULL,updated_ms INTEGER NOT NULL);
	PRAGMA user_version=1;`)
	if err != nil {
		return err
	}
	if _, err = s.db.Exec("INSERT OR IGNORE INTO metadata VALUES('instance_id',?)", ID()); err != nil {
		return err
	}
	if err = s.db.QueryRow("SELECT value FROM metadata WHERE key='instance_id'").Scan(&s.InstanceID); err != nil {
		return err
	}
	// Running writes need object verification after a process restart. Queued intents remain queued.
	_, err = s.db.Exec("UPDATE jobs SET state='needs_verification',error_code='process_interrupted',updated_ms=? WHERE state IN ('running','stopping')", time.Now().UnixMilli())
	return err
}

func (s *Store) Close() error { return s.db.Close() }

const jobColumns = `id,owner,kind,state,request_json,root_revision,result_json,error_code,
created_ms,updated_ms,cancel_requested,confirmed_items,confirmed_bytes`

type scanner interface{ Scan(...any) error }

func scanJob(row scanner) (Job, error) {
	var j Job
	var request, result string
	err := row.Scan(&j.ID, &j.Owner, &j.Kind, &j.State, &request, &j.RootRevision, &result, &j.ErrorCode,
		&j.CreatedMS, &j.UpdatedMS, &j.CancelRequested, &j.ConfirmedItems, &j.ConfirmedBytes)
	j.Request, j.Result = json.RawMessage(request), json.RawMessage(result)
	if errors.Is(err, sql.ErrNoRows) {
		err = ErrNotFound
	}
	return j, err
}

func (s *Store) Submit(ctx context.Context, j Job, key, fingerprint string, limit int) (Job, bool, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Job{}, false, err
	}
	defer tx.Rollback()
	var previousID, previousFingerprint string
	err = tx.QueryRowContext(ctx, "SELECT id,fingerprint FROM jobs WHERE owner=? AND idempotency_key=?", j.Owner, key).Scan(&previousID, &previousFingerprint)
	if err == nil {
		if previousFingerprint != fingerprint {
			return Job{}, false, ErrConflict
		}
		previous, err := scanJob(tx.QueryRowContext(ctx, "SELECT "+jobColumns+" FROM jobs WHERE id=?", previousID))
		return previous, false, err
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return Job{}, false, err
	}
	var queued int
	if err = tx.QueryRowContext(ctx, "SELECT count(*) FROM jobs WHERE state IN ('queued','running','stopping')").Scan(&queued); err != nil {
		return Job{}, false, err
	}
	if queued >= limit {
		return Job{}, false, ErrQueueFull
	}
	j.ID, j.State = ID(), "queued"
	j.CreatedMS, j.UpdatedMS = time.Now().UnixMilli(), time.Now().UnixMilli()
	j.Result = json.RawMessage(`{}`)
	_, err = tx.ExecContext(ctx, `INSERT INTO jobs(id,owner,idempotency_key,fingerprint,kind,state,request_json,root_revision,created_ms,updated_ms)
	 VALUES(?,?,?,?,?,?,?,?,?,?)`, j.ID, j.Owner, key, fingerprint, j.Kind, j.State, string(j.Request), j.RootRevision, j.CreatedMS, j.UpdatedMS)
	if err != nil {
		return Job{}, false, err
	}
	return j, true, tx.Commit()
}

func (s *Store) GetJob(ctx context.Context, id, owner string) (Job, error) {
	return scanJob(s.db.QueryRowContext(ctx, "SELECT "+jobColumns+" FROM jobs WHERE id=? AND owner=?", id, owner))
}

func (s *Store) ListJobs(ctx context.Context, owner string) ([]Job, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT "+jobColumns+" FROM jobs WHERE owner=? ORDER BY created_ms DESC,id DESC LIMIT 100", owner)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	jobs := []Job{}
	for rows.Next() {
		j, err := scanJob(rows)
		if err != nil {
			return nil, err
		}
		jobs = append(jobs, j)
	}
	return jobs, rows.Err()
}

func (s *Store) Claim(ctx context.Context) (Job, error) {
	return scanJob(s.db.QueryRowContext(ctx, `UPDATE jobs SET state='running',updated_ms=? WHERE id=(
	 SELECT id FROM jobs WHERE state='queued' AND cancel_requested=0 ORDER BY created_ms,id LIMIT 1)
	 RETURNING `+jobColumns, time.Now().UnixMilli()))
}

func (s *Store) Cancel(ctx context.Context, id, owner string) (Job, error) {
	_, err := s.db.ExecContext(ctx, `UPDATE jobs SET cancel_requested=1,
	 state=CASE WHEN state='queued' THEN 'stopped' ELSE 'stopping' END,updated_ms=?
	 WHERE id=? AND owner=? AND state IN ('queued','running','stopping')`, time.Now().UnixMilli(), id, owner)
	if err != nil {
		return Job{}, err
	}
	return s.GetJob(ctx, id, owner)
}

func (s *Store) SaveJob(ctx context.Context, j Job) error {
	_, err := s.db.ExecContext(ctx, `UPDATE jobs SET state=CASE WHEN cancel_requested=1 AND ?='running' THEN 'stopping' ELSE ? END,result_json=?,error_code=?,
	 confirmed_items=?,confirmed_bytes=?,updated_ms=? WHERE id=?`, j.State, j.State, string(j.Result), j.ErrorCode,
		j.ConfirmedItems, j.ConfirmedBytes, time.Now().UnixMilli(), j.ID)
	return err
}

func (s *Store) IsCancelled(ctx context.Context, id string) (bool, error) {
	var cancelled bool
	err := s.db.QueryRowContext(ctx, "SELECT cancel_requested FROM jobs WHERE id=?", id).Scan(&cancelled)
	return cancelled, err
}
