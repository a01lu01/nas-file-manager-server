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
	"strings"
	"sync"
	"syscall"
	"time"

	"golang.org/x/sys/unix"

	_ "modernc.org/sqlite"
)

const schemaVersion = 28

var ErrConflict = errors.New("idempotency_conflict")
var ErrQueueFull = errors.New("queue_full")
var ErrNotFound = errors.New("not_found")

type Store struct {
	db             *sql.DB
	InstanceID     string
	lock           *os.File
	closeOnce      sync.Once
	closeErr       error
	eventRoots     map[string]bool
	eventLimit     int
	eventRetention time.Duration
}

type Job struct {
	TaskNumber      string          `json:"task_number,omitempty"`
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
	return OpenWithUploadEvents(directory, UploadEventPolicy{})
}

func OpenWithUploadEvents(directory string, policy UploadEventPolicy) (*Store, error) {
	if len(policy.RootIDs) > 0 && (policy.MaxRecords < 1 || policy.MaxRecords > 100000 || policy.RetentionDays < 1 || policy.RetentionDays > 365) {
		return nil, errors.New("invalid_upload_event_policy")
	}
	if err := os.MkdirAll(directory, 0700); err != nil {
		return nil, err
	}
	lock, err := os.OpenFile(filepath.Join(directory, "nfm.lock"), os.O_CREATE|os.O_RDWR|syscall.O_NOFOLLOW, 0600)
	if err != nil {
		return nil, err
	}
	if err = unix.Flock(int(lock.Fd()), unix.LOCK_EX|unix.LOCK_NB); err != nil {
		lock.Close()
		return nil, errors.New("database_in_use")
	}
	databasePath := filepath.Join(directory, "nfm.db")
	if err = prepareDatabaseFile(databasePath); err != nil {
		lock.Close()
		return nil, err
	}
	db, err := sql.Open("sqlite", databasePath)
	if err != nil {
		lock.Close()
		return nil, err
	}
	db.SetMaxOpenConns(1)
	s := &Store{db: db, lock: lock, eventRoots: map[string]bool{}, eventLimit: policy.MaxRecords, eventRetention: time.Duration(policy.RetentionDays) * 24 * time.Hour}
	for _, root := range policy.RootIDs {
		s.eventRoots[root] = true
	}
	if err = s.initialize(); err != nil {
		s.Close()
		return nil, err
	}
	if err = s.ensureMediaSchedule(); err != nil {
		s.Close()
		return nil, err
	}
	if err = s.ensureAccountBatches(); err != nil {
		s.Close()
		return nil, err
	}
	return s, nil
}

func prepareDatabaseFile(name string) error {
	file, err := os.OpenFile(name, os.O_CREATE|os.O_RDWR|syscall.O_NOFOLLOW, 0600)
	if err != nil {
		return err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return errors.New("database_file_unsupported")
	}
	return file.Chmod(0600)
}

func (s *Store) initialize() error {
	var schema int
	if err := s.db.QueryRow("PRAGMA user_version").Scan(&schema); err != nil {
		return err
	}
	if schema > schemaVersion {
		return errors.New("database_version_unsupported")
	}
	_, err := s.db.Exec(`PRAGMA journal_mode=WAL; PRAGMA synchronous=FULL; PRAGMA busy_timeout=5000;
	PRAGMA temp_store=MEMORY; PRAGMA cache_size=-8192;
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
	CREATE INDEX IF NOT EXISTS media_place_task ON jobs(json_extract(request_json,'$.media_id'),state) WHERE kind='media_place';
 CREATE INDEX IF NOT EXISTS media_place_receipt ON jobs(json_extract(request_json,'$.root_id'),json_extract(result_json,'$.target_identity'),json_extract(result_json,'$.target_version'))
     WHERE kind='media_place' AND state='succeeded';
    CREATE INDEX IF NOT EXISTS media_place_result ON jobs(root_revision,json_extract(request_json,'$.root_id'),json_extract(result_json,'$.target_path'))
	 WHERE kind='media_place' AND state='succeeded';
	CREATE INDEX IF NOT EXISTS media_auto_save_result ON jobs(json_extract(request_json,'$.root_id'),json_extract(result_json,'$.target_path'))
	 WHERE kind='media_place' AND json_extract(request_json,'$.auto_save_source')=1;
	CREATE TABLE IF NOT EXISTS uploads (
	 id TEXT PRIMARY KEY,owner TEXT NOT NULL,root_id TEXT NOT NULL,root_revision TEXT NOT NULL,
	 path TEXT NOT NULL,temp_path TEXT NOT NULL,identity TEXT NOT NULL,expected_size INTEGER NOT NULL,
	 state TEXT NOT NULL,final_path TEXT NOT NULL DEFAULT '',error_code TEXT NOT NULL DEFAULT '',
	 created_ms INTEGER NOT NULL,updated_ms INTEGER NOT NULL);
	`)
	if err != nil {
		return err
	}
	if schema < 2 {
		tx, err := s.db.Begin()
		if err != nil {
			return err
		}
		defer tx.Rollback()
		_, err = tx.Exec(`ALTER TABLE uploads ADD COLUMN idempotency_key TEXT;
		ALTER TABLE uploads ADD COLUMN fingerprint TEXT;
		ALTER TABLE uploads ADD COLUMN parent_identity TEXT NOT NULL DEFAULT '';
		CREATE UNIQUE INDEX uploads_idempotency ON uploads(owner,idempotency_key) WHERE idempotency_key IS NOT NULL;
		PRAGMA user_version=2;`)
		if err != nil {
			return err
		}
		if err = tx.Commit(); err != nil {
			return err
		}
	}
	if _, err = s.db.Exec("INSERT OR IGNORE INTO metadata VALUES('instance_id',?)", ID()); err != nil {
		return err
	}
	if schema < 3 {
		tx, err := s.db.Begin()
		if err != nil {
			return err
		}
		defer tx.Rollback()
		_, err = tx.Exec(`CREATE TABLE IF NOT EXISTS protocol_uploads(
		 id TEXT PRIMARY KEY,owner TEXT NOT NULL,idempotency_key TEXT NOT NULL,fingerprint TEXT NOT NULL,
		 root_id TEXT NOT NULL,path TEXT NOT NULL,state TEXT NOT NULL,record_json TEXT NOT NULL,
		 created_ms INTEGER NOT NULL,updated_ms INTEGER NOT NULL,UNIQUE(owner,idempotency_key));
		 CREATE INDEX IF NOT EXISTS protocol_uploads_owner ON protocol_uploads(owner,created_ms DESC);
		 PRAGMA user_version=3;`)
		if err != nil {
			return err
		}
		if err = tx.Commit(); err != nil {
			return err
		}
	}
	if schema < 4 {
		tx, err := s.db.Begin()
		if err != nil {
			return err
		}
		defer tx.Rollback()
		_, err = tx.Exec(`ALTER TABLE uploads ADD COLUMN final_version TEXT NOT NULL DEFAULT '';
		 ALTER TABLE uploads ADD COLUMN final_modified_ms INTEGER NOT NULL DEFAULT 0;
		 ALTER TABLE uploads ADD COLUMN event_sequence INTEGER NOT NULL DEFAULT 0;
		 CREATE TABLE upload_events (
		  sequence INTEGER PRIMARY KEY AUTOINCREMENT,source_kind TEXT NOT NULL,source_id TEXT NOT NULL,
		  owner TEXT NOT NULL,root_id TEXT NOT NULL,root_revision TEXT NOT NULL,path TEXT NOT NULL,
		  object_id TEXT NOT NULL,version TEXT NOT NULL,size_bytes INTEGER NOT NULL,modified_ms INTEGER NOT NULL,
		  committed_ms INTEGER NOT NULL,transport_hint TEXT NOT NULL DEFAULT '',UNIQUE(source_kind,source_id));
		 CREATE INDEX upload_events_feed ON upload_events(owner,root_id,sequence);
		 CREATE INDEX upload_events_time ON upload_events(committed_ms);
		 CREATE TABLE upload_event_retention (
		  owner TEXT NOT NULL,root_id TEXT NOT NULL,removed_through INTEGER NOT NULL,removed_count INTEGER NOT NULL,
		  PRIMARY KEY(owner,root_id));
		 PRAGMA user_version=4;`)
		if err != nil {
			return err
		}
		if err = tx.Commit(); err != nil {
			return err
		}
	}
	if err = s.db.QueryRow("SELECT value FROM metadata WHERE key='instance_id'").Scan(&s.InstanceID); err != nil {
		return err
	}
	if schema < 5 {
		_, err = s.db.Exec(`BEGIN;
		 CREATE TABLE IF NOT EXISTS monitor_roots(root_id TEXT PRIMARY KEY,record_json TEXT NOT NULL);
		 CREATE TABLE IF NOT EXISTS monitor_candidates(id TEXT PRIMARY KEY,root_id TEXT NOT NULL,revision TEXT NOT NULL,path TEXT NOT NULL,updated_ms INTEGER NOT NULL,record_json TEXT NOT NULL);
		 CREATE INDEX IF NOT EXISTS monitor_candidates_page ON monitor_candidates(root_id,revision,updated_ms DESC,id DESC);
		 CREATE INDEX IF NOT EXISTS upload_events_object ON upload_events(root_id,root_revision,object_id,version);
		 PRAGMA user_version=5; COMMIT;`)
		if err != nil {
			s.db.Exec("ROLLBACK")
			return err
		}
	}
	if schema < 6 {
		_, err = s.db.Exec(`BEGIN;
		 CREATE TABLE IF NOT EXISTS monitor_changes(sequence INTEGER PRIMARY KEY AUTOINCREMENT,id TEXT NOT NULL UNIQUE,root_id TEXT NOT NULL,revision TEXT NOT NULL,observed_ms INTEGER NOT NULL,record_json TEXT NOT NULL);
		 CREATE INDEX IF NOT EXISTS monitor_changes_page ON monitor_changes(root_id,revision,sequence DESC);
		 CREATE INDEX IF NOT EXISTS monitor_changes_retention ON monitor_changes(root_id,observed_ms);
		 PRAGMA user_version=6; COMMIT;`)
		if err != nil {
			s.db.Exec("ROLLBACK")
			return err
		}
	}
	if schema < 7 {
		_, err = s.db.Exec(`BEGIN;
		 CREATE TABLE IF NOT EXISTS videos(id TEXT PRIMARY KEY,creator TEXT NOT NULL,current_asset_id TEXT NOT NULL,published_asset_id TEXT NOT NULL DEFAULT '',mapping_revision INTEGER NOT NULL,created_ms INTEGER NOT NULL,updated_ms INTEGER NOT NULL);
		 CREATE INDEX IF NOT EXISTS videos_page ON videos(created_ms DESC,id DESC);
		 CREATE UNIQUE INDEX IF NOT EXISTS videos_current_asset ON videos(current_asset_id);
		 CREATE TABLE IF NOT EXISTS video_assets(id TEXT PRIMARY KEY,video_id TEXT NOT NULL,root_id TEXT NOT NULL,root_revision TEXT NOT NULL,parent_identity TEXT NOT NULL,name TEXT NOT NULL,path TEXT NOT NULL,identity TEXT NOT NULL,version TEXT NOT NULL,read_revision TEXT NOT NULL,read_parent_identity TEXT NOT NULL,read_identity TEXT NOT NULL,read_version TEXT NOT NULL,size_bytes INTEGER NOT NULL,modified_ms INTEGER NOT NULL,media_type TEXT NOT NULL,header_checked_ms INTEGER NOT NULL,state TEXT NOT NULL,reason TEXT NOT NULL,created_ms INTEGER NOT NULL,updated_ms INTEGER NOT NULL);
		 CREATE UNIQUE INDEX IF NOT EXISTS video_asset_object ON video_assets(root_id,root_revision,identity,version);
		 CREATE INDEX IF NOT EXISTS video_asset_location ON video_assets(root_id,root_revision,parent_identity,name);
		 PRAGMA user_version=7; COMMIT;`)
		if err != nil {
			s.db.Exec("ROLLBACK")
			return err
		}
	}
	if schema < 8 {
		_, err = s.db.Exec(`BEGIN;
		 CREATE INDEX IF NOT EXISTS video_asset_read_object ON video_assets(root_id,read_revision,read_identity);
		 CREATE TABLE IF NOT EXISTS video_replacements(
		  sequence INTEGER PRIMARY KEY AUTOINCREMENT,id TEXT NOT NULL UNIQUE,video_id TEXT NOT NULL,
		  source_asset_id TEXT NOT NULL,published_asset_id TEXT NOT NULL,mapping_revision INTEGER NOT NULL,
		  root_id TEXT NOT NULL,root_revision TEXT NOT NULL,output_identity TEXT NOT NULL,output_version TEXT NOT NULL,
		  output_read_revision TEXT NOT NULL,output_read_identity TEXT NOT NULL,output_json TEXT NOT NULL,
		  state TEXT NOT NULL CHECK(state IN ('pending_media_check','kept_current')),
		  proposed_by TEXT NOT NULL,kept_by TEXT NOT NULL DEFAULT '',created_ms INTEGER NOT NULL,decided_ms INTEGER NOT NULL DEFAULT 0,
		  UNIQUE(video_id,root_revision,output_identity,output_version));
		 CREATE INDEX IF NOT EXISTS video_replacements_latest ON video_replacements(video_id,sequence DESC);
		 CREATE UNIQUE INDEX IF NOT EXISTS video_replacements_pending ON video_replacements(video_id) WHERE state='pending_media_check';
		 CREATE UNIQUE INDEX IF NOT EXISTS video_replacements_local_output ON video_replacements(root_id,root_revision,output_identity) WHERE state='pending_media_check';
		 CREATE UNIQUE INDEX IF NOT EXISTS video_replacements_read_output ON video_replacements(root_id,output_read_revision,output_read_identity) WHERE state='pending_media_check';
		 PRAGMA user_version=8; COMMIT;`)
		if err != nil {
			s.db.Exec("ROLLBACK")
			return err
		}
	}
	if schema < 9 {
		_, err = s.db.Exec(`BEGIN;
		 CREATE TABLE IF NOT EXISTS video_replacement_reopens(
		  kept_id TEXT PRIMARY KEY,reopened_id TEXT NOT NULL UNIQUE,record_json TEXT NOT NULL);
		 PRAGMA user_version=9; COMMIT;`)
		if err != nil {
			s.db.Exec("ROLLBACK")
			return err
		}
	}
	if schema < 11 {
		if err := s.migrateMediaChecks(); err != nil {
			return err
		}
	}
	if schema < 12 {
		if err := s.migrateMediaOutputs(); err != nil {
			return err
		}
	}
	if schema < 13 {
		if err := s.migrateVideoSharing(); err != nil {
			return err
		}
	}
	if schema < 14 {
		if err := s.migrateFolderShares(); err != nil {
			return err
		}
	}
	if schema < 15 {
		if err := s.migrateMediaAssessments(); err != nil {
			return err
		}
	}
	if schema < 16 {
		if err := s.migrateImageShares(); err != nil {
			return err
		}
	}
	if schema < 17 {
		if err := s.migrateShareLinks(); err != nil {
			return err
		}
	}
	if schema < 18 {
		if err := s.migrateGalleryCatalog(); err != nil {
			return err
		}
	}
	if schema < 19 {
		if err := s.migrateShareStatistics(); err != nil {
			return err
		}
	}
	if schema < 20 {
		if err := s.migrateGalleryDerivatives(); err != nil {
			return err
		}
	}
	if schema < 21 {
		if err := s.migrateMediaReviewMail(); err != nil {
			return err
		}
	}
	if schema < 22 {
		if err := s.migrateTaskNumbers(); err != nil {
			return err
		}
	}
	if schema < 23 {
		if err := s.migrateGalleryFreshness(); err != nil {
			return err
		}
	}
	if schema < 24 {
		if err := s.migrateOAHistory(); err != nil {
			return err
		}
	}
	if schema < 25 {
		if _, err := s.db.Exec(`BEGIN;
          CREATE TABLE IF NOT EXISTS oa_intake(upload_id TEXT PRIMARY KEY,owner TEXT NOT NULL,batch_id TEXT NOT NULL,item_id TEXT NOT NULL,policy TEXT NOT NULL,UNIQUE(owner,batch_id,item_id));
          PRAGMA user_version=25;COMMIT;`); err != nil {
			return err
		}
	}
	if schema < 26 {
		if _, err := s.db.Exec(oaReferenceSchema); err != nil {
			return err
		}
	}
	if schema < 27 {
		if _, err := s.db.Exec(oaAttachmentSchema); err != nil {
			return err
		}
	}
	if schema < 28 {
		if _, err := s.db.Exec(oaGrantSchema); err != nil {
			return err
		}
	}
	if _, err := s.db.Exec(`CREATE INDEX IF NOT EXISTS video_asset_path ON video_assets(root_id,root_revision,path);
	 CREATE INDEX IF NOT EXISTS video_asset_path_stem ON video_assets(root_id,root_revision,substr(path,1,length(path)-4))
	  WHERE lower(substr(path,-4)) IN ('.mov','.mp4');
	 CREATE INDEX IF NOT EXISTS monitor_recording_stems
	 ON monitor_candidates(root_id,revision,substr(path,1,length(path)-4))
	 WHERE lower(substr(path,-4)) IN ('.mov','.mp4');
	 CREATE TABLE IF NOT EXISTS watch_removals(
      root_id TEXT NOT NULL, event_id TEXT PRIMARY KEY, run_id TEXT NOT NULL, gap INTEGER NOT NULL,
      video_id TEXT NOT NULL, evidence TEXT NOT NULL, reason TEXT NOT NULL DEFAULT '',
      UNIQUE(root_id,video_id));
     CREATE INDEX IF NOT EXISTS watch_removals_run ON watch_removals(root_id,run_id,gap,event_id);
     CREATE INDEX IF NOT EXISTS monitor_recording_paths ON monitor_candidates(root_id,revision,path);
     CREATE TABLE IF NOT EXISTS video_automatic_removals (
	  video_id TEXT PRIMARY KEY, root_id TEXT NOT NULL, root_revision TEXT NOT NULL,
	  asset_id TEXT NOT NULL, publication_id TEXT NOT NULL, source_path TEXT NOT NULL,
	  event_id TEXT NOT NULL, observed_ms INTEGER NOT NULL
	 );
	 CREATE INDEX IF NOT EXISTS video_automatic_removals_root ON video_automatic_removals(root_id,root_revision,video_id)`); err != nil {
		return err
	}
	// Running writes need object verification after a process restart. Queued intents remain queued.
	_, err = s.db.Exec("UPDATE jobs SET state='needs_verification',error_code='process_interrupted',updated_ms=? WHERE state IN ('running','stopping')", time.Now().UnixMilli())
	return err
}

func (s *Store) Close() error {
	s.closeOnce.Do(func() { s.closeErr = s.db.Close(); s.lock.Close() })
	return s.closeErr
}

func (s *Store) Ping(ctx context.Context) error { return s.db.PingContext(ctx) }

const jobColumns = `id,owner,kind,state,request_json,root_revision,result_json,error_code,
created_ms,updated_ms,cancel_requested,confirmed_items,confirmed_bytes,task_number`

type scanner interface{ Scan(...any) error }

func scanJob(row scanner) (Job, error) {
	var j Job
	var request, result string
	err := row.Scan(&j.ID, &j.Owner, &j.Kind, &j.State, &request, &j.RootRevision, &result, &j.ErrorCode,
		&j.CreatedMS, &j.UpdatedMS, &j.CancelRequested, &j.ConfirmedItems, &j.ConfirmedBytes, &j.TaskNumber)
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
	job, created, err := submitJob(ctx, tx, j, key, fingerprint, limit)
	if err != nil || !created {
		return job, created, err
	}
	return job, true, tx.Commit()
}

func submitJob(ctx context.Context, tx *sql.Tx, j Job, key, fingerprint string, limit int) (Job, bool, error) {
	var previousID, previousFingerprint string
	err := tx.QueryRowContext(ctx, "SELECT id,fingerprint FROM jobs WHERE owner=? AND idempotency_key=?", j.Owner, key).Scan(&previousID, &previousFingerprint)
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
	if err = tx.QueryRowContext(ctx, "SELECT count(*) FROM jobs WHERE state IN ('queued','running','stopping') AND (kind='media_cleanup')=?", j.Kind == "media_cleanup").Scan(&queued); err != nil {
		return Job{}, false, err
	}
	if queued >= limit {
		return Job{}, false, ErrQueueFull
	}
	return insertJob(ctx, tx, j, key, fingerprint, "queued", "")
}

func insertJob(ctx context.Context, tx *sql.Tx, j Job, key, fingerprint, state, code string) (Job, bool, error) {
	j.ID, j.State, j.ErrorCode = ID(), state, code
	j.CreatedMS, j.UpdatedMS = time.Now().UnixMilli(), time.Now().UnixMilli()
	j.Result = json.RawMessage(`{}`)
	category := "F"
	if j.Kind == "media_place" || j.Kind == "media_cleanup" || j.Kind == HEIFExport {
		category = "M"
	}
	var err error
	if j.Kind == "media_place" && strings.HasPrefix(key, "media-place-retry-") {
		// SubmitMediaPlacement has checked the failed attempt and source binding.
		// Only the internal job ID changes on this explicit retry.
		err = tx.QueryRowContext(ctx, "SELECT task_number FROM jobs WHERE id=? AND kind='media_place'", strings.TrimPrefix(key, "media-place-retry-")).Scan(&j.TaskNumber)
	} else if j.Kind == HEIFExport {
		// The queued export and its write-back are two stages of one task.
		err = tx.QueryRowContext(ctx, "SELECT task_number FROM gallery_derivatives WHERE id=? AND variant=? AND owner=?", fingerprint, HEIFExport, j.Owner).Scan(&j.TaskNumber)
	} else {
		j.TaskNumber, err = nextTaskNumber(ctx, tx, category, j.CreatedMS)
	}
	if err != nil {
		return Job{}, false, err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO jobs(task_number,id,owner,idempotency_key,fingerprint,kind,state,request_json,root_revision,created_ms,updated_ms,error_code)
 VALUES(?,?,?,?,?,?,?,?,?,?,?,?)`, j.TaskNumber, j.ID, j.Owner, key, fingerprint, j.Kind, j.State, string(j.Request), j.RootRevision, j.CreatedMS, j.UpdatedMS, j.ErrorCode)
	if err != nil {
		return Job{}, false, err
	}
	return j, true, nil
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
	 SELECT id FROM jobs WHERE state='queued' AND cancel_requested=0 AND coalesce(json_extract(request_json,'$.not_before_ms'),0)<=? ORDER BY created_ms,id LIMIT 1)
	 RETURNING `+jobColumns, time.Now().UnixMilli(), time.Now().UnixMilli()))
}

// ClaimWithNASOwners leaves NAS intents queued until the user has authenticated
// again after restart. Credentials are deliberately absent from durable state.
func (s *Store) ClaimWithNASOwners(ctx context.Context, owners []string) (Job, error) {
	now := time.Now().UnixMilli()
	arguments := []any{now, now}
	for _, owner := range owners {
		arguments = append(arguments, owner)
	}
	placeholders := strings.TrimSuffix(strings.Repeat("?,", len(owners)), ",")
	if placeholders == "" {
		placeholders = "NULL"
	}
	return scanJob(s.db.QueryRowContext(ctx, `UPDATE jobs SET state='running',updated_ms=? WHERE id=(
	 SELECT id FROM jobs WHERE state='queued' AND cancel_requested=0 AND coalesce(json_extract(request_json,'$.not_before_ms'),0)<=? AND (owner NOT LIKE 'nas-%' OR owner IN (`+placeholders+`)) ORDER BY created_ms,id LIMIT 1)
	 RETURNING `+jobColumns, arguments...))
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
