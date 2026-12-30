package store

import (
	"github.com/a01lu01/nas-file-manager-server/internal/config"

	"errors"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func TestReservationReclaimFencesExpiredAttempt(t *testing.T) {
	f, video, pending, inputs := mediaCheckFixture(t)
	ctx := t.Context()
	profile := MediaEncodingProfile{Name: "test-avc", Revision: strings.Repeat("a", 64)}
	if _, err := f.db.KeepVideoVersion(ctx, "manager", video, pending.ID); err != nil {
		t.Fatal(err)
	}
	job, _, err := f.db.QueueMediaEncoding(ctx, "manager", "quota-example", video, inputs.Source, profile, 100)
	if err != nil {
		t.Fatal(err)
	}
	allow := func(check MediaCheck) bool { return check.ID == job.ID }
	first, err := f.db.ClaimMediaCheck(ctx, "worker", 1, 110, 210, allow)
	if err != nil || first.ID != job.ID {
		t.Fatal("no lease", err)
	}
	const mib = 1 << 20
	sum := strings.Repeat("a", 64)
	_, created, err := f.db.ReserveMediaOutput(ctx, first, 160*mib, sum, 256*mib, 120)
	if err != nil || !created {
		t.Fatal("first reservation", err)
	}
	next, err := f.db.ClaimMediaCheck(ctx, "worker", 1, 211, 311, allow)
	if err != nil || next.ID != job.ID || first.AttemptID == next.AttemptID {
		t.Fatal("new lease", err)
	}
	_, _, err = f.db.ReserveMediaOutput(ctx, next, 160*mib, sum, 256*mib, 215)
	t.Logf("second 160MiB reservation denied as full at 256MiB: %v", errors.Is(err, ErrQueueFull))
	if !errors.Is(err, ErrQueueFull) {
		t.Fatal("capacity observation changed")
	}

	holds, err := f.db.OutputHolds(ctx, 0, 128, 215)
	if err != nil || len(holds) != 1 || !holds[0].Empty(215) {
		t.Fatal(holds, err)
	}
	if err = f.db.ReclaimOutput(ctx, holds[0], 215, func() error { return ErrMediaOutputChanged }); !errors.Is(err, ErrMediaOutputChanged) {
		t.Fatal(err)
	}
	if u, e := f.db.OutputUsage(ctx); e != nil || u.Reserved != 160*mib {
		t.Fatal(u, e)
	}
	if err = f.db.ReclaimOutput(ctx, holds[0], 215, func() error { return nil }); err != nil {
		t.Fatal(err)
	}
	_, created, err = f.db.ReserveMediaOutput(ctx, next, 160*mib, sum, 256*mib, 216)
	if err != nil || !created {
		t.Fatal("new attempt", err)
	}
	if _, again, e := f.db.ReserveMediaOutput(ctx, next, 160*mib, sum, 256*mib, 217); e != nil || again {
		t.Fatal(again, e)
	}
	if _, _, e := f.db.ReserveMediaOutput(ctx, first, 160*mib, sum, 256*mib, 218); !errors.Is(e, ErrMediaLeaseLost) {
		t.Fatal(e)
	}
	active, err := f.db.OutputHold(ctx, next.ID, next.AttemptID)
	if err != nil || active.Empty(218) {
		t.Fatal(active, err)
	}
	if e := f.db.ReclaimOutput(ctx, active, 218, func() error { t.Fatal("live lease"); return nil }); !errors.Is(e, ErrConflict) {
		t.Fatal(e)
	}
}

func TestConcurrentReservationsAndInterruptedPrivateCleanup(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "db")
	db, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	// Use completed monitored writes to obtain two independent encoding leases.
	rule := config.AutomaticMedia{Directory: ".", Dispatch: "automatic", MinBytes: 1, SkipBitrateBPS: 1,
		Profile: MediaEncodingProfile{Name: "p", Revision: strings.Repeat("e", 64)}}
	state := MonitorState{RootID: "r", Revision: "r1", RunID: "1"}
	policy := config.FileMonitoring{Roots: []config.MonitorRoot{{RootID: "r", AutomaticMedia: &rule}}}
	policy.Defaults()
	for _, id := range []string{"a", "b"} {
		_, err = db.SaveMonitorBatch(ctx, state, []MonitorCandidate{{ID: strings.Repeat(id, 64), RootID: "r", Revision: "r1", Identity: id, Version: strings.Repeat("c", 64), Path: id + ".mov", SizeBytes: 33, ObservedMS: 50, Signal: "closed", State: "awaiting_verification"}}, nil, policy)
		if err != nil {
			t.Fatal(err)
		}
	}
	scopes := []MediaAssessmentScope{{RootID: "r", RootRevision: "r1", RuleRevision: rule.Revision(), Rule: rule}}
	var wg sync.WaitGroup
	results := make(chan error, 2)
	for i := 0; i < 2; i++ {
		check, e := db.ClaimNewMediaAssessment(ctx, "w", 2, scopes, 100, 150)
		if e != nil || check.ID == "" {
			t.Fatal(e)
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			out, _, e := db.ReserveMediaOutput(ctx, check, 160, strings.Repeat("7", 64), 256, 110)
			if e == nil {
				_, e = db.AdvanceMediaOutput(ctx, check, out, 159, "obj", "", 120)
			}
			results <- e
		}()
	}
	wg.Wait()
	a, b := <-results, <-results
	if !(a == nil && errors.Is(b, ErrQueueFull) || b == nil && errors.Is(a, ErrQueueFull)) {
		t.Fatal(a, b)
	}
	items, err := db.OutputHolds(ctx, 0, 25, 0)
	if err != nil || len(items) != 1 {
		t.Fatal(items, err)
	}
	h := items[0]
	if h.Empty(200) || h.Offset != 159 {
		t.Fatal(h)
	}
	marker := strings.Repeat("1", 64)
	if ok, err := db.WriteMetadata(ctx, h.Key(), "", marker); !ok || err != nil {
		t.Fatal(ok, err)
	}
	h.Marker = marker
	if err = db.ReclaimOutput(ctx, h, 200, func() error { return ErrConflict }); !errors.Is(err, ErrConflict) {
		t.Fatal(err)
	}
	if err = db.Close(); err != nil {
		t.Fatal(err)
	}
	db, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	current, err := db.OutputHold(ctx, h.Task, h.Attempt)
	if err != nil || current.Marker != marker {
		t.Fatal(current, err)
	}
	if err = db.ReclaimOutput(ctx, current, 200, func() error { return nil }); err != nil {
		t.Fatal(err)
	}
	if u, err := db.OutputUsage(ctx); err != nil || u.Count != 0 {
		t.Fatal(u, err)
	}
	if marker, err := db.ReadMetadata(ctx, h.Key()); err != nil || marker != "" {
		t.Fatal(marker, err)
	}
}
