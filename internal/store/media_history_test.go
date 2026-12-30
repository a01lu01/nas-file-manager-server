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
	if _, err = db.SaveMonitorBatch(ctx, state, []MonitorCandidate{{ID: strings.Repeat("f", 64), RootID: "r", Revision: "rev", Identity: "f", Version: strings.Repeat("c", 64), Path: "course/sub/renamed.mov", SizeBytes: 129 << 20, ObservedMS: 300, Signal: "moved", State: "writing"}}, nil, policy); err != nil {
		t.Fatal(err)
	}
	save("f", "course/sub/renamed.mov", "closed", 129<<20, 301)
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
	if e = f.db.RecordMediaReviewMail(ctx, first, "sent"); !errors.Is(e, ErrConflict) {
		t.Fatal("late result changed the current attempt", e)
	}
	if e = f.db.RecordMediaReviewMail(ctx, second, "failed"); e != nil {
		t.Fatal(e)
	}
	state, stamp, e := f.db.ReadMediaReviewMail(ctx, job.ID, "v")
	if state != "failed" || stamp != second.CreatedMS || e != nil {
		t.Fatal(state, stamp, e)
	}
	if state, _, e = f.db.ReadMediaReviewMail(ctx, job.ID, "old-version"); state != "" || e != nil {
		t.Fatal("used the mail state of a different output", state, e)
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

func TestHistoryLimitAndPromotionFromOldFilters(t *testing.T) {
	db, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx := t.Context()
	rule := config.AutomaticMedia{Dispatch: "manual", Directory: ".", MinBytes: 1, SkipBitrateBPS: 2000, Profile: MediaEncodingProfile{Name: "avc", Revision: strings.Repeat("b", 64)}}
	scope := MediaAssessmentScope{RootID: "r", RootRevision: "rev", RuleRevision: rule.Revision(), Rule: rule, Policy: &rule, ManualOnly: true}
	_, err = db.db.ExecContext(ctx, `WITH RECURSIVE numbers(n) AS (VALUES(1) UNION ALL SELECT n+1 FROM numbers WHERE n<1001)
 INSERT INTO monitor_candidates(id,root_id,revision,path,updated_ms,record_json)
 SELECT cast(n AS TEXT),'r','rev',n||'/course.mov',n,json_object('ID',cast(n AS TEXT),'Revision','rev','RootID','r','Version',?,
 'Identity','obj-'||n,'SizeBytes',200000000,'Path',n||'/course.mov','State','awaiting_verification','ObservedMS',n,'Signal','closed') FROM numbers`, strings.Repeat("f", 64))
	if err != nil {
		t.Fatal(err)
	}
	all, err := db.MediaHistory(ctx, scope, ".", "preview", "")
	if err != nil || !all.Truncated || all.Count != historyLimit {
		t.Fatal(all, err)
	}
	if _, err = db.MediaHistory(ctx, scope, ".", "start", all.Proof); !errors.Is(err, ErrConflict) {
		t.Fatal(err)
	}
	tail, e := db.HistoryPage(ctx, scope, ".", "preview", "", 1, false)
	if e != nil || tail.Count != 1 || tail.Truncated || tail.Proof == all.Proof {
		t.Fatal(tail, e)
	}
	for _, a := range []string{"start_page", "pause", "resume", "stop"} {
		all, e = db.HistoryPage(ctx, scope, ".", a, all.Proof, 0, false)
		if e != nil || all.Paused != (a == "pause") {
			t.Fatal(a, e)
		}
		if a == "pause" {
			if item, err := db.ClaimNewMediaAssessment(ctx, "worker", 1, []MediaAssessmentScope{scope}, 2000, 3000); err == nil && item.ID != "" {
				t.Fatal("paused history claimed")
			}
		}
	}
	one, err := db.MediaHistory(ctx, scope, "1", "preview", "")
	if err != nil || one.Count != 1 || one.Truncated {
		t.Fatal(one, err)
	}
	if _, err = db.MediaHistory(ctx, scope, "1", "start", one.Proof); err != nil {
		t.Fatal(err)
	}
	c, err := db.ClaimNewMediaAssessment(ctx, "worker", 1, []MediaAssessmentScope{scope}, 2000, 3000)
	if err != nil || c.ID == "" || c.Inputs.Assessment.CandidateID != "1" {
		t.Fatal(c, err)
	}
}
