package server

import (
	"github.com/a01lu01/nas-file-manager-server/internal/config"
	"github.com/a01lu01/nas-file-manager-server/internal/store"
	"testing"
)

func TestMediaClaimFitsWorkerBudget(t *testing.T) {
	for _, tt := range []struct {
		kind string
		need int64
	}{{store.MediaKindAssess, 100}, {store.MediaKindEncode, 200}, {store.MediaKindVerify, 140}} {
		task := store.MediaCheck{Kind: tt.kind}
		task.Inputs.Source.SizeBytes = 100
		if tt.kind == store.MediaKindVerify {
			task.Inputs.Candidate.SizeBytes = 40
		}
		if !fitsMediaBudget(task, -1) || !fitsMediaBudget(task, tt.need) || fitsMediaBudget(task, tt.need-1) {
			t.Error(tt.kind)
		}
	}
	scopes := []store.MediaAssessmentScope{
		{Rule: config.AutomaticMedia{Dispatch: "automatic", MinBytes: 60}},
		{Rule: config.AutomaticMedia{Dispatch: "automatic", MinBytes: 1}, RuleRevision: "unchanged"},
		{Rule: config.AutomaticMedia{MinBytes: 1, MaxBytes: 80}},
	}
	capped := limitMediaScopes(scopes, 100)
	if len(capped) != 2 || capped[0].Rule.MaxBytes != 50 || capped[0].RuleRevision != "unchanged" || capped[1].Rule.MaxBytes != 80 {
		t.Fatal(capped)
	}
	if len(limitMediaScopes(scopes, 0)) != 0 {
		t.Error("zero available space")
	}
}

func TestMediaAssessmentSizeAndWorkspaceLimits(t *testing.T) {
	const capBytes int64 = 128 << 20
	rule := config.AutomaticMedia{Directory: "course", Dispatch: "manual", MinBytes: 1, MaxBytes: capBytes}
	const path = "course/a/b/lesson.MOV"
	if !rule.Includes(path, 1) || !rule.Includes(path, capBytes) ||
		rule.Includes(path, 0) || rule.Includes(path, capBytes+1) ||
		rule.Includes(path+".uploading", 1) || rule.Includes("course-other/lesson.MOV", 1) {
		t.Fatal("wrong assessment file or inclusive size boundary")
	}
	const large int64 = 5 << 30
	for _, tc := range []struct {
		mode                   string
		maximum, budget, limit int64
	}{
		{"manual", capBytes, large, capBytes},
		{"manual", 0, large, large},
		{"automatic", 0, large, large / 2},
		{"automatic", 0, 2*large - 1, large - 1},
		{"automatic", 0, 2 * large, large},
	} {
		rule.Dispatch, rule.MaxBytes = tc.mode, tc.maximum
		revision := rule.Revision()
		got := limitMediaScopes([]store.MediaAssessmentScope{{Rule: rule, RuleRevision: revision}}, tc.budget)
		if len(got) != 1 || got[0].Rule.MaxBytes != tc.limit || got[0].RuleRevision != revision {
			t.Errorf("wrong workspace limit or changed rule revision for %+v: %+v", tc, got)
		}
	}
}
