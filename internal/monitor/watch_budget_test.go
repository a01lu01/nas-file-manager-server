package monitor

import (
	"context"
	"fmt"
	"github.com/a01lu01/nas-file-manager-server/internal/files"
	"os"
	"path/filepath"
	"sync/atomic"
	"syscall"
	"testing"
)

type refusedRegistration struct {
	*fakeSource
	err error
}

func (s refusedRegistration) Add(files.File) (int, error) { return -1, s.err }

func TestRegistrationBatchesSkipOldFilesAndReleaseWork(t *testing.T) {
	m, dir := testRoot(t)
	m.policy.MaxDirectories = 16384
	m.total = new(atomic.Int64)
	for i := 0; i < 70; i++ {
		path := filepath.Join(dir, fmt.Sprint(i))
		if err := os.Mkdir(path, 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(path, "sample.mp4"), []byte("x"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	m.startWalk(&m.registration, ".")
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	m.registerBatch(ctx)
	if len(m.watches) != 0 {
		t.Fatal("registered on cancellation")
	}
	m.source.(*fakeSource).metrics.Depth = 4
	m.registerBatch(t.Context())
	if len(m.watches) != 1 || len(m.registration.queue) > 32 {
		t.Fatal("event backlog did not preempt registration")
	}
	m.source.(*fakeSource).metrics.Depth = 0
	m.registrationSteps = 3
	m.registerBatch(t.Context())
	if len(m.watches) > 3 || !m.registration.active() {
		t.Fatal("unbounded first batch")
	}
	m.registrationSteps = 32
	for i := 0; i < 300 && m.registration.active(); i++ {
		m.registerBatch(t.Context())
	}
	m.publish()
	if m.state.State != "watching" || m.total.Load() != 71 || m.registration.visited != nil || len(m.pending) > 0 || m.scanEntries != 0 {
		t.Fatal(m.state)
	}
	c := Controller{roots: map[string]*rootMonitor{"root": m}}
	identity := m.watches[2].identity
	name, ok := c.Directory("root", m.state.Revision, identity)
	if !ok || name == "." {
		t.Fatal("directory index missing")
	}
	m.removeWatches(name)
	if _, ok = c.Directory("root", m.state.Revision, identity); ok || m.total.Load() != 70 {
		t.Fatal("stale watch")
	}
}

func TestLimitsDistinguishedReservationsReleased(t *testing.T) {
	for _, tc := range []struct {
		reason   string
		occupied int64
		err      error
	}{
		{"watch_total_limit", 1, nil}, {"watch_system_limit", 0, syscall.ENOSPC}, {"watch_denied", 0, os.ErrPermission},
	} {
		t.Run(tc.reason, func(t *testing.T) {
			m, _ := testRoot(t)
			m.total = new(atomic.Int64)
			m.total.Store(tc.occupied)
			m.policy.MaxTotalDirectories = 1
			if tc.err != nil {
				m.source = refusedRegistration{m.source.(*fakeSource), tc.err}
			}
			m.startWalk(&m.registration, ".")
			m.registerBatch(t.Context())
			m.state.GapCode = "registration_window"
			m.publish()
			if m.total.Load() != tc.occupied || m.state.State != "degraded" || m.state.GapCode != tc.reason {
				t.Fatal(m.total.Load(), m.state)
			}
		})
	}
}

func TestPermissionGapAndTransientStoreError(t *testing.T) {
	m, _ := testRoot(t)
	m.directoryGap(&os.PathError{Op: "open", Err: syscall.EACCES})
	m.publish()
	m.state.ErrorCode = "storage_failure"
	m.flush()
	persisted, err := m.store.LoadMonitorState(t.Context(), m.state.RootID)
	if err != nil || persisted.GapCode != "watch_denied" || persisted.ErrorCode != "" || m.state.ErrorCode != "" {
		t.Fatal(persisted, err)
	}
	m.state.ErrorCode = "root_changed"
	m.flush()
	if m.state.ErrorCode != "root_changed" {
		t.Fatal(m.state)
	}
}
