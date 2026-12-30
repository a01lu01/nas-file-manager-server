package store

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
)

var (
	ErrMediaReportInvalid  = errors.New("media_report_invalid")
	ErrMediaReportConflict = errors.New("media_report_conflict")
)

type MediaInputEvidence struct {
	Version     string `json:"version"`
	SizeBytes   int64  `json:"size_bytes"`
	TransferSHA string `json:"transfer_sha256"`
	DiskSHA     string `json:"disk_sha256"`
	VideoTracks int    `json:"video_tracks"`
	AudioTracks int    `json:"audio_tracks"`
	Subtitles   int    `json:"subtitle_tracks"`
	DurationMS  int64  `json:"duration_ms"`
	DecodedMS   int64  `json:"decoded_ms"`
	VideoFrames int64  `json:"decoded_video_frames"`
}

type MediaReport struct {
	Backend       string             `json:"execution_backend,omitempty"`
	SchemaVersion int                `json:"schema_version"`
	ToolVersion   string             `json:"tool_version"`
	Source        MediaInputEvidence `json:"source"`
	Candidate     MediaInputEvidence `json:"candidate,omitzero"`
	FailedInput   string             `json:"failed_input,omitempty"`
	FailureCode   string             `json:"failure_code,omitempty"`
	LayoutDiffers bool               `json:"layout_differs,omitempty"`
	FramesDiffer  bool               `json:"frames_differ,omitempty"`
}

type MediaReportRecord struct {
	Evidence     MediaReport      `json:"evidence"`
	Outcome      string           `json:"outcome"`
	Observations []string         `json:"observations"`
	ReceivedMS   int64            `json:"received_ms"`
	Assessment   *MediaAssessment `json:"assessment,omitempty"`
}

type MediaReportEffects struct {
	Notify, IssuesOnly bool
	AutoSave           *Job
	PlacementLimit     int
}

func (e MediaInputEvidence) valid(asset VideoAsset) bool {
	if e.Version != asset.ReadVersion || e.SizeBytes != asset.SizeBytes || e.SizeBytes <= 0 ||
		!validMediaDigest(e.TransferSHA) || e.DiskSHA != e.TransferSHA {
		return false
	}
	return e.VideoTracks >= 0 && e.VideoTracks <= 32 && e.AudioTracks >= 0 && e.AudioTracks <= 32 &&
		e.Subtitles >= 0 && e.Subtitles <= 32 && e.VideoTracks+e.AudioTracks+e.Subtitles <= 32 &&
		e.DurationMS >= 0 && e.DecodedMS >= 0 && e.VideoFrames >= 0
}

func (e MediaInputEvidence) decoded() bool {
	return e.VideoTracks > 0 && e.VideoFrames > 0 && e.DecodedMS > 0
}

func (r MediaReport) record(check MediaCheck, now int64) (MediaReportRecord, error) {
	if r.SchemaVersion != 1 || len(r.ToolVersion) == 0 || len(r.ToolVersion) > 80 ||
		strings.ContainsFunc(r.ToolVersion, func(c rune) bool {
			return !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || strings.ContainsRune(".+-_~:", c))
		}) || !r.Source.valid(check.Inputs.Source) {
		return MediaReportRecord{}, ErrMediaReportInvalid
	}
	encodingStopped := check.Kind == MediaKindEncode && r.FailedInput == "source"
	if encodingStopped && r.Candidate != (MediaInputEvidence{}) || !encodingStopped && !r.Candidate.valid(check.Inputs.Candidate) {
		return MediaReportRecord{}, ErrMediaReportInvalid
	}
	out := MediaReportRecord{Evidence: r, Outcome: "decoded", Observations: []string{}, ReceivedMS: now}
	if r.FailedInput != "" || r.FailureCode != "" {
		if r.FailedInput != "source" && r.FailedInput != "candidate" || r.FailedInput == "candidate" && !r.Source.decoded() {
			return MediaReportRecord{}, ErrMediaReportInvalid
		}
		switch r.FailureCode {
		case "probe_failed", "probe_container_unsupported", "probe_invalid", "video_track_missing", "audio_codec_unsupported", "decode_failed", "decode_incomplete":
		case "trial_profile_unsupported":
			if !encodingStopped {
				return MediaReportRecord{}, ErrMediaReportInvalid
			}
		default:
			return MediaReportRecord{}, ErrMediaReportInvalid
		}
		out.Outcome = "input_failed"
		return out, nil
	}
	source, candidate := r.Source, r.Candidate
	if !source.decoded() || !candidate.decoded() {
		return MediaReportRecord{}, ErrMediaReportInvalid
	}
	if r.LayoutDiffers {
		out.Observations = append(out.Observations, "media_layout_differs")
	}
	if r.FramesDiffer {
		out.Observations = append(out.Observations, "frame_count_differs")
	}
	if source.DurationMS == 0 || candidate.DurationMS == 0 {
		out.Observations = append(out.Observations, "duration_unavailable")
	} else {
		if max(source.DurationMS, candidate.DurationMS)-min(source.DurationMS, candidate.DurationMS) > 500 {
			out.Observations = append(out.Observations, "duration_differs")
		}
		if source.DurationMS-source.DecodedMS > 500 || candidate.DurationMS-candidate.DecodedMS > 500 {
			out.Observations = append(out.Observations, "decoded_duration_short")
		}
	}
	for _, tracks := range []struct {
		source, candidate int
		flag              string
	}{{source.VideoTracks, candidate.VideoTracks, "video_track_count_differs"},
		{source.AudioTracks, candidate.AudioTracks, "audio_track_count_differs"},
		{source.Subtitles, candidate.Subtitles, "subtitle_track_count_differs"}} {
		if tracks.source != tracks.candidate {
			out.Observations = append(out.Observations, tracks.flag)
		}
	}
	if candidate.SizeBytes >= source.SizeBytes {
		out.Observations = append(out.Observations, "candidate_not_smaller")
	}
	if len(out.Observations) != 0 {
		out.Outcome = "needs_review"
	}
	return out, nil
}

const mediaReportAttempt = "id=? AND worker_id=? AND attempt_id=? AND (state='reported' OR (state='leased' AND lease_expires_ms>? AND " +
	mediaCheckCurrent + "))"

func (s *Store) MediaReportAttempt(ctx context.Context, id, worker, attempt string, now int64) (MediaCheck, error) {
	check, err := scanMediaCheck(s.db.QueryRowContext(ctx, "SELECT "+mediaCheckColumns+" FROM media_checks WHERE "+mediaReportAttempt, id, worker, attempt, now))
	if errors.Is(err, ErrNotFound) {
		return MediaCheck{}, ErrMediaLeaseLost
	}
	return check, err
}

func (s *Store) SaveMediaReport(ctx context.Context, id, worker, attempt string, input MediaReport, now int64) (MediaCheck, error) {
	return s.SaveMediaReportWithEffects(ctx, id, worker, attempt, input, now, MediaReportEffects{})
}

func (s *Store) SaveMediaReportWithEffects(ctx context.Context, id, worker, attempt string, input MediaReport, now int64, effects MediaReportEffects) (MediaCheck, error) {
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
	if check.Kind == MediaKindAssess {
		return MediaCheck{}, ErrMediaReportInvalid
	}
	if input.Backend != "" && (check.Kind != MediaKindEncode || input.FailedInput == "source" || input.Backend != "cpu" && input.Backend != "nvdec-nvenc" && input.Backend != "amf" && input.Backend != "qsv" && input.Backend != "videotoolbox") {
		return MediaCheck{}, ErrMediaReportInvalid
	}
	if check.State == "reported" {
		// A lost receipt may be retried across a rolling upgrade. Missing
		// telemetry is compatible, but never replace a recorded measurement.
		if check.Report != nil && (check.Report.Evidence.Backend == "" || input.Backend == "") {
			input.Backend = check.Report.Evidence.Backend
		}
		if check.Report == nil || check.Report.Evidence != input {
			return MediaCheck{}, ErrMediaReportConflict
		}
		return check, nil
	}
	verifyOutput := check.Kind == MediaKindEncode && input.FailedInput != "source"
	if verifyOutput {
		out, err := scanMediaOutput(tx.QueryRowContext(ctx, mediaOutputLookup, check.ID, check.AttemptID))
		if errors.Is(err, ErrNotFound) {
			return MediaCheck{}, ErrMediaReportInvalid
		}
		if err != nil {
			return MediaCheck{}, err
		}
		if out.State != "ready" || out.Offset != out.SizeBytes || out.SHA256 != input.Candidate.TransferSHA ||
			out.Version != input.Candidate.Version || out.SizeBytes != input.Candidate.SizeBytes {
			return MediaCheck{}, ErrMediaReportInvalid
		}
		check.Inputs.Candidate = VideoAsset{ReadVersion: out.Version, SizeBytes: out.SizeBytes}
	}
	record, err := input.record(check, now)
	if err != nil {
		return MediaCheck{}, err
	}
	payload, err := json.Marshal(record)
	if err != nil {
		return MediaCheck{}, err
	}
	if _, err := tx.ExecContext(ctx, "UPDATE media_checks SET state='reported',report_json=?,lease_expires_ms=0,updated_ms=? WHERE id=?", payload, now, id); err != nil {
		return MediaCheck{}, err
	}
	if verifyOutput {
		if _, err := tx.ExecContext(ctx, "UPDATE media_outputs SET state='verified' WHERE task_id=? AND attempt_id=? AND state='ready'", id, attempt); err != nil {
			return MediaCheck{}, err
		}
	}
	if verifyOutput && effects.Notify && check.Inputs.Assessment != nil &&
		(record.Outcome == "decoded" && !effects.IssuesOnly || record.Outcome == "needs_review") {
		if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO media_review_mail(task_id,output_version,created_ms)
			VALUES(?,?,?)`, id, input.Candidate.Version, now); err != nil {
			return MediaCheck{}, err
		}
	}
	if verifyOutput && record.Outcome == "decoded" && effects.AutoSave != nil {
		if err := saveAutomaticPlacement(ctx, tx, check, *effects.AutoSave, effects.PlacementLimit); err != nil {
			return MediaCheck{}, err
		}
	}
	check.State, check.Report, check.LeaseExpiresMS, check.UpdatedMS = "reported", &record, 0, now
	return check, tx.Commit()
}
