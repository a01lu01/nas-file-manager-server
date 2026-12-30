package store

import (
	"encoding/json"
	"testing"
)

func TestMediaCleanupProtectsBothVerificationInputs(t *testing.T) {
	f, v, rep, inputs := mediaCheckFixture(t)
	ctx := t.Context()
	check, _, err := f.db.QueueMediaCheck(ctx, "owner", "test-queue", v, rep, inputs, 100)
	if err != nil {
		t.Fatal(err)
	}
	c := inputs.Candidate
	payload, _ := json.Marshal(map[string]string{"root_id": check.RootID, "source_version": c.ReadVersion, "source_path": "renamed.mp4"})
	job, _, err := f.db.Submit(ctx, Job{Kind: "media_cleanup", Owner: "owner", RootRevision: c.ReadRevision, Request: payload}, "cleanup-test", "fingerprint", 10)
	if err != nil {
		t.Fatal(err)
	}
	verify := func(active bool) {
		t.Helper()
		for _, name := range []string{inputs.Source.Path, c.Path, "renamed.mp4"} {
			busy, err := f.db.HasMediaSourceReferences(ctx, check.RootID, name, job.ID)
			if err != nil || busy != active {
				t.Fatalf("%s busy=%v want=%v err=%v", name, busy, active, err)
			}
		}
		if busy, err := f.db.HasMediaSourceReferences(ctx, check.RootID, "unrelated.mp4", "other"); busy || err != nil {
			t.Fatalf("unexpected busy=%v err=%v", busy, err)
		}
	}
	verify(true)
	leased, err := f.db.ClaimMediaCheck(ctx, "worker", 1, 101, 200, func(MediaCheck) bool { return true })
	if err != nil || leased.ID != check.ID {
		t.Fatal(leased, err)
	}
	verify(true)
	if _, err := f.db.CancelMediaCheck(ctx, "owner", v.Asset.RootID, v.ID, check.ID, 110); err != nil {
		t.Fatal(err)
	}
	verify(false)
}
