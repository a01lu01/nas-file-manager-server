package store

import (
	"context"
	"database/sql"
	"errors"
	"slices"
)

// Keep attempts across renewals and restarts. Do not duplicate progress ticks,
// file paths, heartbeat samples, payloads or media digests in the history.
func (s *Store) ensureMediaSchedule() error {
	_, err := s.db.Exec(`CREATE TABLE IF NOT EXISTS media_priorities(task_id TEXT PRIMARY KEY,priority INTEGER NOT NULL);
 CREATE TABLE IF NOT EXISTS media_attempts(
 task_id TEXT NOT NULL,attempt TEXT PRIMARY KEY,worker TEXT NOT NULL,started INTEGER NOT NULL,ended INTEGER NOT NULL DEFAULT 0,reading INTEGER NOT NULL DEFAULT 0,result TEXT NOT NULL DEFAULT 'leased');
 CREATE INDEX IF NOT EXISTS media_attempts_task ON media_attempts(task_id,started);
 CREATE TRIGGER IF NOT EXISTS media_attempt_first AFTER INSERT ON media_checks WHEN new.state='leased'
 BEGIN INSERT INTO media_attempts(task_id,attempt,worker,started) VALUES(new.id,new.attempt_id,new.worker_id,new.updated_ms); END;
 CREATE TRIGGER IF NOT EXISTS media_attempt_update AFTER UPDATE OF state,attempt_id ON media_checks
 BEGIN
 UPDATE media_attempts SET ended=new.updated_ms,result=CASE WHEN new.state='leased' THEN 'expired' WHEN new.state='queued' THEN 'yielded' ELSE new.state END
 WHERE attempt=old.attempt_id AND ended=0 AND (new.state!='leased' OR new.attempt_id!=old.attempt_id);
 INSERT INTO media_attempts(task_id,attempt,worker,started) SELECT new.id,new.attempt_id,new.worker_id,new.updated_ms WHERE new.state='leased' AND new.attempt_id!=old.attempt_id;
 END;`)
	return err
}

func (s *Store) YieldMediaCheck(ctx context.Context, id, worker, attempt string, now int64) error {
	// A released lease consumes one bounded attempt. Once output reservation
	// begins it is no longer safe to abandon this attempt via preflight yield.
	result, err := s.db.ExecContext(ctx, `UPDATE media_checks SET state=CASE WHEN attempts>=? THEN 'attempts_exhausted' ELSE 'queued' END,
 worker_id='',attempt_id='',lease_expires_ms=0,updated_ms=? WHERE `+activeMediaLease+`
 AND EXISTS(SELECT 1 FROM media_attempts a WHERE a.attempt=media_checks.attempt_id AND a.reading=0)
 AND NOT EXISTS(SELECT 1 FROM media_outputs o WHERE o.task_id=media_checks.id AND o.attempt_id=media_checks.attempt_id)`, MaxMediaAttempts, now, id, worker, attempt, now)
	if err != nil {
		return err
	}
	if n, _ := result.RowsAffected(); n != 1 {
		return ErrMediaLeaseLost
	}
	return nil
}

func (s *Store) MediaReuse(ctx context.Context, current MediaCheck) map[string]string {
	a := current.Inputs.Source
	if a.ReadVersion == "" || a.ReadIdentity == "" && a.Identity == "" || current.WorkerID == "" || current.Kind != MediaKindEncode {
		return nil
	}
	rows, err := s.db.QueryContext(ctx, "SELECT "+mediaCheckColumns+` FROM media_checks
 WHERE worker_id=? AND root_id=? AND state='reported' AND id<>? AND owner=? ORDER BY sequence DESC LIMIT 64`, current.WorkerID, current.RootID, current.ID, current.Owner)
	if err != nil {
		return nil
	}
	defer rows.Close()
	for rows.Next() {
		prev, err := scanMediaCheck(rows)
		if err != nil {
			return nil
		}
		b := prev.Inputs.Source
		if prev.Report == nil || (prev.Report.Outcome != "decoded" && prev.Report.Outcome != "encode_recommended") || prev.AttemptID == "" || b.RootRevision != a.RootRevision || b.ReadIdentity != a.ReadIdentity || b.Identity != a.Identity || b.ReadRevision != a.ReadRevision || b.ReadVersion != a.ReadVersion || b.SizeBytes != a.SizeBytes {
			continue
		}
		e := prev.Report.Evidence.Source
		if prev.Report.Assessment != nil {
			e = prev.Report.Assessment.Source
		}
		if e.valid(a) && (e.decoded() || prev.Report.Assessment != nil) {
			return map[string]string{"check_id": prev.ID, "attempt_id": prev.AttemptID, "sha256": e.DiskSHA}
		}
	}
	return nil
}

type MediaAttempt struct {
	ID      string `json:"id"`
	Worker  string `json:"worker"`
	Started int64  `json:"started_ms"`
	Ended   int64  `json:"ended_ms"`
	State   string `json:"state"`
}
type MediaSummary struct {
	Backend  string               `json:"execution_backend,omitempty"`
	ID       string               `json:"id"`
	Root     string               `json:"root"`
	Video    string               `json:"video_id"`
	Worker   string               `json:"worker"`
	State    string               `json:"state"`
	Kind     string               `json:"kind"`
	Profile  MediaEncodingProfile `json:"profile,omitzero"`
	Priority int                  `json:"priority"`
	Created  int64                `json:"created_ms"`
	Updated  int64                `json:"updated_ms"`
	Output   string               `json:"output"`
	Result   string               `json:"outcome"`
	Attempts []MediaAttempt       `json:"attempts"`
}

func (s *Store) MediaQueue(ctx context.Context, filter string) ([]MediaSummary, error) {
	var params []any
	where := ""
	if filter != "" {
		where = " WHERE id=?"
		params = append(params, filter)
	}
	rows, err := s.db.QueryContext(ctx, `SELECT id,root_id,video_id,worker_id,state,
 CASE WHEN kind='encoding' AND json_type(inputs_json,'$.assessment')='object' THEN 'automatic_encoding' ELSE kind END,created_ms,updated_ms,
 coalesce((SELECT priority FROM media_priorities WHERE task_id=m.id),0),
 coalesce((SELECT state FROM media_outputs WHERE task_id=m.id AND attempt_id=m.attempt_id),''),
 coalesce(json_extract(inputs_json,'$.profile.name'),''),coalesce(json_extract(inputs_json,'$.profile.revision'),''),
 coalesce(json_extract(nullif(report_json,''),'$.outcome'),''),
 coalesce(json_extract(nullif(report_json,''),'$.evidence.execution_backend'),'')
 FROM media_checks m`+where+` ORDER BY state IN ('leased','queued') DESC,sequence DESC LIMIT 250`, params...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []MediaSummary{}
	for rows.Next() {
		var q MediaSummary
		if err := rows.Scan(&q.ID, &q.Root, &q.Video, &q.Worker, &q.State, &q.Kind, &q.Created, &q.Updated, &q.Priority, &q.Output, &q.Profile.Name, &q.Profile.Revision, &q.Result, &q.Backend); err != nil {
			return nil, err
		}
		out = append(out, q)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	rows.Close()
	if filter != "" && len(out) > 0 {
		hist, err := s.db.QueryContext(ctx, `SELECT attempt,worker,started,ended,result FROM media_attempts WHERE task_id=? ORDER BY started DESC LIMIT 100`, filter)
		if err != nil {
			return nil, err
		}
		defer hist.Close()
		for hist.Next() {
			var h MediaAttempt
			if err := hist.Scan(&h.ID, &h.Worker, &h.Started, &h.Ended, &h.State); err != nil {
				return nil, err
			}
			out[0].Attempts = append(out[0].Attempts, h)
		}
		if err := hist.Err(); err != nil {
			return nil, err
		}
	}
	return out, nil
}
func (s *Store) PrioritizeMedia(ctx context.Context, id, op string, priority int, now int64) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = settleMediaChecks(ctx, tx, now); err != nil {
		return err
	}
	var state string
	err = tx.QueryRowContext(ctx, "SELECT state FROM media_checks WHERE id=? AND "+mediaCheckCurrent, id).Scan(&state)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	switch {
	case op == "priority" && state == "queued" && priority >= -1 && priority <= 1:
		_, err = tx.ExecContext(ctx, "INSERT INTO media_priorities(task_id,priority) VALUES(?,?) ON CONFLICT(task_id) DO UPDATE SET priority=excluded.priority", id, priority)
	case op == "cancel" && slices.Contains([]string{"queued", "leased"}, state):
		_, err = tx.ExecContext(ctx, "UPDATE media_checks SET state='cancelled',lease_expires_ms=0,updated_ms=? WHERE id=?", now, id)
	case op == "retry" && slices.Contains([]string{"cancelled", "attempts_exhausted"}, state):
		res, e := tx.ExecContext(ctx, `UPDATE OR IGNORE media_checks SET state='queued',attempts=0,attempt_id='',worker_id='',lease_expires_ms=0,updated_ms=? WHERE id=?
 AND NOT EXISTS (SELECT 1 FROM media_outputs WHERE task_id=? AND state='verified')`, now, id, id)
		if e != nil {
			return e
		}
		if n, _ := res.RowsAffected(); n != 1 {
			return ErrConflict
		}
	default:
		return ErrConflict
	}
	if err != nil {
		return err
	}
	return tx.Commit()
}

// Source reads and preflight release are mutually exclusive. Only the first
// range of an attempt changes data, even with concurrent range requests.
func (s *Store) BeginMediaRead(ctx context.Context, attempt string) error {
	_, err := s.db.ExecContext(ctx, "UPDATE media_attempts SET reading=1 WHERE attempt=? AND reading=0 AND ended=0", attempt)
	return err
}
