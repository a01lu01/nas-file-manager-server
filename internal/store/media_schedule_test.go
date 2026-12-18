package store

import (
	"errors"
	"sync"
	"testing"
)

func TestMediaScheduleContentionYieldAndRetry(t *testing.T) {
	f, v, repl, inputs := mediaCheckFixture(t)
	db, ctx := f.db, t.Context()
	job, _, err := db.QueueMediaCheck(ctx, "owner", "preflight", v, repl, inputs, 100)
	if err != nil {
		t.Fatal(err)
	}
	if err = db.PrioritizeMedia(ctx, job.ID, "priority", 1, 101); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	out := make(chan MediaCheck, 2)
	allow := func(MediaCheck) bool { return true }
	for _, name := range []string{"left", "right"} {
		wg.Go(func() {
			item, e := db.ClaimMediaCheck(ctx, name, 1, 110, 250, allow)
			if e != nil {
				t.Error(e)
			}
			if item.ID != "" {
				out <- item
			}
		})
	}
	wg.Wait()
	if len(out) != 1 {
		t.Fatalf("lease holders = %d", len(out))
	}
	a := <-out
	if err = db.YieldMediaCheck(ctx, job.ID, "other", a.AttemptID, 111); !errors.Is(err, ErrMediaLeaseLost) {
		t.Fatal("wrong worker")
	}
	if err = db.YieldMediaCheck(ctx, job.ID, a.WorkerID, a.AttemptID, 112); err != nil {
		t.Fatal(err)
	}
	b, err := db.ClaimMediaCheck(ctx, "third", 1, 120, 280, allow)
	if err != nil || b.AttemptID == a.AttemptID || b.ID != job.ID {
		t.Fatal("not reissued")
	}
	if err = db.YieldMediaCheck(ctx, job.ID, a.WorkerID, a.AttemptID, 122); !errors.Is(err, ErrMediaLeaseLost) {
		t.Fatal("stale yield")
	}
	if _, err = db.RenewMediaCheck(ctx, job.ID, a.WorkerID, a.AttemptID, 123, 300); !errors.Is(err, ErrMediaLeaseLost) {
		t.Fatal("stale renew")
	}
	if err = db.BeginMediaRead(ctx, b.AttemptID); err != nil {
		t.Fatal(err)
	}
	if err = db.YieldMediaCheck(ctx, job.ID, b.WorkerID, b.AttemptID, 124); !errors.Is(err, ErrMediaLeaseLost) {
		t.Fatal("allowed yield during read")
	}
	if err = db.PrioritizeMedia(ctx, job.ID, "cancel", 0, 130); err != nil {
		t.Fatal(err)
	}
	if err = db.PrioritizeMedia(ctx, job.ID, "retry", 0, 131); err != nil {
		t.Fatal(err)
	}
	list, err := db.MediaQueue(ctx, job.ID)
	if err != nil || len(list) != 1 || list[0].Priority != 1 || list[0].State != "queued" || len(list[0].Attempts) != 2 || list[0].Attempts[1].State != "yielded" {
		t.Fatal(list, err)
	}
}

func TestVoluntaryYieldPreferredClaimAndSourceInvalidation(t *testing.T) {
	f, v, repl, inputs := mediaCheckFixture(t)
	db, ctx := f.db, t.Context()
	job, _, err := db.QueueMediaCheck(ctx, "owner", "voluntary-yield", v, repl, inputs, 100)
	if err != nil {
		t.Fatal(err)
	}
	allow := func(MediaCheck) bool { return true }

	// 验证队列摘要列表与指定 ID 领单
	claimable, err := db.ListClaimableMediaChecks(ctx, 105, allow, 10)
	if err != nil || len(claimable) != 1 || claimable[0].ID != job.ID {
		t.Fatalf("unexpected claimable list: %v %v", claimable, err)
	}
	claimed, err := db.ClaimMediaCheckByID(ctx, "node-a", 1, job.ID, 110, 300, allow)
	if err != nil || claimed.ID != job.ID || claimed.Attempts != 1 {
		t.Fatalf("preferred claim failed: %+v %v", claimed, err)
	}
	// 已被他机领取时返回 ErrMediaCheckUnavailable
	if _, err := db.ClaimMediaCheckByID(ctx, "node-b", 1, job.ID, 112, 300, allow); !errors.Is(err, ErrMediaCheckUnavailable) {
		t.Fatalf("expected ErrMediaCheckUnavailable, got %v", err)
	}

	// 进入读取阶段后，主动让出（host_busy）仍可放行且不消耗 attempts
	if err := db.BeginMediaRead(ctx, claimed.AttemptID); err != nil {
		t.Fatal(err)
	}
	if err := db.YieldMediaCheckWithReason(ctx, job.ID, "node-a", claimed.AttemptID, "host_busy", 120); err != nil {
		t.Fatalf("voluntary yield after read failed: %v", err)
	}
	reclaimed, err := db.ClaimMediaCheckByID(ctx, "node-b", 1, job.ID, 130, 320, allow)
	if err != nil || reclaimed.Attempts != 1 {
		t.Fatalf("expected attempts to remain 1 after voluntary yield, got %+v %v", reclaimed, err)
	}

	// 源片失配时终止租约并记录 failure_code
	if err := db.InvalidateMediaCheckSource(ctx, job.ID, "node-b", reclaimed.AttemptID, "source_changed", 140); err != nil {
		t.Fatalf("invalidate source failed: %v", err)
	}
	summary, err := db.MediaQueue(ctx, job.ID)
	if err != nil || len(summary) != 1 || summary[0].State != "invalidated" || summary[0].FailureCode != "source_changed" {
		t.Fatalf("unexpected invalidated summary: %+v %v", summary, err)
	}
}
