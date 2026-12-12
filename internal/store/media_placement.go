package store

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
)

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
	switch {
	case errors.Is(err, ErrNotFound):
		if retryOf != "" {
			return Job{}, false, ErrConflict
		}
	case err != nil:
		return Job{}, false, err
	case prior.RootRevision != j.RootRevision:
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
	}
	var a, b binding
	return json.Unmarshal(prior.Request, &a) == nil && json.Unmarshal(next.Request, &b) == nil &&
		a.Source != "" && a.Output != "" && a == b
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
