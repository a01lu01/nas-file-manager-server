package store

import (
	"strings"
	"testing"
	"time"

	"github.com/a01lu01/nas-file-manager-server/internal/config"
)

func TestMediaNameAndReceiptFilteringAcrossSelectionAndLease(t *testing.T) {
	db, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx := t.Context()
	rule := config.AutomaticMedia{Directory: ".", MinBytes: 100, MaxBytes: 100, SkipBitrateBPS: 123, ExcludeTerms: " ÉdIT ,样片", OutputSuffix: "_交付", Profile: MediaEncodingProfile{Name: "test", Revision: strings.Repeat("b", 64)}}
	state := MonitorState{RootID: "root", Revision: "rev", RunID: "run"}
	cfg := config.FileMonitoring{Roots: []config.MonitorRoot{{RootID: "root", AutomaticMedia: &rule}}}
	cfg.Defaults()
	now := time.Now().UnixMilli()
	var records []MonitorCandidate
	for i, name := range []string{"édition.mov", "片_交付 (2).mp4", "样片_2.mp4", "片 · NFM.mp4", "archive/old.mp4", "片 (1).mp4"} {
		key := string(rune('a' + i))
		records = append(records, MonitorCandidate{ID: strings.Repeat(key, 64), Identity: key, Version: strings.Repeat("a", 64), RootID: "root", Revision: "rev", Path: name, Signal: "closed", SizeBytes: 100, State: "awaiting_verification", ObservedMS: now + int64(i)})
	}
	if _, err = db.db.ExecContext(ctx, `INSERT INTO jobs(id,owner,idempotency_key,fingerprint,kind,state,request_json,root_revision,result_json,created_ms,updated_ms,confirmed_bytes)
 VALUES('receipt','admin','key','fp','media_place','succeeded','{"root_id":"root"}','rev',json_object('target_identity','e','target_version',?,'target_path','old.mp4'),1,2,100)`, records[4].Version); err != nil {
		t.Fatal(err)
	}
	old := records[4]
	old.Signal = "history_selected"
	if n, skip, e := db.AddHistoryMetadata(ctx, "root", []MonitorCandidate{old}, 10); e != nil || n != 0 || skip != 1 {
		t.Fatal(n, skip, e)
	}
	if _, err = db.SaveMonitorBatch(ctx, state, records, nil, cfg); err != nil {
		t.Fatal(err)
	}
	scope := MediaAssessmentScope{RootID: "root", RootRevision: "rev", RuleRevision: rule.Revision(), Rule: rule}
	est, err := db.MediaHistory(ctx, scope, ".", "preview", "")
	if err != nil || est.ExcludedOutput != 3 || est.ExcludedTerm != 2 || est.Count != 1 {
		t.Fatal(est, err)
	}
	job, err := db.ClaimNewMediaAssessment(ctx, "node", 1, []MediaAssessmentScope{scope}, now+100, now+90000)
	if err != nil || job.Inputs.Source.Identity != "f" {
		t.Fatal(job, err)
	}
	if _, err = db.db.ExecContext(ctx, `UPDATE jobs SET result_json=json_set(result_json,'$.target_version','changed')`); err != nil {
		t.Fatal(err)
	}
	est, err = db.MediaHistory(ctx, scope, ".", "preview", "")
	if err != nil || est.ExcludedOutput != 2 || est.Count != 1 {
		t.Fatal(est, err)
	}
}
