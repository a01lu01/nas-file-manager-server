package store

import (
	"errors"
	"strings"
	"testing"

	"github.com/a01lu01/nas-file-manager-server/internal/config"
)

func TestHistoryBoundariesSnapshotStopAndManual(t *testing.T) {
	ctx := t.Context()
	db, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	rule := config.AutomaticMedia{Dispatch: "manual", Directory: "course", MinBytes: 10, MaxBytes: 1 << 30, SkipBitrateBPS: 4000,
		Profile: MediaEncodingProfile{Name: "course", Revision: strings.Repeat("a", 64)}}
	state := MonitorState{RootID: "r", Revision: "rev", RunID: "run"}
	policy := config.FileMonitoring{Roots: []config.MonitorRoot{{RootID: "r", AutomaticMedia: &rule}}}
	policy.Defaults()
	scope := MediaAssessmentScope{RootID: "r", RootRevision: "rev", RuleRevision: rule.Revision(), Rule: rule, Policy: &rule, SinceMS: 200, ManualOnly: true}
	save := func(id, path, signal string, size, at int64) {
		t.Helper()
		_, err = db.SaveMonitorBatch(ctx, state, []MonitorCandidate{{ID: strings.Repeat(id, 64), RootID: "r", Revision: "rev", Path: path, Identity: id, Version: strings.Repeat("c", 64), ObservedMS: at, Signal: signal, State: "awaiting_verification", SizeBytes: size}}, nil, policy)
		if err != nil {
			t.Fatal(err)
		}
	}
	save("a", "course/sub/movie.mov", "closed", 1<<30, 100)
	save("b", "course/sub/tiny.mov", "closed", 9, 101)
	save("c", "course/sub/huge.mov", "closed", 1<<30+1, 102)
	save("d", "course/sub/unknown.mov", "reconciled", 129<<20, 103)
	save("e", "course/sub-else/outside.mov", "closed", 129<<20, 104)
	claim := func() MediaCheck {
		t.Helper()
		c, e := db.ClaimNewMediaAssessment(ctx, "w", 5, []MediaAssessmentScope{scope}, 300, 900)
		if e != nil {
			t.Fatal(e)
		}
		return c
	}
	history := func(action, token string) MediaEstimate {
		t.Helper()
		v, e := db.MediaHistory(ctx, scope, "course/sub", action, token)
		if e != nil {
			t.Fatal(e)
		}
		return v
	}
	if _, e := db.MediaHistory(ctx, scope, "course2", "preview", ""); !errors.Is(e, ErrConflict) {
		t.Fatal(e)
	}
	p := history("preview", "")
	if p.Count != 1 || p.Small != 1 || p.Large != 1 || p.Unconfirmed != 1 || p.Bytes != 1<<30 || claim().ID != "" {
		t.Fatal(p)
	}
	save("f", "course/sub/second.mov", "closed", 129<<20, 105)
	if _, e := db.MediaHistory(ctx, scope, "course/sub", "start", p.Proof); !errors.Is(e, ErrConflict) {
		t.Fatal("changed preview", e)
	}
	p = history("preview", "")
	if p.Count != 2 {
		t.Fatal(p)
	}
	originalProof := p.Proof
	b := history("start", originalProof)
	history("stop", b.Proof)
	if _, e := db.MediaHistory(ctx, scope, "course/sub", "start", originalProof); !errors.Is(e, ErrConflict) {
		t.Fatal("replayed start after stop", e)
	}
	b = history("start", history("preview", "").Proof)
	save("0", "course/sub/later.mov", "closed", 11, 260)
	first := claim()
	if first.Kind != MediaKindAssess || first.Inputs.Source.SizeBytes != 1<<30 {
		t.Fatal(first)
	}
	if got := history("preview", ""); got.Remaining != 1 || got.Proof != b.Proof {
		t.Fatal(got)
	}
	history("stop", b.Proof)
	if claim().ID != "" {
		t.Fatal("stop did not fence unclaimed jobs")
	}
	scope.ManualOnly = false
	save("f", "course/sub/renamed.mov", "moved", 129<<20, 301)
	if next := claim(); next.Inputs.Source.SizeBytes != 11 || next.Kind != MediaKindAssess {
		t.Fatal(next)
	}
	if claim().ID != "" {
		t.Fatal("rename bypassed history boundary")
	}
	if _, e := db.MediaCheckLease(ctx, first.ID, "w", first.AttemptID, 350); e != nil {
		t.Fatal("stop cancelled a live lease", e)
	}
}
func TestReviewMailRetryIsSeparateAndIdempotent(t *testing.T) {
	f, video, pending, inputs := mediaCheckFixture(t)
	ctx := t.Context()
	if _, e := f.db.KeepVideoVersion(ctx, "manager", video, pending.ID); e != nil {
		t.Fatal(e)
	}
	job, _, e := f.db.QueueMediaEncoding(ctx, "manager", "notice", video, inputs.Source, MediaEncodingProfile{Name: "a", Revision: strings.Repeat("b", 64)}, 100)
	if e != nil {
		t.Fatal(e)
	}
	for _, sql := range []string{
		"UPDATE media_checks SET state='reported',attempt_id='a' WHERE id=?",
		"INSERT INTO media_outputs(task_id,attempt_id,size_bytes,sha256,version,state) VALUES(?,'a',1,'hash','v','verified')",
		"INSERT INTO media_review_mail(task_id,output_version,created_ms) VALUES(?,'v',100)",
	} {
		if _, err := f.db.db.ExecContext(ctx, sql, job.ID); err != nil {
			t.Fatal(err)
		}
	}
	first, e := f.db.ClaimMediaReviewMail(ctx, 101)
	if e != nil {
		t.Fatal(e)
	}
	if e = f.db.RetryReviewMail(ctx, first, 102); !errors.Is(e, ErrConflict) {
		t.Fatal(e)
	}
	if e = f.db.MarkInterruptedReviewMail(ctx); e != nil {
		t.Fatal(e)
	}
	if _, e = f.db.ClaimMediaReviewMail(ctx, 103); !errors.Is(e, ErrNotFound) {
		t.Fatal(e)
	}
	if e = f.db.RetryReviewMail(ctx, first, 104); e != nil {
		t.Fatal(e)
	}
	second, e := f.db.ClaimMediaReviewMail(ctx, 105)
	if e != nil {
		t.Fatal(e)
	}
	if e = f.db.RecordMediaReviewMail(ctx, first, true); e != nil {
		t.Fatal(e)
	}
	if e = f.db.RecordMediaReviewMail(ctx, second, false); e != nil {
		t.Fatal(e)
	}
	state, stamp, e := f.db.ReadMediaReviewMail(ctx, job.ID)
	if state != "needs_verification" || stamp != 104 || e != nil {
		t.Fatal(state, stamp, e)
	}
	if e = f.db.RetryReviewMail(ctx, first, 110); !errors.Is(e, ErrConflict) {
		t.Fatal("stale retry", e)
	}
	if _, e = f.db.WriteMetadata(ctx, autoReviewPrefix+job.ID, "", "approved"); e != nil {
		t.Fatal(e)
	}
	if e = f.db.RetryReviewMail(ctx, second, 111); !errors.Is(e, ErrConflict) {
		t.Fatal("decided", e)
	}
}
