package store

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"
)

func testReport(check MediaCheck) MediaReport {
	read := func(asset VideoAsset) MediaInputEvidence {
		digest := strings.Repeat("a", 64)
		return MediaInputEvidence{Version: asset.ReadVersion, SizeBytes: asset.SizeBytes, TransferSHA: digest,
			DiskSHA: digest, VideoTracks: 1, AudioTracks: 1, DurationMS: 10000, DecodedMS: 10000, VideoFrames: 300}
	}
	return MediaReport{SchemaVersion: 1, ToolVersion: "6.1.1-3ubuntu5", Source: read(check.Inputs.Source), Candidate: read(check.Inputs.Candidate)}
}

func TestMediaReportValidatesEvidenceAndFinishesLease(t *testing.T) {
	fixture, video, replacement, inputs := mediaCheckFixture(t)
	ctx := t.Context()
	if _, _, err := fixture.db.QueueMediaCheck(ctx, "manager", "report-intent", video, replacement, inputs, 100); err != nil {
		t.Fatal(err)
	}
	check, err := fixture.db.ClaimMediaCheck(ctx, "worker", 1, 110, 200, func(MediaCheck) bool { return true })
	if err != nil || check.ID == "" {
		t.Fatal(check, err)
	}
	good := testReport(check)
	for _, edit := range []func(*MediaReport){
		func(r *MediaReport) { r.Source.DiskSHA = strings.Repeat("b", 64) },
		func(r *MediaReport) { r.Candidate.Version = strings.Repeat("b", 64) },
		func(r *MediaReport) { r.Candidate.SizeBytes++ },
		func(r *MediaReport) { r.Candidate.VideoFrames = 0 },
		func(r *MediaReport) { r.ToolVersion = "/private/clip.mov" },
		func(r *MediaReport) { r.FailureCode = "unexpected_payload" },
	} {
		bad := good
		edit(&bad)
		if _, err := fixture.db.SaveMediaReport(ctx, check.ID, "worker", check.AttemptID, bad, 120); !errors.Is(err, ErrMediaReportInvalid) {
			t.Fatal(err)
		}
	}
	if _, err := fixture.db.SaveMediaReport(ctx, check.ID, "other-worker", check.AttemptID, good, 121); !errors.Is(err, ErrMediaLeaseLost) {
		t.Fatal(err)
	}
	good.Candidate.AudioTracks = 0
	good.Candidate.DecodedMS = 9000
	saved, err := fixture.db.SaveMediaReport(ctx, check.ID, "worker", check.AttemptID, good, 122)
	if err != nil || saved.State != "reported" || saved.Report == nil || saved.Report.Outcome != "needs_review" ||
		saved.LeaseExpiresMS != 0 || !strings.Contains(strings.Join(saved.Report.Observations, ","), "audio_track_count_differs") {
		t.Fatal(saved, err)
	}
	if _, err := fixture.db.RenewMediaCheck(ctx, check.ID, "worker", check.AttemptID, 123, 222); !errors.Is(err, ErrMediaLeaseLost) {
		t.Fatal(err)
	}
	repeat, err := fixture.db.SaveMediaReport(ctx, check.ID, "worker", check.AttemptID, good, 300)
	if err != nil || repeat.Report.ReceivedMS != 122 {
		t.Fatal(repeat, err)
	}
	good.Candidate.AudioTracks = 1
	if _, err := fixture.db.SaveMediaReport(ctx, check.ID, "worker", check.AttemptID, good, 301); !errors.Is(err, ErrMediaReportConflict) {
		t.Fatal(err)
	}
	reported, err := fixture.db.LatestMediaCheck(ctx, "manager", video.Asset.RootID, video.ID, 305)
	if err != nil || reported.Report.Evidence.Candidate.AudioTracks != 0 || reported.Report.ReceivedMS != 122 {
		t.Fatal(reported, err)
	}
	got, err := fixture.db.LatestVideoReplacement(ctx, video.Asset.RootID, video.ID)
	if err != nil || got != replacement {
		t.Fatal(got, err)
	}
	if _, created, err := fixture.db.QueueMediaCheck(ctx, "manager", "report-new-check", video, replacement, inputs, 306); err != nil || !created {
		t.Fatal(created, err)
	}
}

func TestMediaReportCannotUseExpiredOrCancelledAttempt(t *testing.T) {
	fixture, video, replacement, inputs := mediaCheckFixture(t)
	ctx := t.Context()
	if _, _, err := fixture.db.QueueMediaCheck(ctx, "manager", "report-expiry", video, replacement, inputs, 100); err != nil {
		t.Fatal(err)
	}
	check, err := fixture.db.ClaimMediaCheck(ctx, "worker", 1, 110, 200, func(MediaCheck) bool { return true })
	if err != nil {
		t.Fatal(err)
	}
	report := testReport(check)
	if _, err := fixture.db.SaveMediaReport(ctx, check.ID, "worker", check.AttemptID, report, 200); !errors.Is(err, ErrMediaLeaseLost) {
		t.Fatal(err)
	}
	next, err := fixture.db.ClaimMediaCheck(ctx, "worker", 1, 205, 300, func(MediaCheck) bool { return true })
	if err != nil || next.AttemptID == check.AttemptID {
		t.Fatal(next, err)
	}
	if _, err := fixture.db.SaveMediaReport(ctx, check.ID, "worker", check.AttemptID, report, 210); !errors.Is(err, ErrMediaLeaseLost) {
		t.Fatal(err)
	}
	if _, err := fixture.db.CancelMediaCheck(ctx, "manager", video.Asset.RootID, video.ID, next.ID, 211); err != nil {
		t.Fatal(err)
	}
	if _, err := fixture.db.SaveMediaReport(ctx, next.ID, "worker", next.AttemptID, report, 212); !errors.Is(err, ErrMediaLeaseLost) {
		t.Fatal(err)
	}
}

func TestSchemaTenMediaReportsPreserveLeaseAndReportAfterRestart(t *testing.T) {
	fixture, video, replacement, inputs := mediaCheckFixture(t)
	ctx := t.Context()
	if _, _, err := fixture.db.QueueMediaCheck(ctx, "manager", "media-v10-migration", video, replacement, inputs, 100); err != nil {
		t.Fatal(err)
	}
	lease, err := fixture.db.ClaimMediaCheck(ctx, "worker", 1, 110, 200, func(MediaCheck) bool { return true })
	if err != nil {
		t.Fatal(err)
	}
	var filename string
	if err := fixture.db.db.QueryRow("SELECT file FROM pragma_database_list WHERE name='main'").Scan(&filename); err != nil {
		t.Fatal(err)
	}
	if _, err := fixture.db.db.Exec("ALTER TABLE media_checks DROP COLUMN task_number; ALTER TABLE media_checks DROP COLUMN report_json; PRAGMA user_version=10"); err != nil {
		t.Fatal(err)
	}
	if err := fixture.db.Close(); err != nil {
		t.Fatal(err)
	}
	offline, err := Open(filepath.Dir(filename))
	if err != nil {
		t.Fatal(err)
	}
	lease.TaskNumber = "" // v10 had no daily display numbers.
	got, err := offline.MediaCheckLease(ctx, lease.ID, "worker", lease.AttemptID, 120)
	if err != nil || got != lease || offline.InstanceID != fixture.db.InstanceID {
		offline.Close()
		t.Fatal(got, err)
	}
	report := testReport(got)
	report.FailureCode, report.FailedInput = "decode_failed", "candidate"
	report.Candidate.VideoFrames, report.Candidate.DecodedMS = 0, 0
	done, err := offline.SaveMediaReport(ctx, got.ID, "worker", got.AttemptID, report, 121)
	closeErr := offline.Close()
	if err != nil || closeErr != nil || done.Report == nil || done.Report.Outcome != "input_failed" {
		t.Fatal(done, err, closeErr)
	}
	offline, err = Open(filepath.Dir(filename))
	if err != nil {
		t.Fatal(err)
	}
	defer offline.Close()
	repeat, err := offline.SaveMediaReport(ctx, got.ID, "worker", got.AttemptID, report, 300)
	if err != nil || repeat.State != "reported" || repeat.Report.ReceivedMS != 121 {
		t.Fatal(repeat, err)
	}
}
