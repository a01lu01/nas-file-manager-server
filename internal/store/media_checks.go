package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
)

const (
	MaxOpenMediaChecks = 64
	MaxMediaAttempts   = 3
	MediaKindVerify    = "verification"
	MediaKindEncode    = "encoding"
	MediaKindAssess    = "assessment"
)

var (
	ErrMediaCheckActive = errors.New("media_check_active")
	ErrMediaLeaseLost   = errors.New("media_check_lease_lost")
)

type MediaCheckInputs struct {
	TargetBindings string `json:"target_bindings,omitempty"`
	Source         VideoAsset
	Candidate      VideoAsset
	Profile        MediaEncodingProfile  `json:"profile,omitzero"`
	Assessment     *MediaAssessmentInput `json:"assessment,omitempty"`
}

type MediaCheck struct {
	TaskNumber                                string
	ID, Owner, RootID, VideoID, ReplacementID string
	SourceAssetID, PublishedAssetID           string
	MappingRevision                           int64
	Inputs                                    MediaCheckInputs
	Report                                    *MediaReportRecord
	State, WorkerID, AttemptID, Kind          string
	LeaseExpiresMS, CreatedMS, UpdatedMS      int64
	Attempts                                  int
}

const mediaCheckColumnsV10 = `id,owner,root_id,video_id,replacement_id,source_asset_id,published_asset_id,mapping_revision,
 inputs_json,state,worker_id,attempt_id,lease_expires_ms,attempts,created_ms,updated_ms`

const mediaCheckColumnsV14 = mediaCheckColumnsV10 + ",report_json,kind"
const mediaCheckColumns = mediaCheckColumnsV14 + ",task_number"

func (s *Store) migrateMediaChecks() error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var columns, reportColumn int
	if err := tx.QueryRow("SELECT count(*),coalesce(sum(name='report_json'),0) FROM pragma_table_info('media_checks')").Scan(&columns, &reportColumn); err != nil {
		return err
	}
	replace := columns > 0 && reportColumn == 0
	if replace {
		if _, err := tx.Exec("ALTER TABLE media_checks RENAME TO media_checks_v10"); err != nil {
			return err
		}
	}
	if _, err := tx.Exec(`CREATE TABLE IF NOT EXISTS media_checks(
	 sequence INTEGER PRIMARY KEY AUTOINCREMENT,id TEXT NOT NULL UNIQUE,owner TEXT NOT NULL,intent_key TEXT NOT NULL,root_id TEXT NOT NULL,
	 video_id TEXT NOT NULL,replacement_id TEXT NOT NULL,source_asset_id TEXT NOT NULL,published_asset_id TEXT NOT NULL,
	 mapping_revision INTEGER NOT NULL,inputs_json TEXT NOT NULL,
	 state TEXT NOT NULL CHECK(state IN ('queued','leased','cancelled','invalidated','attempts_exhausted','reported')),
	 worker_id TEXT NOT NULL DEFAULT '',attempt_id TEXT NOT NULL DEFAULT '',lease_expires_ms INTEGER NOT NULL DEFAULT 0,
	 attempts INTEGER NOT NULL DEFAULT 0,created_ms INTEGER NOT NULL,updated_ms INTEGER NOT NULL,
	 report_json TEXT NOT NULL DEFAULT '',UNIQUE(owner,intent_key));`); err != nil {
		return err
	}
	if replace {
		cols := "sequence,intent_key," + mediaCheckColumnsV10
		if _, err := tx.Exec("INSERT INTO media_checks(" + cols + ") SELECT " + cols + " FROM media_checks_v10; DROP TABLE media_checks_v10"); err != nil {
			return err
		}
	}
	if _, err := tx.Exec(`CREATE UNIQUE INDEX IF NOT EXISTS media_checks_active ON media_checks(video_id,replacement_id,mapping_revision) WHERE state IN ('queued','leased');
	 CREATE INDEX IF NOT EXISTS media_checks_dispatch ON media_checks(state,sequence);
	 CREATE INDEX IF NOT EXISTS media_checks_owner ON media_checks(owner,root_id,video_id,sequence DESC);
	 CREATE INDEX IF NOT EXISTS media_checks_worker ON media_checks(worker_id,lease_expires_ms) WHERE state='leased';
	 PRAGMA user_version=11;`); err != nil {
		return err
	}
	return tx.Commit()
}

const manualMediaCheckCurrent = `EXISTS(SELECT 1 FROM videos v
 WHERE v.id=media_checks.video_id AND v.mapping_revision=media_checks.mapping_revision AND v.current_asset_id=media_checks.source_asset_id
 AND v.published_asset_id=media_checks.published_asset_id
 AND ((media_checks.kind='verification' AND EXISTS(SELECT 1 FROM video_replacements r
   WHERE r.id=media_checks.replacement_id AND r.video_id=v.id AND r.root_id=media_checks.root_id AND r.state='pending_media_check'))
 OR (media_checks.kind='encoding' AND media_checks.replacement_id=COALESCE(
   (SELECT r.id FROM video_replacements r WHERE r.video_id=v.id AND r.root_id=media_checks.root_id ORDER BY r.sequence DESC LIMIT 1),'')
   AND NOT EXISTS(SELECT 1 FROM video_replacements r
     WHERE r.video_id=v.id AND r.root_id=media_checks.root_id AND r.state='pending_media_check'))))`

const mediaCheckCurrent = "(" + manualMediaCheckCurrent + " OR " + mediaAssessmentCurrent + ")"

func scanMediaCheck(row scanner) (MediaCheck, error) {
	var check MediaCheck
	var inputs, report []byte
	err := row.Scan(&check.ID, &check.Owner, &check.RootID, &check.VideoID, &check.ReplacementID, &check.SourceAssetID, &check.PublishedAssetID, &check.MappingRevision,
		&inputs, &check.State, &check.WorkerID, &check.AttemptID, &check.LeaseExpiresMS, &check.Attempts, &check.CreatedMS, &check.UpdatedMS, &report, &check.Kind, &check.TaskNumber)
	if errors.Is(err, sql.ErrNoRows) {
		return MediaCheck{}, ErrNotFound
	}
	if err != nil {
		return MediaCheck{}, err
	}
	if err := json.Unmarshal(inputs, &check.Inputs); err != nil {
		return MediaCheck{}, err
	}
	if len(report) != 0 {
		if err := json.Unmarshal(report, &check.Report); err != nil {
			return MediaCheck{}, err
		}
	}
	return check, nil
}

func settleMediaChecks(ctx context.Context, tx *sql.Tx, now int64) error {
	if _, err := tx.ExecContext(ctx, `UPDATE media_checks SET state='invalidated',lease_expires_ms=0,updated_ms=?
	 WHERE state IN ('queued','leased') AND NOT `+mediaCheckCurrent, now); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, `UPDATE media_checks SET state='attempts_exhausted',lease_expires_ms=0,updated_ms=?
	 WHERE state='leased' AND lease_expires_ms<=? AND attempts>=?`, now, now, MaxMediaAttempts)
	return err
}

func (s *Store) QueueMediaCheck(ctx context.Context, owner, key string, expected Video, replacement VideoReplacement, inputs MediaCheckInputs, now int64) (MediaCheck, bool, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return MediaCheck{}, false, err
	}
	defer tx.Rollback()
	if err := settleMediaChecks(ctx, tx, now); err != nil {
		return MediaCheck{}, false, err
	}
	previous, err := scanMediaCheck(tx.QueryRowContext(ctx, "SELECT "+mediaCheckColumns+" FROM media_checks WHERE owner=? AND intent_key=?", owner, key))
	if err == nil {
		if previous.Kind != MediaKindVerify || previous.VideoID != expected.ID || previous.ReplacementID != replacement.ID || previous.MappingRevision != expected.MappingRevision {
			return MediaCheck{}, false, ErrConflict
		}
		return previous, false, tx.Commit()
	}
	if !errors.Is(err, ErrNotFound) {
		return MediaCheck{}, false, err
	}
	video, err := checkReplacementVideo(ctx, tx, expected)
	if err != nil {
		return MediaCheck{}, false, err
	}
	current, err := scanVideoReplacement(tx.QueryRowContext(ctx, latestReplacementSQL, video.ID, video.Asset.RootID))
	if err != nil {
		return MediaCheck{}, false, err
	}
	source, target := video.Asset, current.Output
	source.Path, source.ReadParentIdentity = inputs.Source.Path, inputs.Source.ReadParentIdentity
	target.Path = inputs.Candidate.Path
	if current.ID != replacement.ID || current.State != VideoReplacementPending || current.SourceAssetID != video.CurrentAssetID ||
		current.PublishedAssetID != video.PublishedAssetID || source != inputs.Source || target != inputs.Candidate ||
		source.SizeBytes < 1 || target.SizeBytes < 1 {
		return MediaCheck{}, false, ErrConflict
	}
	return insertMediaCheck(ctx, tx, owner, key, MediaKindVerify, video, current.ID, inputs, now)
}

func insertMediaCheck(ctx context.Context, tx *sql.Tx, owner, key, kind string, video Video, replacementID string, inputs MediaCheckInputs, now int64) (MediaCheck, bool, error) {
	var existing bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM media_checks WHERE video_id=? AND replacement_id=? AND mapping_revision=? AND state IN ('queued','leased'))`,
		video.ID, replacementID, video.MappingRevision).Scan(&existing); err != nil {
		return MediaCheck{}, false, err
	}
	if existing {
		return MediaCheck{}, false, ErrMediaCheckActive
	}
	var count int
	if err := tx.QueryRowContext(ctx, "SELECT count(*) FROM media_checks WHERE state IN ('queued','leased')").Scan(&count); err != nil {
		return MediaCheck{}, false, err
	}
	if count >= MaxOpenMediaChecks {
		return MediaCheck{}, false, ErrQueueFull
	}
	snapshot, err := json.Marshal(inputs)
	if err != nil {
		return MediaCheck{}, false, err
	}
	check := MediaCheck{ID: ID(), Owner: owner, RootID: video.Asset.RootID, VideoID: video.ID, ReplacementID: replacementID, SourceAssetID: video.CurrentAssetID,
		PublishedAssetID: video.PublishedAssetID, MappingRevision: video.MappingRevision, Inputs: inputs, Kind: kind, State: "queued", CreatedMS: now, UpdatedMS: now}
	check.TaskNumber, err = nextTaskNumber(ctx, tx, "M", now)
	if err != nil {
		return MediaCheck{}, false, err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO media_checks(task_number,id,owner,intent_key,root_id,video_id,replacement_id,source_asset_id,
	 published_asset_id,mapping_revision,inputs_json,state,created_ms,updated_ms,kind) VALUES(?,?,?,?,?,?,?,?,?,?,?,'queued',?,?,?)`,
		check.TaskNumber, check.ID, owner, key, check.RootID, video.ID, replacementID, video.CurrentAssetID,
		video.PublishedAssetID, video.MappingRevision, snapshot, now, now, kind)
	if err != nil {
		return MediaCheck{}, false, err
	}
	return check, true, tx.Commit()
}

func (s *Store) LatestMediaCheck(ctx context.Context, owner, root, videoID string, now int64) (MediaCheck, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return MediaCheck{}, err
	}
	defer tx.Rollback()
	if err = settleMediaChecks(ctx, tx, now); err != nil {
		return MediaCheck{}, err
	}
	check, err := scanMediaCheck(tx.QueryRowContext(ctx, "SELECT "+mediaCheckColumns+
		" FROM media_checks WHERE owner=? AND root_id=? AND video_id=? ORDER BY sequence DESC LIMIT 1", owner, root, videoID))
	if err != nil {
		return MediaCheck{}, err
	}
	return check, tx.Commit()
}

func (s *Store) CancelMediaCheck(ctx context.Context, owner, root, videoID, id string, now int64) (MediaCheck, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return MediaCheck{}, err
	}
	defer tx.Rollback()
	check, err := scanMediaCheck(tx.QueryRowContext(ctx, "SELECT "+mediaCheckColumns+
		" FROM media_checks WHERE id=? AND owner=? AND root_id=? AND video_id=?", id, owner, root, videoID))
	if err != nil {
		return MediaCheck{}, err
	}
	if check.State != "queued" && check.State != "leased" {
		return check, nil
	}
	check.State, check.LeaseExpiresMS, check.UpdatedMS = "cancelled", 0, now
	if _, err := tx.ExecContext(ctx, "UPDATE media_checks SET state='cancelled',lease_expires_ms=0,updated_ms=? WHERE id=?", now, id); err != nil {
		return MediaCheck{}, err
	}
	return check, tx.Commit()
}

func (s *Store) ClaimMediaCheck(ctx context.Context, worker string, maxLeases int, now, until int64, eligible func(MediaCheck) bool) (MediaCheck, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return MediaCheck{}, err
	}
	defer tx.Rollback()
	if err = settleMediaChecks(ctx, tx, now); err != nil {
		return MediaCheck{}, err
	}
	var count int
	if err := tx.QueryRowContext(ctx, "SELECT count(*) FROM media_checks WHERE state='leased' AND worker_id=? AND lease_expires_ms>?", worker, now).Scan(&count); err != nil {
		return MediaCheck{}, err
	}
	if count >= maxLeases {
		return MediaCheck{}, tx.Commit()
	}
	rows, err := tx.QueryContext(ctx, "SELECT "+mediaCheckColumns+
		" FROM media_checks WHERE state='queued' OR (state='leased' AND lease_expires_ms<=?) ORDER BY COALESCE((SELECT priority FROM media_priorities WHERE task_id=media_checks.id),0) DESC,kind='assessment',sequence", now)
	if err != nil {
		return MediaCheck{}, err
	}
	defer rows.Close()
	var check MediaCheck
	for rows.Next() {
		row, err := scanMediaCheck(rows)
		if err != nil {
			return MediaCheck{}, err
		}
		if eligible(row) {
			check = row
			break
		}
	}
	if err := rows.Err(); err != nil {
		return MediaCheck{}, err
	}
	if err := rows.Close(); err != nil {
		return MediaCheck{}, err
	}
	if check.ID == "" {
		return check, tx.Commit()
	}
	check.State, check.WorkerID, check.AttemptID = "leased", worker, ID()
	check.Attempts++
	check.LeaseExpiresMS, check.UpdatedMS = until, now
	_, err = tx.ExecContext(ctx, `UPDATE media_checks SET state='leased',worker_id=?,attempt_id=?,lease_expires_ms=?,attempts=?,updated_ms=? WHERE id=?`,
		worker, check.AttemptID, until, check.Attempts, now, check.ID)
	if err != nil {
		return MediaCheck{}, err
	}
	return check, tx.Commit()
}

const activeMediaLease = `id=? AND worker_id=? AND attempt_id=? AND state='leased' AND lease_expires_ms>? AND ` + mediaCheckCurrent

func (s *Store) MediaCheckLease(ctx context.Context, id, worker, attempt string, now int64) (MediaCheck, error) {
	check, err := scanMediaCheck(s.db.QueryRowContext(ctx, "SELECT "+mediaCheckColumns+" FROM media_checks WHERE "+activeMediaLease, id, worker, attempt, now))
	if errors.Is(err, ErrNotFound) {
		return MediaCheck{}, ErrMediaLeaseLost
	}
	return check, err
}

func (s *Store) RenewMediaCheck(ctx context.Context, id, worker, attempt string, now, until int64) (int64, error) {
	var expiry int64
	err := s.db.QueryRowContext(ctx, "UPDATE media_checks SET lease_expires_ms=max(lease_expires_ms,?),updated_ms=? WHERE "+activeMediaLease+
		" RETURNING lease_expires_ms", until, now, id, worker, attempt, now).Scan(&expiry)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, ErrMediaLeaseLost
	}
	return expiry, err
}
