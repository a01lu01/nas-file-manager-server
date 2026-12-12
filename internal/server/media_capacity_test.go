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
