package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"math"
	"strings"

	"github.com/a01lu01/nas-file-manager-server/internal/config"
)

const assessmentOwner = "@media-assessment"

type MediaAssessmentInput struct {
	Early          bool                   `json:"early,omitempty"`
	Target         TargetMetrics          `json:"target,omitzero"`
	Folder         string                 `json:"folder,omitempty"`
	Policy         *config.AutomaticMedia `json:"policy,omitempty"`
	CandidateID    string                 `json:"candidate_id"`
	RuleRevision   string                 `json:"rule_revision"`
	SkipBitrateBPS int64                  `json:"skip_bitrate_bps"`
}

type TargetMetrics struct {
	Encoder    string `json:"encoder"`
	Short, FPS int
}
type MediaAssessmentScope struct {
	ScopeRevision    string
	ScopeSince       int64
	Target           TargetMetrics
	Children         []string
	Variants         []MediaAssessmentScope
	Early, NoHistory bool

	SinceMS                            int64
	ManualOnly                         bool
	Policy                             *config.AutomaticMedia
	RootID, RootRevision, RuleRevision string
	Rule                               config.AutomaticMedia
}

type MediaAssessment struct {
	Partial       bool               `json:"partial,omitempty"`
	RangeRequests int                `json:"range_requests,omitempty"`
	RangeBytes    int64              `json:"range_bytes,omitempty"`
	ProbeFallback string             `json:"probe_fallback,omitempty"`
	RuleRevision  string             `json:"rule_revision"`
	Source        MediaInputEvidence `json:"source"`
	Outcome       string             `json:"outcome"`
	Reason        string             `json:"reason"`
	Codec         string             `json:"codec,omitempty"`
	Width         int                `json:"width,omitempty"`
	Height        int                `json:"height,omitempty"`
	FPSMilli      int                `json:"fps_milli,omitempty"`
	BitrateBPS    int64              `json:"bitrate_bps,omitempty"`
}

func (s *Store) migrateMediaAssessments() error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	// Widen the previous kind check without discarding attempts, ordering or
	// output associations. Output rows use the immutable check ID.
	if _, err := tx.Exec(`ALTER TABLE media_checks RENAME TO media_checks_v14;
	  CREATE TABLE media_checks(
		sequence INTEGER PRIMARY KEY AUTOINCREMENT,id TEXT NOT NULL UNIQUE,owner TEXT NOT NULL,intent_key TEXT NOT NULL,root_id TEXT NOT NULL,
		video_id TEXT NOT NULL,replacement_id TEXT NOT NULL,source_asset_id TEXT NOT NULL,published_asset_id TEXT NOT NULL,
		mapping_revision INTEGER NOT NULL,inputs_json TEXT NOT NULL,
		state TEXT NOT NULL CHECK(state IN ('queued','leased','cancelled','invalidated','attempts_exhausted','reported')),
		worker_id TEXT NOT NULL DEFAULT '',attempt_id TEXT NOT NULL DEFAULT '',lease_expires_ms INTEGER NOT NULL DEFAULT 0,
		attempts INTEGER NOT NULL DEFAULT 0,created_ms INTEGER NOT NULL,updated_ms INTEGER NOT NULL,report_json TEXT NOT NULL DEFAULT '',
		kind TEXT NOT NULL DEFAULT 'verification' CHECK(kind IN ('verification','encoding','assessment')),UNIQUE(owner,intent_key));`); err != nil {
		return err
	}
	fields := "sequence,intent_key," + mediaCheckColumns
	if _, err := tx.Exec("INSERT INTO media_checks(" + fields + ") SELECT " + fields + " FROM media_checks_v14"); err != nil {
		return err
	}
	if _, err := tx.Exec(`INSERT INTO sqlite_sequence(name,seq) SELECT 'media_checks',seq FROM sqlite_sequence
	  WHERE name='media_checks_v14' AND NOT EXISTS(SELECT 1 FROM sqlite_sequence WHERE name='media_checks');
	  UPDATE sqlite_sequence SET seq=max(seq,coalesce((SELECT seq FROM sqlite_sequence WHERE name='media_checks_v14'),0)) WHERE name='media_checks';
	  DROP TABLE media_checks_v14;
	  CREATE UNIQUE INDEX media_checks_active ON media_checks(video_id,replacement_id,mapping_revision) WHERE state IN ('queued','leased');
	  CREATE INDEX media_checks_dispatch ON media_checks(state,sequence);
	  CREATE INDEX media_checks_owner ON media_checks(owner,root_id,video_id,sequence DESC);
	  CREATE INDEX media_checks_worker ON media_checks(worker_id,lease_expires_ms) WHERE state='leased';
	  CREATE INDEX IF NOT EXISTS monitor_media_ready ON monitor_candidates(root_id,revision,updated_ms,id)
	  WHERE json_extract(record_json,'$.MediaReady')=1;
	  CREATE INDEX IF NOT EXISTS media_encodings_source ON media_checks(root_id,source_asset_id)
	  WHERE state='reported';
	  PRAGMA user_version=15;`); err != nil {
		return err
	}
	return tx.Commit()
}

func completedMediaObservation(ctx context.Context, tx *sql.Tx, item MonitorCandidate, known bool) (bool, error) {
	if !validMediaDigest(item.Version) || item.Identity == "" {
		return false, nil
	}
	if known || item.Signal == "closed" || item.WriteClosed {
		return true, nil
	}
	// A delegated local upload can match an exact confirmed publication.
	// SMB identities from another backend are never equated by filename.
	var confirmed bool
	err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM upload_events
	  WHERE root_id=? AND root_revision=? AND object_id=? AND version=?)`,
		item.RootID, item.Revision, eventObject(item.Revision, item.Identity), item.Version).Scan(&confirmed)
	return confirmed, err
}

const mediaAssessmentCurrent = `(media_checks.kind IN ('assessment','encoding')
 AND json_extract(media_checks.inputs_json,'$.assessment.candidate_id') IS NOT NULL AND EXISTS(SELECT 1 FROM monitor_candidates c
	WHERE c.id=json_extract(media_checks.inputs_json,'$.assessment.candidate_id')
	AND c.root_id=media_checks.root_id AND c.revision=json_extract(media_checks.inputs_json,'$.Source.RootRevision')
	AND json_extract(c.record_json,'$.Version')=json_extract(media_checks.inputs_json,'$.Source.Version')
	AND json_extract(c.record_json,'$.MediaReady')=1))`

const nextMediaObservation = `SELECT c.record_json
 FROM monitor_candidates c INDEXED BY monitor_media_ready
 WHERE c.root_id=? AND c.revision=? AND json_extract(c.record_json,'$.MediaReady')=1
 AND (?='.' OR instr(c.path,?||'/')=1)
 AND NOT EXISTS (SELECT 1 FROM json_each(?) sub WHERE instr(c.path,sub.value||'/')=1)
 AND (?='' OR lower(substr(c.path,-4))='.'||?)
 AND NOT EXISTS (SELECT 1 FROM json_each(?) suffix WHERE length(suffix.value)>0 AND lower(substr(substr(c.path,1,length(c.path)-4),-length(suffix.value)))=lower(suffix.value))
 AND json_extract(c.record_json,'$.SizeBytes')>=?
 AND (?=0 OR json_extract(c.record_json,'$.SizeBytes')<=?)
 AND ((?=0 AND coalesce(json_extract(c.record_json,'$.Signal'),'')!='history_selected' AND coalesce(json_extract(c.record_json,'$.FirstMediaMS'),c.updated_ms)>?) OR
 ((c.id||':'||json_extract(c.record_json,'$.Version')) IN (SELECT key||':'||value FROM json_each(?))
 AND (?='.' OR instr(c.path,?||'/')=1))) ` + availableObservation + ` ORDER BY c.updated_ms,c.id LIMIT 1`

const availableObservation = ` AND NOT EXISTS(SELECT 1 FROM media_checks running WHERE running.root_id=c.root_id
 AND running.state IN ('queued','leased') AND json_extract(running.inputs_json,'$.assessment.candidate_id')=c.id
 AND json_extract(running.inputs_json,'$.Source.Version')=json_extract(c.record_json,'$.Version'))
 AND NOT EXISTS(SELECT 1 FROM media_checks job WHERE job.owner=? AND
	job.intent_key='assessment:'||c.id||':'||json_extract(c.record_json,'$.Version')||':'||?)
 AND NOT EXISTS(SELECT 1 FROM video_assets source
	JOIN media_checks job ON job.root_id=source.root_id AND job.source_asset_id=source.id
	AND job.kind='encoding' AND job.state='reported'
	JOIN media_outputs output ON output.task_id=job.id AND output.attempt_id=job.attempt_id AND output.state='verified'
	WHERE source.root_id=c.root_id AND source.root_revision=c.revision
	AND source.identity=json_extract(c.record_json,'$.Identity') AND source.version=json_extract(c.record_json,'$.Version')
	AND json_extract(job.inputs_json,'$.profile.revision')=? AND json_extract(job.report_json,'$.outcome')='decoded')
 AND NOT EXISTS(SELECT 1 FROM jobs j WHERE j.kind='media_place' AND j.state='succeeded'
	AND j.root_revision=c.revision AND json_extract(j.request_json,'$.root_id')=c.root_id
	AND json_extract(j.result_json,'$.target_path')=c.path
	AND json_extract(j.result_json,'$.target_modified_ms')=json_extract(c.record_json,'$.ModifiedMS')
	AND j.confirmed_bytes=json_extract(c.record_json,'$.SizeBytes'))
 AND NOT EXISTS(SELECT 1 FROM video_assets output
	JOIN video_publications publication ON publication.source_asset_id=output.id AND publication.created_ms=output.created_ms
	JOIN video_publications previous ON previous.id=publication.previous_id AND previous.source_asset_id<>output.id
	WHERE output.root_id=c.root_id AND output.root_revision=c.revision
	AND output.identity=json_extract(c.record_json,'$.Identity') AND output.version=json_extract(c.record_json,'$.Version'))
`

// ClaimNewMediaAssessment turns a durable completed observation into a lease.
// This keeps observations waiting under the existing retention budget while
// manual work or another lease is using the node's capacity.
func (s *Store) ClaimNewMediaAssessment(ctx context.Context, worker string, maxLeases int, scopes []MediaAssessmentScope, now, until int64) (MediaCheck, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return MediaCheck{}, err
	}
	defer tx.Rollback()
	var active, leased int
	if err := tx.QueryRowContext(ctx, `SELECT count(*),coalesce(sum(state='leased' AND worker_id=? AND lease_expires_ms>?),0)
	  FROM media_checks WHERE state IN ('queued','leased')`, worker, now).Scan(&active, &leased); err != nil {
		return MediaCheck{}, err
	}
	if leased >= maxLeases || active >= MaxOpenMediaChecks {
		return MediaCheck{}, nil
	}
	var item MonitorCandidate
	var matched MediaAssessmentScope
	for _, scope := range scopes {
		rule := scope.Rule
		batch, err := historyFor(ctx, tx, scope)
		if err != nil {
			return MediaCheck{}, err
		}
		if scope.ManualOnly && len(batch.Items) == 0 {
			continue
		}
		if batch.Paused || scope.NoHistory {
			batch.Items = nil
		}
		children, _ := json.Marshal(scope.Children)
		suffixes, _ := json.Marshal(strings.Split(rule.Exclude, ","))
		allow, _ := json.Marshal(batch.Items)
		next, err := scanMonitorCandidate(tx.QueryRowContext(ctx, nextMediaObservation,
			scope.RootID, scope.RootRevision, rule.Directory, rule.Directory, string(children), rule.Extension, rule.Extension, string(suffixes), rule.MinBytes, rule.MaxBytes, rule.MaxBytes,
			scope.ManualOnly, scope.SinceMS, string(allow), batch.Directory, batch.Directory,
			assessmentOwner, scope.RuleRevision, rule.Profile.Revision))
		if errors.Is(err, ErrNotFound) {
			continue
		}
		if err != nil {
			return MediaCheck{}, err
		}
		if item.ID == "" || next.ObservedMS < item.ObservedMS {
			item, matched = next, scope
		}
	}
	if item.ID == "" {
		return MediaCheck{}, nil
	}
	kind := "video/mp4"
	if config.RecordingExtension(item.Path) == ".mov" {
		kind = "video/quicktime"
	}
	source := VideoAsset{RootID: item.RootID, RootRevision: item.Revision, Identity: item.Identity, Version: item.Version,
		ReadVersion: item.Version, SizeBytes: item.SizeBytes, MediaType: kind}
	assessment := &MediaAssessmentInput{Folder: matched.Rule.Directory, Early: matched.Early, Target: matched.Target, Policy: matched.Policy, CandidateID: item.ID, RuleRevision: matched.RuleRevision, SkipBitrateBPS: matched.Rule.SkipBitrateBPS}
	inputs := MediaCheckInputs{Source: source, Profile: matched.Rule.Profile, Assessment: assessment}
	payload, err := json.Marshal(inputs)
	if err != nil {
		return MediaCheck{}, err
	}
	recordingID := ""
	if item.Recording != nil {
		recordingID = item.Recording.ID
	}
	key := "assessment:" + item.ID + ":" + item.Version + ":" + matched.RuleRevision
	taskKind := MediaKindAssess
	if matched.Rule.Dispatch == "automatic" {
		taskKind = MediaKindEncode
	}
	check := MediaCheck{ID: ID(), Owner: assessmentOwner, RootID: item.RootID, VideoID: recordingID, Kind: taskKind, Inputs: inputs,
		MappingRevision: 1, State: "leased", WorkerID: worker, AttemptID: ID(), LeaseExpiresMS: until, Attempts: 1, CreatedMS: now, UpdatedMS: now}
	_, err = tx.ExecContext(ctx, `INSERT INTO media_checks(id,owner,intent_key,root_id,video_id,replacement_id,source_asset_id,
	  published_asset_id,mapping_revision,inputs_json,state,worker_id,attempt_id,lease_expires_ms,attempts,created_ms,updated_ms,kind)
	  VALUES(?,?,?,?,?,?,'','',1,?,'leased',?,?,?,1,?,?,?)`,
		check.ID, check.Owner, key, check.RootID, check.VideoID, key, payload, worker, check.AttemptID, until, now, now, taskKind)
	if err != nil {
		return MediaCheck{}, err
	}
	check.ReplacementID = key
	return check, tx.Commit()
}

func (r MediaAssessment) valid(check MediaCheck) bool {
	if check.Inputs.Assessment == nil || (check.Kind == MediaKindEncode && r.Outcome == "encode_recommended") || r.RuleRevision != check.Inputs.Assessment.RuleRevision ||
		!r.validSource(check) || r.Source.DecodedMS != 0 || r.Source.VideoFrames != 0 ||
		r.Width < 0 || r.Width > 32768 || r.Height < 0 || r.Height > 32768 || r.FPSMilli < 0 || r.FPSMilli > 1000000 || r.BitrateBPS < 0 {
		return false
	}
	switch r.Codec {
	case "", "h264", "hevc", "other":
	default:
		return false
	}
	if r.Outcome == "needs_review" {
		switch r.Reason {
		case "probe_failed", "probe_container_unsupported", "probe_invalid", "video_track_missing", "audio_codec_unsupported", "profile_incompatible", "metrics_unavailable":
			return true
		}
		return false
	}
	if r.Source.DurationMS < 1 || r.Source.VideoTracks != 1 || r.Width < 1 || r.Height < 1 || r.FPSMilli < 1 || r.BitrateBPS < 1 || r.Codec == "" {
		return false
	}
	a := check.Inputs.Assessment
	if policy := a.Policy; policy != nil && policy.Criteria != (config.VideoCriteria{}) {
		t := a.Target
		if t.Encoder == "" || r.BitrateBPS != int64(math.Round(float64(r.Source.SizeBytes)*8000/float64(r.Source.DurationMS))) {
			return false
		}
		codec := "h264"
		if t.Encoder == "libx265" {
			codec = "hevc"
		}
		out, reason := policy.Criteria.Decision(r.Source.DurationMS, r.BitrateBPS, a.SkipBitrateBPS, r.Codec, t.Short > 0 && min(r.Width, r.Height) > t.Short, t.FPS > 0 && r.FPSMilli > t.FPS*1000, codec != r.Codec)
		return out == r.Outcome && reason == r.Reason
	}
	switch r.Outcome {
	case "skip":
		return r.Reason == "matches_profile" && r.BitrateBPS <= check.Inputs.Assessment.SkipBitrateBPS
	case "encode_recommended":
		return r.Reason == "picture_constraints" || r.Reason == "codec_differs" ||
			(r.Reason == "bitrate_above_target" && r.BitrateBPS > check.Inputs.Assessment.SkipBitrateBPS)
	default:
		return false
	}
}

func (s *Store) SaveMediaAssessment(ctx context.Context, id, worker, attempt string, result MediaAssessment, now int64) (MediaCheck, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return MediaCheck{}, err
	}
	defer tx.Rollback()
	check, err := scanMediaCheck(tx.QueryRowContext(ctx, "SELECT "+mediaCheckColumns+" FROM media_checks WHERE "+mediaReportAttempt, id, worker, attempt, now))
	if errors.Is(err, ErrNotFound) {
		return MediaCheck{}, ErrMediaLeaseLost
	}
	if err != nil {
		return MediaCheck{}, err
	}
	if check.State == "reported" {
		if check.Report == nil || check.Report.Assessment == nil || *check.Report.Assessment != result {
			return MediaCheck{}, ErrMediaReportConflict
		}
		return check, nil
	}
	if !result.valid(check) {
		return MediaCheck{}, ErrMediaReportInvalid
	}
	record := MediaReportRecord{Outcome: result.Outcome, Observations: []string{result.Reason}, ReceivedMS: now, Assessment: &result}
	payload, err := json.Marshal(record)
	if err != nil {
		return MediaCheck{}, err
	}
	if _, err := tx.ExecContext(ctx, "UPDATE media_checks SET state='reported',report_json=?,lease_expires_ms=0,updated_ms=? WHERE id=?",
		payload, now, id); err != nil {
		return MediaCheck{}, err
	}
	check.State, check.Report, check.LeaseExpiresMS, check.UpdatedMS = "reported", &record, 0, now
	return check, tx.Commit()
}

func (r MediaAssessment) validSource(check MediaCheck) bool {
	if r.RangeBytes < 0 || r.RangeBytes > 4<<20 || r.RangeRequests < 0 || r.RangeRequests > 8 {
		return false
	}
	switch r.ProbeFallback {
	case "", "range", "metadata", "full", "timeout":
	default:
		return false
	}
	v := check.Inputs.Source
	if !r.Partial {
		return r.Source.valid(v)
	}
	return check.Inputs.Assessment.Early && r.ProbeFallback == "" && r.RangeBytes > 0 && r.RangeBytes < v.SizeBytes && r.RangeRequests > 0 &&
		r.Outcome == "skip" && r.Source.Version == v.Version && r.Source.SizeBytes == v.SizeBytes && r.Source.TransferSHA == "" && r.Source.DiskSHA == "" &&
		r.Source.DurationMS > 0 && r.BitrateBPS == int64(math.Round(float64(v.SizeBytes)*8000/float64(r.Source.DurationMS)))
}
