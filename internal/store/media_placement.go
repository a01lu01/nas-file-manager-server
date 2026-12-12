package store

import (
	"context"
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
	return scanJob(s.db.QueryRowContext(ctx, "SELECT "+jobColumns+` FROM jobs WHERE owner=? AND kind='media_place'
	 AND json_extract(request_json,'$.root_id')=? AND json_extract(request_json,'$.media_id')=?
	 ORDER BY created_ms DESC,id DESC LIMIT 1`, owner, root, task))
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
