package store

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"
)

func TestEncodingOutputBoundToAttemptAndConfirmedVersion(t *testing.T) {
	for _, backend := range []string{"nvdec-nvenc", "videotoolbox"} {
		t.Run(backend, func(t *testing.T) { testEncodingOutput(t, backend) })
	}
}
func testEncodingOutput(t *testing.T, backend string) {
	f, video, pending, inputs := mediaCheckFixture(t)
	ctx := t.Context()
	profile := MediaEncodingProfile{Name: "test-avc", Revision: strings.Repeat("a", 64)}
	if _, _, err := f.db.QueueMediaEncoding(ctx, "manager", "encode-locked", video, inputs.Source, profile, 100); !errors.Is(err, ErrMediaCheckActive) {
		t.Fatal(err)
	}
	if _, err := f.db.KeepVideoVersion(ctx, "manager", video, pending.ID); err != nil {
		t.Fatal(err)
	}
	queued, created, err := f.db.QueueMediaEncoding(ctx, "manager", "encode-only", video, inputs.Source, profile, 110)
	if err != nil || !created || queued.Kind != MediaKindEncode || queued.ReplacementID != pending.ID {
		t.Fatal(queued, created, err)
	}
	profile.Revision = strings.Repeat("b", 64)
	if _, _, err := f.db.QueueMediaEncoding(ctx, "manager", "encode-only", video, inputs.Source, profile, 111); !errors.Is(err, ErrConflict) {
		t.Fatal(err)
	}
	lease, err := f.db.ClaimMediaCheck(ctx, "worker", 1, 120, 200, func(check MediaCheck) bool { return check.Inputs.Profile == queued.Inputs.Profile })
	if err != nil || lease.ID == "" {
		t.Fatal(lease, err)
	}
	digest := strings.Repeat("d", 64)
	if _, _, err := f.db.ReserveMediaOutput(ctx, lease, 12, digest, 11, 125); !errors.Is(err, ErrQueueFull) {
		t.Fatal(err)
	}
	out, created, err := f.db.ReserveMediaOutput(ctx, lease, 12, digest, 20, 125)
	if err != nil || !created || out.Offset != 0 || out.State != "receiving" {
		t.Fatal(out, created, err)
	}
	gone := lease
	gone.AttemptID = ID()
	if _, _, err := f.db.ReserveMediaOutput(ctx, gone, 12, digest, 20, 126); !errors.Is(err, ErrMediaLeaseLost) {
		t.Fatal(err)
	}
	cursor, err := f.db.AdvanceMediaOutput(ctx, lease, out, 5, "test-object", "", 130)
	if err != nil {
		t.Fatal(err)
	}
	reopened, created, err := f.db.ReserveMediaOutput(ctx, lease, 12, digest, 20, 131)
	if err != nil || created || reopened != cursor || cursor.Offset != 5 {
		t.Fatal(reopened, cursor, err)
	}
	version := strings.Repeat("e", 64)
	if _, err := f.db.AdvanceMediaOutput(ctx, lease, cursor, 12, "wrong-object", version, 132); !errors.Is(err, ErrMediaOutputChanged) {
		t.Fatal(err)
	}
	ready, err := f.db.AdvanceMediaOutput(ctx, lease, cursor, 12, "test-object", version, 133)
	if err != nil || ready.State != "ready" || ready.Version != version {
		t.Fatal(ready, err)
	}
	report := testReport(lease)
	report.Candidate = report.Source
	report.Candidate.SizeBytes, report.Candidate.Version = 12, version
	if _, err := f.db.SaveMediaReport(ctx, lease.ID, lease.WorkerID, lease.AttemptID, report, 140); !errors.Is(err, ErrMediaReportInvalid) {
		t.Fatal(err)
	}
	report.Candidate.TransferSHA, report.Candidate.DiskSHA = digest, digest
	report.Backend = "unsupported"
	if _, err := f.db.SaveMediaReport(ctx, lease.ID, lease.WorkerID, lease.AttemptID, report, 140); !errors.Is(err, ErrMediaReportInvalid) {
		t.Fatal("invalid execution metadata", err)
	}
	report.Backend = backend
	report.LayoutDiffers = true
	saved, err := f.db.SaveMediaReport(ctx, lease.ID, lease.WorkerID, lease.AttemptID, report, 141)
	if err != nil || saved.State != "reported" || saved.Report == nil || saved.Report.Outcome != "needs_review" ||
		!strings.Contains(strings.Join(saved.Report.Observations, ","), "media_layout_differs") {
		t.Fatal(saved, err)
	}
	report.Backend = ""
	if _, err := f.db.SaveMediaReport(ctx, lease.ID, lease.WorkerID, lease.AttemptID, report, 142); err != nil {
		t.Fatal("legacy receipt replay", err)
	}
	report.Backend = "cpu"
	if _, err := f.db.SaveMediaReport(ctx, lease.ID, lease.WorkerID, lease.AttemptID, report, 143); !errors.Is(err, ErrMediaReportConflict) {
		t.Fatal("changed execution metadata", err)
	}
	queue, err := f.db.MediaQueue(ctx, lease.ID)
	if err != nil || len(queue) != 1 || queue[0].Backend != backend || queue[0].TaskNumber != queued.TaskNumber || !strings.HasPrefix(queued.TaskNumber, "M") {
		t.Fatal(queue, err)
	}
	verified, err := f.db.GetMediaOutput(ctx, lease)
	if err != nil || verified.State != "verified" || verified.Identity != ready.Identity {
		t.Fatal(verified, err)
	}
	if _, err := f.db.AdvanceMediaOutput(ctx, lease, cursor, 12, "test-object", version, 142); !errors.Is(err, ErrMediaLeaseLost) {
		t.Fatal(err)
	}
	unchanged, err := f.db.GetVideo(ctx, video.Asset.RootID, video.ID)
	if err != nil || unchanged.PublishedAssetID != video.PublishedAssetID || unchanged.CurrentAssetID != video.CurrentAssetID {
		t.Fatal(unchanged, err)
	}
}

func TestSchemaElevenMigrationPreservesPriorMediaReceipt(t *testing.T) {
	f, video, pending, inputs := mediaCheckFixture(t)
	ctx := t.Context()
	if _, _, err := f.db.QueueMediaCheck(ctx, "manager", "old-report", video, pending, inputs, 110); err != nil {
		t.Fatal(err)
	}
	lease, err := f.db.ClaimMediaCheck(ctx, "worker", 1, 120, 200, func(MediaCheck) bool { return true })
	if err != nil {
		t.Fatal(err)
	}
	report := testReport(lease)
	if _, err := f.db.SaveMediaReport(ctx, lease.ID, lease.WorkerID, lease.AttemptID, report, 130); err != nil {
		t.Fatal(err)
	}
	var filename string
	if err := f.db.db.QueryRow("SELECT file FROM pragma_database_list WHERE name='main'").Scan(&filename); err != nil {
		t.Fatal(err)
	}
	if _, err := f.db.db.Exec("DROP TABLE media_outputs; ALTER TABLE media_checks DROP COLUMN kind; PRAGMA user_version=11"); err != nil {
		t.Fatal(err)
	}
	if err := f.db.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(filepath.Dir(filename))
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	prior, err := reopened.SaveMediaReport(ctx, lease.ID, lease.WorkerID, lease.AttemptID, report, 400)
	if err != nil || prior.Kind != MediaKindVerify || prior.State != "reported" || prior.Report.ReceivedMS != 130 {
		t.Fatal(prior, err)
	}
}
