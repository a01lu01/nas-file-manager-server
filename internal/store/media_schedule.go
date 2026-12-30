package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"path"
	"slices"
	"strings"
)

var ErrMediaCheckUnavailable = errors.New("media_check_unavailable")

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
	return s.YieldMediaCheckWithReason(ctx, id, worker, attempt, "", now)
}

// YieldMediaCheckWithReason 允许持有有效租约且尚未进入 output 预留阶段的节点归还任务。
// 携带主动让出原因（host_busy/system_sleep/user_paused）时放开 reading=0 限制且不消耗 attempts 重试次数；
// 不传 reason 的旧调用保持原有预检让出语义。
func (s *Store) YieldMediaCheckWithReason(ctx context.Context, id, worker, attempt, reason string, now int64) error {
	switch reason {
	case "host_busy", "system_sleep", "user_paused":
		result, err := s.db.ExecContext(ctx, `UPDATE media_checks SET state='queued',
 attempts=CASE WHEN attempts>0 THEN attempts-1 ELSE 0 END,
 worker_id='',attempt_id='',lease_expires_ms=0,updated_ms=? WHERE `+activeMediaLease+`
 AND NOT EXISTS(SELECT 1 FROM media_outputs o WHERE o.task_id=media_checks.id AND o.attempt_id=media_checks.attempt_id)`, now, id, worker, attempt, now)
		if err != nil {
			return err
		}
		if n, _ := result.RowsAffected(); n != 1 {
			return ErrMediaLeaseLost
		}
		return nil
	case "":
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
	default:
		return ErrConflict
	}
}

// InvalidateMediaCheckSource 在源片永久失配或缺失时终止租约并标记任务为 invalidated，记录失败原因码。
func (s *Store) InvalidateMediaCheckSource(ctx context.Context, id, worker, attempt, failureCode string, now int64) error {
	if failureCode == "" {
		failureCode = "source_changed"
	}
	record := MediaReportRecord{
		Evidence: MediaReport{
			SchemaVersion: 1,
			FailedInput:   "source",
			FailureCode:   failureCode,
		},
		Outcome:      "input_failed",
		Observations: []string{failureCode},
		ReceivedMS:   now,
	}
	payload, err := json.Marshal(record)
	if err != nil {
		return err
	}
	result, err := s.db.ExecContext(ctx, `UPDATE media_checks SET state='invalidated',report_json=?,lease_expires_ms=0,updated_ms=? WHERE `+activeMediaLease+`
 AND NOT EXISTS(SELECT 1 FROM media_outputs o WHERE o.task_id=media_checks.id AND o.attempt_id=media_checks.attempt_id AND o.state='verified')`, payload, now, id, worker, attempt, now)
	if err != nil {
		return err
	}
	if n, _ := result.RowsAffected(); n != 1 {
		return ErrMediaLeaseLost
	}
	return nil
}

// ListClaimableMediaChecks 按调度优先级返回当前可领取的排队任务列表（供手动挡只读队列摘要使用）。
func (s *Store) ListClaimableMediaChecks(ctx context.Context, now int64, eligible func(MediaCheck) bool, limit int) ([]MediaCheck, error) {
	if limit <= 0 || limit > 100 {
		limit = 50
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	if err = settleMediaChecks(ctx, tx, now); err != nil {
		return nil, err
	}
	rows, err := tx.QueryContext(ctx, "SELECT "+mediaCheckColumns+
		" FROM media_checks WHERE state='queued' OR (state='leased' AND lease_expires_ms<=?) ORDER BY COALESCE((SELECT priority FROM media_priorities WHERE task_id=media_checks.id),0) DESC,kind='assessment',sequence", now)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []MediaCheck
	for rows.Next() {
		row, err := scanMediaCheck(rows)
		if err != nil {
			return nil, err
		}
		if eligible(row) {
			out = append(out, row)
			if len(out) >= limit {
				break
			}
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}
	return out, tx.Commit()
}

// ClaimMediaCheckByID 原子领取指定的排队任务；若目标任务已被他机领取、失效或不满足资格则返回 ErrMediaCheckUnavailable。
func (s *Store) ClaimMediaCheckByID(ctx context.Context, worker string, maxLeases int, preferredID string, now, until int64, eligible func(MediaCheck) bool) (MediaCheck, error) {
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
	check, err := scanMediaCheck(tx.QueryRowContext(ctx, "SELECT "+mediaCheckColumns+
		" FROM media_checks WHERE id=? AND (state='queued' OR (state='leased' AND lease_expires_ms<=?))", preferredID, now))
	if errors.Is(err, ErrNotFound) {
		return MediaCheck{}, ErrMediaCheckUnavailable
	}
	if err != nil {
		return MediaCheck{}, err
	}
	if !eligible(check) {
		return MediaCheck{}, ErrMediaCheckUnavailable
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
	Bindings          []string             `json:"-"`
	Targets           []string             `json:"target_nodes,omitempty"`
	WaitingForTargets bool                 `json:"waiting_for_targets,omitempty"`
	TaskNumber        string               `json:"task_number,omitempty"`
	Owner             string               `json:"-"`
	SavedOutput       bool                 `json:"saved_output,omitempty"`
	Reviewable        bool                 `json:"reviewable,omitempty"`
	Backend           string               `json:"execution_backend,omitempty"`
	ID                string               `json:"id"`
	Root              string               `json:"root"`
	Video             string               `json:"video_id"`
	FileName          string               `json:"file_name,omitempty"`
	SourceBytes       int64                `json:"source_bytes,omitempty"`
	OutputBytes       int64                `json:"output_bytes,omitempty"`
	Worker            string               `json:"worker"`
	State             string               `json:"state"`
	Kind              string               `json:"kind"`
	Profile           MediaEncodingProfile `json:"profile,omitzero"`
	Priority          int                  `json:"priority"`
	Created           int64                `json:"created_ms"`
	Updated           int64                `json:"updated_ms"`
	Started           int64                `json:"started_ms,omitempty"`
	DurationMS        int64                `json:"duration_ms,omitempty"`
	Output            string               `json:"output"`
	Result            string               `json:"outcome"`
	FailureCode       string               `json:"failure_code,omitempty"`
	Attempts          []MediaAttempt       `json:"attempts"`
}

func (s *Store) MediaQueue(ctx context.Context, filter string) ([]MediaSummary, error) {
	var params []any
	where := ""
	if filter != "" {
		where = " WHERE id=?"
		params = append(params, filter)
	}
	rows, err := s.db.QueryContext(ctx, `SELECT coalesce(json_extract(inputs_json,'$.target_bindings'),''),task_number,id,root_id,video_id,worker_id,state,
 CASE WHEN kind='encoding' AND json_type(inputs_json,'$.assessment')='object' THEN 'automatic_encoding' ELSE kind END,created_ms,updated_ms,
 coalesce((SELECT priority FROM media_priorities WHERE task_id=m.id),0),
 coalesce((SELECT state FROM media_outputs WHERE task_id=m.id AND attempt_id=m.attempt_id),
 (SELECT json_extract(value,'$.state') FROM metadata WHERE key='media_release/'||m.id||'/'||m.attempt_id),''),
 coalesce(json_extract(inputs_json,'$.profile.name'),''),coalesce(json_extract(inputs_json,'$.profile.revision'),''),
 coalesce(json_extract(nullif(report_json,''),'$.outcome'),''),
 coalesce(json_extract(nullif(report_json,''),'$.evidence.execution_backend'),''),
 coalesce(json_extract(nullif(report_json,''),'$.evidence.failure_code'),''),owner,
 coalesce(nullif(json_extract(inputs_json,'$.Source.Name'),''),''),
 coalesce(json_extract(inputs_json,'$.Source.Path'),''),
 coalesce(CAST(json_extract(nullif(report_json,''),'$.evidence.source.size_bytes') AS INTEGER), CAST(json_extract(inputs_json,'$.Source.SizeBytes') AS INTEGER), 0),
 coalesce((SELECT size_bytes FROM media_outputs WHERE task_id=m.id AND attempt_id=m.attempt_id), CAST(json_extract(nullif(report_json,''),'$.evidence.candidate.size_bytes') AS INTEGER), 0),
 (m.kind='encoding' AND EXISTS(SELECT 1 FROM jobs j WHERE j.kind='media_place' AND j.state='succeeded' AND json_extract(j.request_json,'$.media_id')=m.id)
 AND NOT EXISTS(SELECT 1 FROM metadata WHERE key='media_deleted/'||m.id||'/'||m.attempt_id AND substr(value,1,5)='done/')),
 coalesce((SELECT started FROM media_attempts WHERE task_id=m.id ORDER BY started DESC LIMIT 1), 0),
 coalesce((SELECT CASE WHEN ended>started THEN ended-started ELSE 0 END FROM media_attempts WHERE task_id=m.id AND ended>0 ORDER BY started DESC LIMIT 1), 0)
 FROM media_checks m`+where+` ORDER BY state IN ('leased','queued') DESC,sequence DESC LIMIT 250`, params...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []MediaSummary{}
	for rows.Next() {
		var q MediaSummary
		var sourcePath, targets string
		if err := rows.Scan(&targets, &q.TaskNumber, &q.ID, &q.Root, &q.Video, &q.Worker, &q.State, &q.Kind, &q.Created, &q.Updated, &q.Priority, &q.Output, &q.Profile.Name, &q.Profile.Revision, &q.Result, &q.Backend, &q.FailureCode, &q.Owner, &q.FileName, &sourcePath, &q.SourceBytes, &q.OutputBytes, &q.SavedOutput, &q.Started, &q.DurationMS); err != nil {
			return nil, err
		}
		if targets != "" {
			q.Bindings = strings.Split(targets, ",")
		}
		if q.FileName == "" && sourcePath != "" {
			q.FileName = path.Base(sourcePath)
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

// HasActiveMediaProfile reports whether any queued or leased task still references the preset revision.
func (s *Store) HasActiveMediaProfile(ctx context.Context, profile MediaEncodingProfile) (bool, error) {
	var exists int
	err := s.db.QueryRowContext(ctx, `SELECT 1 FROM media_checks
 WHERE state IN ('queued','leased')
 AND json_extract(inputs_json,'$.profile.name')=?
 AND json_extract(inputs_json,'$.profile.revision')=?
 LIMIT 1`, profile.Name, profile.Revision).Scan(&exists)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return true, nil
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
