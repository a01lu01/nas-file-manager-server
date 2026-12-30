package store

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"

	"github.com/a01lu01/nas-file-manager-server/internal/config"
)

const AutomaticPlacementOwner = assessmentOwner

func saveAutomaticPlacement(ctx context.Context, tx *sql.Tx, check MediaCheck, job Job, limit int) error {
	job.Owner, job.Kind = check.Owner, "media_place"
	key := "media-auto-save-" + check.ID
	fingerprint := config.KeyHash(job.RootRevision + string(job.Request))
	_, _, err := submitJob(ctx, tx, job, key, fingerprint, limit)
	if errors.Is(err, ErrQueueFull) {
		// Keep the verified report and record a failed save the owner can retry.
		_, _, err = insertJob(ctx, tx, job, key, fingerprint, "failed", "queue_full")
	}
	return err
}

func (s *Store) PublishMediaPlacement(ctx context.Context, actor string, selected VideoShareSelection, now int64) (Video, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Video{}, err
	}
	defer tx.Rollback()
	video, _, err := publishShareSelection(ctx, tx, actor, selected, now)
	if err != nil {
		return Video{}, err
	}
	return video, tx.Commit()
}

func (s *Store) LatestMediaPlacement(ctx context.Context, owner, root, task string) (Job, error) {
	return latestMediaPlacement(ctx, s.db, owner, root, task)
}

func latestMediaPlacement(ctx context.Context, db publicationQuery, owner, root, task string) (Job, error) {
	return scanJob(db.QueryRowContext(ctx, "SELECT "+jobColumns+` FROM jobs WHERE owner=? AND kind='media_place'
	 AND json_extract(request_json,'$.root_id')=? AND json_extract(request_json,'$.media_id')=?
	 ORDER BY created_ms DESC,rowid DESC LIMIT 1`, owner, root, task))
}

// A retry is an explicit transition from a known, uncommitted attempt.
// A delayed POST or two clicks on the same attempt must not create two files.
func (s *Store) SubmitMediaPlacement(ctx context.Context, j Job, root, task, retryOf, fingerprint string, limit int) (Job, bool, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Job{}, false, err
	}
	defer tx.Rollback()
	key := "media-place-" + fingerprint
	if retryOf != "" {
		key = "media-place-retry-" + retryOf
	}
	prior, err := latestMediaPlacement(ctx, tx, j.Owner, root, task)
	if errors.Is(err, ErrNotFound) && j.Owner != AutomaticPlacementOwner {
		prior, err = latestMediaPlacement(ctx, tx, AutomaticPlacementOwner, root, task)
		if err == nil {
			if retryOf == "" || retryOf != prior.ID || !retryablePlacement(prior, j) {
				return Job{}, false, ErrConflict
			}
			var reserved bool
			if err := tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM jobs WHERE idempotency_key=? AND owner<>?)", key, j.Owner).Scan(&reserved); err != nil {
				return Job{}, false, err
			}
			if reserved {
				return Job{}, false, ErrConflict
			}
		}
	}
	switch {
	case errors.Is(err, ErrNotFound):
		if retryOf != "" {
			return Job{}, false, ErrConflict
		}
	case err != nil:
		return Job{}, false, err
	case prior.Owner == j.Owner && prior.RootRevision != j.RootRevision:
		return Job{}, false, ErrConflict
	case retryOf == "" || retryOf != prior.ID:
		if retryOf != "" {
			var previousKey string
			if err := tx.QueryRowContext(ctx, "SELECT idempotency_key FROM jobs WHERE id=?", prior.ID).Scan(&previousKey); err != nil {
				return Job{}, false, err
			}
			if previousKey != key {
				return Job{}, false, ErrConflict
			}
		}
		if !bytes.Equal(prior.Request, j.Request) {
			return Job{}, false, ErrConflict
		}
		return prior, false, nil
	case !retryablePlacement(prior, j):
		return Job{}, false, ErrConflict
	}
	// Discard/reclaim may have won the race after the handler inspected the
	// output. A new placement must still have a verified private source.
	var released bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM media_checks m
 JOIN metadata r ON r.key='media_release/'||m.id||'/'||m.attempt_id
 WHERE m.id=? AND m.root_id=?)`, task, root).Scan(&released); err != nil {
		return Job{}, false, err
	}
	if released {
		return Job{}, false, ErrConflict
	}
	j.Kind = "media_place"
	job, created, err := submitJob(ctx, tx, j, key, fingerprint, limit)
	if err != nil || !created {
		return job, created, err
	}
	return job, true, tx.Commit()
}

func retryablePlacement(prior, next Job) bool {
	if (prior.State != "failed" && prior.State != "stopped") || prior.ConfirmedItems != 0 || prior.ConfirmedBytes != 0 {
		return false
	}
	var result struct {
		Phase    string `json:"phase"`
		Path     string `json:"target_path"`
		Identity string `json:"target_identity"`
		Version  string `json:"target_version"`
	}
	if json.Unmarshal(prior.Result, &result) != nil || (result.Phase != "" && result.Phase != "copying") ||
		result.Path != "" || result.Identity != "" || result.Version != "" {
		return false
	}
	// A user may change the destination or retention, never the input or output version.
	type binding struct {
		Root   string `json:"root_id"`
		Task   string `json:"media_id"`
		Source string `json:"source_version"`
		Output string `json:"media_version"`
		Path   string `json:"source_path"`
	}
	var a, b binding
	if json.Unmarshal(prior.Request, &a) != nil || json.Unmarshal(next.Request, &b) != nil ||
		a.Source == "" || b.Source == "" || a.Output == "" {
		return false
	}
	if prior.Owner == AutomaticPlacementOwner && next.Owner != prior.Owner {
		// The manual retry has independently checked the source through SMB.
		// Its read version is in a different namespace from the local save.
		if a.Path != b.Path {
			return false
		}
		a.Source = b.Source
	}
	a.Path = b.Path
	return a == b
}

func (s *Store) PostponeMediaCleanup(ctx context.Context, id string, notBefore int64) error {
	_, err := s.db.ExecContext(ctx, `UPDATE jobs SET state=CASE WHEN cancel_requested=0 THEN 'queued' ELSE 'stopped' END,
	 request_json=json_set(request_json,'$.not_before_ms',?) WHERE id=? AND kind='media_cleanup' AND state IN ('running','stopping')`, notBefore, id)
	return err
}

// A verification checks two independent inputs. Protect either one, even
// after a rename, when the stored read version still identifies the object.
func (s *Store) HasMediaSourceReferences(ctx context.Context, root, name, job string) (bool, error) {
	var active bool
	err := s.db.QueryRowContext(ctx, `WITH cleanup AS (
	 SELECT root_revision, json_extract(request_json,'$.source_version') AS version
	 FROM jobs WHERE id=?3 AND kind='media_cleanup' AND json_extract(request_json,'$.root_id')=?1
	)
	SELECT EXISTS(SELECT 1 FROM media_checks m WHERE m.root_id=?1 AND m.state IN ('queued','leased')
	 AND (json_extract(m.inputs_json,'$.Source.Path')=?2 OR json_extract(m.inputs_json,'$.Candidate.Path')=?2
	 OR EXISTS(SELECT 1 FROM cleanup WHERE version<>'' AND
	   ((json_extract(m.inputs_json,'$.Source.ReadRevision')=root_revision AND json_extract(m.inputs_json,'$.Source.ReadVersion')=version)
	   OR (json_extract(m.inputs_json,'$.Candidate.ReadRevision')=root_revision AND json_extract(m.inputs_json,'$.Candidate.ReadVersion')=version)))
	 OR EXISTS(SELECT 1 FROM monitor_candidates c
	 WHERE c.id=json_extract(m.inputs_json,'$.assessment.candidate_id') AND c.root_id=m.root_id AND c.path=?2)))
	 OR EXISTS(SELECT 1 FROM jobs WHERE kind<>'media_cleanup' AND id<>?3 AND state IN ('queued','running','stopping')
	 AND json_extract(request_json,'$.root_id')=?1 AND (json_extract(request_json,'$.source_path')=?2
	 OR instr(?2,json_extract(request_json,'$.source_path')||'/')=1))`, root, name, job).Scan(&active)
	return active, err
}

// Read the committed receipt, never the current naming rule. More than one
// successful placement requires operator reconciliation.
func (s *Store) SavedMediaJob(ctx context.Context, root, task string) (Job, error) {
	return scanJob(s.db.QueryRowContext(ctx, "SELECT "+jobColumns+` FROM jobs WHERE kind='media_place' AND state='succeeded'
    AND json_extract(request_json,'$.root_id')=? AND json_extract(request_json,'$.media_id')=?
    AND (SELECT count(*) FROM jobs WHERE kind='media_place' AND state='succeeded' AND json_extract(request_json,'$.media_id')=?)=1`, root, task, task))
}
func (s *Store) SavedMediaBusy(ctx context.Context, root, task, source, name, identity string, now int64) (bool, error) {
	if busy, err := s.HasMediaSourceReferences(ctx, root, name, ""); err != nil || busy {
		return busy, err
	}
	var busy bool
	err := s.db.QueryRowContext(ctx, `SELECT
    EXISTS(SELECT 1 FROM jobs WHERE kind IN ('media_cleanup','media_place') AND state IN ('queued','running','stopping','needs_verification') AND json_extract(request_json,'$.root_id')=?1 AND (json_extract(request_json,'$.media_id')=?2 OR json_extract(request_json,'$.source_path') IN (?3,?4))) OR
    EXISTS(SELECT 1 FROM folder_shares WHERE root_id=?1 AND revoked_ms=0 AND expires_ms>?6 AND (path IN ('','.') OR instr(?4,path||'/')=1)) OR
    EXISTS(SELECT 1 FROM image_shares WHERE root_id=?1 AND revoked_ms=0 AND expires_ms>?6 AND (path=?4 OR read_identity=?5)) OR
    EXISTS(SELECT 1 FROM videos v JOIN video_assets a ON a.id=v.current_asset_id WHERE a.root_id=?1 AND (a.path=?4 OR a.read_identity=?5 OR a.identity=?5)
      AND (v.published_asset_id<>'' OR EXISTS(SELECT 1 FROM video_shares vs WHERE vs.video_id=v.id AND vs.revoked_ms=0 AND vs.expires_ms>?6))) OR
    EXISTS(SELECT 1 FROM video_publications p JOIN videos v ON v.published_asset_id=p.id WHERE p.check_id=?2)`, root, task, source, name, identity, now).Scan(&busy)
	return busy, err
}
