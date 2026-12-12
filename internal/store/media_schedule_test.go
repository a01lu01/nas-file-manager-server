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
