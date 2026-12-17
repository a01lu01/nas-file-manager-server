package monitor

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/a01lu01/nas-file-manager-server/internal/config"
	"github.com/a01lu01/nas-file-manager-server/internal/store"
)

func TestWarmIndexReopensAndVerifies(t *testing.T) {
	m, dir := testRoot(t)
	m.mounts = []*watchMount{{prefix: ".", root: m.root}}
	m.root = nil
	m.onDemand = true
	ctx := t.Context()
	walk := func() {
		m.startWalk(&m.registration, ".")
		for m.registration.active() {
			m.registerBatch(ctx)
		}
		m.publish()
	}
	for _, sub := range []string{"first", "second"} {
		if err := os.Mkdir(filepath.Join(dir, sub), 0700); err != nil {
			t.Fatal(err)
		}
	}
	walk()
	m.saveIndex(ctx, true)
	m.removeWatches(".")
	if err := os.Rename(filepath.Join(dir, "first"), filepath.Join(dir, "changed")); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(dir, "third"), 0700); err != nil {
		t.Fatal(err)
	}
	m.restoreIndex(ctx)
	if len(m.seed) != 3 {
		t.Fatalf("checkpoint %v", m.seed)
	}
	walk()
	if m.state.Restored != 2 || m.state.WatchCount != 4 || m.state.ReconciliationPending || len(m.pending) != 0 || m.hardGap {
		t.Fatal(m.state)
	}
	old, _ := m.store.ReadMetadata(ctx, "watch_index_v2/root")
	if ok, err := m.store.WriteMetadata(ctx, "watch_index_v2/root", old, "invalid"); err != nil || !ok {
		t.Fatal(err)
	}
	m.removeWatches(".")
	m.restoreIndex(ctx)
	if len(m.seed) != 0 {
		t.Fatal("recovered invalid hint")
	}
	walk()
	if len(m.watches) != 4 {
		t.Fatal(m.state)
	}
}
func TestPausedScanOutlivesRestart(t *testing.T) {
	m, dir := testRoot(t)
	policy := testPolicy(dir)
	r := &policy.Roots[0]
	r.OnDemand = true
	r.Path = ""
	r.WatchDirectories = append(r.WatchDirectories, config.WatchDirectory{Prefix: ".", Path: dir})
	factory := func() (eventSource, error) { return &fakeSource{stream: make(chan sourceEvent, 4)}, nil }
	opened, err := openMonitor(*r, policy, m.store, factory)
	if err != nil {
		t.Fatal(err)
	}
	defer opened.closeMounts()
	st := store.MonitorState{RootID: "root", Revision: opened.state.Revision, State: "stopped", GapCode: "scan_budget", ScanPaused: true, ReconciliationPending: true}
	if _, err = m.store.SaveMonitorBatch(context.Background(), st, nil, nil, policy); err != nil {
		t.Fatal(err)
	}
	c, err := newController(&policy, m.store, factory)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	waitFor(t, func() bool { x, _ := c.Status("root"); return x.WatchCount == 1 && x.RecoveryRequired && x.ScanPaused })
	end := c.Foreground()
	if c.pressure.Load() != 1 {
		t.Fatal("no pressure")
	}
	end()
	c.Resume("root")
	waitFor(t, func() bool {
		x, _ := c.Status("root")
		return x.State == "watching" && !x.ScanPaused && !x.RecoveryRequired && x.FirstWatchMS > 0 && x.VerifiedMS > 0
	})
}
func TestPressureYieldsRegistration(t *testing.T) {
	m, _ := testRoot(t)
	c := &Controller{}
	m.pressure = &c.pressure
	m.startWalk(&m.registration, ".")
	if m.interval() >= 100*time.Millisecond {
		t.Fatal("idle registration slow")
	}
	end := c.Foreground()
	if m.interval() != 100*time.Millisecond {
		t.Fatal("foreground not protected")
	}
	end()
}

func TestLongOpenWritersDoNotThrottleIdleRegistration(t *testing.T) {
	m, dir := testRoot(t)
	m.startWalk(&m.registration, ".")
	idle := m.interval()
	for _, name := range []string{"one.db-wal", "two.db-shm", "three", "four"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("open"), 0600); err != nil {
			t.Fatal(err)
		}
		m.enqueue(name, writeEvent, false)
		if m.interval() <= idle || m.state.YieldReason != "events" {
			t.Fatal("pending probe lost priority")
		}
		m.probe(name, m.pending[name], time.Now())
		if !m.pending[name].waiting {
			t.Fatal("write should stay open")
		}
	}
	if m.interval() <= idle {
		t.Fatal("unflushed changes lost priority")
	}
	clear(m.changes)
	if m.interval() != idle || len(m.pending) != 4 {
		t.Fatal("waiting for close throttled registration")
	}
	m.enqueue("one.db-wal", writeEvent, false)
	if m.interval() <= idle || m.pending["one.db-wal"].waiting {
		t.Fatal("later write did not resume probing")
	}
	m.enqueue("two.db-shm", closeEvent, false)
	if m.pending["two.db-shm"].waiting || !m.pending["two.db-shm"].writeClosed {
		t.Fatal("lost close event")
	}
}
