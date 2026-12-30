package monitor

import (
	"context"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/a01lu01/nas-file-manager-server/internal/config"
	"github.com/a01lu01/nas-file-manager-server/internal/files"
	"github.com/a01lu01/nas-file-manager-server/internal/store"
)

type fakeSource struct {
	stream   chan sourceEvent
	sequence int
	once     sync.Once
	metrics  sourceMetrics
}

func (s *fakeSource) Add(files.File) (int, error) { s.sequence++; return s.sequence, nil }
func (s *fakeSource) Remove(int)                  {}
func (s *fakeSource) Events() <-chan sourceEvent  { return s.stream }
func (s *fakeSource) Metrics() sourceMetrics      { return s.metrics }
func (s *fakeSource) Close() error                { s.once.Do(func() { close(s.stream) }); return nil }

func testPolicy(directory string) config.FileMonitoring {
	return config.FileMonitoring{Roots: []config.MonitorRoot{{RootID: "root", Path: directory}}, MaxDirectories: 32, MaxPending: 32, MaxCandidates: 100, ScanEntryBudget: 100, QuietSeconds: 1}
}

func testRoot(t *testing.T) (*rootMonitor, string) {
	t.Helper()
	directory := t.TempDir()
	root, err := files.Open(config.Root{ID: "root", Backend: "delegated_local", Path: directory})
	if err != nil {
		t.Fatal(err)
	}
	db, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { root.Close(); db.Close() })
	return newRootMonitor(root, &fakeSource{stream: make(chan sourceEvent, 64)}, testPolicy(directory), db), directory
}

func waitFor(t *testing.T, condition func() bool) {
	t.Helper()
	deadline := time.Now().Add(6 * time.Second)
	for time.Now().Before(deadline) {
		if condition() {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("monitor condition timed out")
}

func TestObservationRequiresFurtherVerificationAndKeepsPausedWrites(t *testing.T) {
	m, directory := testRoot(t)
	for _, name := range []string{"video.mp4", "video.mp4.uploading"} {
		os.WriteFile(filepath.Join(directory, name), []byte("part"), 0600)
		m.enqueue(name, writeEvent, false)
		entry := m.pending[name]
		m.probe(name, entry, time.Now().Add(time.Millisecond))
		if name == "video.mp4" && (m.pending[name] == nil || !m.pending[name].waiting) {
			t.Fatal("a paused writer kept polling")
		}
		m.enqueue(name, closeEvent, false)
		entry = m.pending[name]
		start := time.Now()
		m.probe(name, entry, start)
		if name == "video.mp4" {
			m.probe(name, entry, start.Add(2*time.Second))
		}
	}
	for _, item := range m.changes {
		if item.Path == "video.mp4" && item.State != "awaiting_verification" {
			t.Fatal(item)
		}
		if item.Path == "video.mp4.uploading" && (item.State != "writing" || item.ErrorCode != "temporary_name") {
			t.Fatal(item)
		}
		if item.State == "ready" || item.State == "completed" {
			t.Fatal("metadata promoted an upload", item)
		}
	}
}

func TestRenameKeepsObjectIdentityAndPrivateNamesAreIgnored(t *testing.T) {
	m, directory := testRoot(t)
	os.WriteFile(filepath.Join(directory, "first.mp4"), []byte("x"), 0600)
	m.enqueue("first.mp4", closeEvent, false)
	m.probe("first.mp4", m.pending["first.mp4"], time.Now())
	var old string
	for id := range m.changes {
		old = id
	}
	os.Rename(filepath.Join(directory, "first.mp4"), filepath.Join(directory, "renamed.mp4"))
	m.enqueue("renamed.mp4", moveEvent, false)
	m.probe("renamed.mp4", m.pending["renamed.mp4"], time.Now())
	if len(m.changes) != 1 || m.changes[old].Path != "renamed.mp4" {
		t.Fatal(m.changes)
	}
	for _, name := range []string{"../outside", ".nfm-upload-test/content.mp4", ".nfm-internal/file", "folder/.nfm-internal/file"} {
		if observablePath(name) {
			t.Fatal("private path observed", name)
		}
	}
}

func TestRegistrationTraversesDirectoriesWithoutHistoricalFileCandidates(t *testing.T) {
	m, directory := testRoot(t)
	os.Mkdir(filepath.Join(directory, "nested"), 0700)
	os.Mkdir(filepath.Join(directory, ".nfm-upload-private"), 0700)
	os.WriteFile(filepath.Join(directory, "old.mp4"), []byte("history"), 0600)
	os.WriteFile(filepath.Join(directory, "nested/old.mp4"), []byte("history"), 0600)
	os.Symlink(t.TempDir(), filepath.Join(directory, "link"))
	m.registration.add(".", 32)
	for m.registration.active() {
		m.registration.step(m, false, 32)
	}
	if len(m.watches) != 2 || len(m.pending) != 0 || len(m.changes) != 0 {
		t.Fatal(len(m.watches), len(m.pending))
	}
}

func TestOverflowAndPendingBudgetsRemainBounded(t *testing.T) {
	m, _ := testRoot(t)
	m.policy.MaxPending = 2
	for _, name := range []string{"a", "b", "c", "d"} {
		m.enqueue(name, writeEvent, false)
	}
	if len(m.pending) != 2 || !m.state.ReconciliationPending {
		t.Fatal(len(m.pending), m.state)
	}
	m.handle(sourceEvent{Kind: overflowEvent, Dropped: 5})
	m.source.(*fakeSource).metrics.KernelOverflows = 5
	m.updateMetrics()
	if m.state.OverflowCount != 5 || !m.scanner.active() {
		t.Fatal(m.state)
	}
	for i, name := range []string{"a", "b", "c"} {
		m.change(store.MonitorCandidate{ID: name, Path: name, ObservedMS: int64(i)})
	}
	if len(m.changes) > 2 {
		t.Fatal("unbounded buffered observations")
	}
}

type countingFS struct {
	files.FileSystem
	stats atomic.Int64
}

func (f *countingFS) Lstat(name string) (os.FileInfo, error) {
	f.stats.Add(1)
	return f.FileSystem.Lstat(name)
}

func TestIdleMonitoringDoesNotStatFiles(t *testing.T) {
	m, _ := testRoot(t)
	counter := &countingFS{FileSystem: m.root.FS}
	m.root.FS = counter
	m.registration.add(".", 32)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { m.run(ctx); close(done) }()
	defer func() { cancel(); <-done }()
	waitFor(t, func() bool { m.snapshotMu.RLock(); defer m.snapshotMu.RUnlock(); return m.snapshot.State == "watching" })
	before := counter.stats.Load()
	time.Sleep(350 * time.Millisecond)
	if counter.stats.Load() != before {
		t.Fatal("idle filesystem polling")
	}
}

func TestReconciliationPausesAndResumesWithoutRestartingItsIterator(t *testing.T) {
	m, directory := testRoot(t)
	m.policy.ScanEntryBudget = 2
	for _, name := range []string{"a.mp4", "b.mp4", "c.mp4", "d.mp4"} {
		os.WriteFile(filepath.Join(directory, name), []byte("x"), 0600)
	}
	m.registration.add(".", 32)
	m.gap("restart_gap", true)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { m.run(ctx); close(done) }()
	defer func() { cancel(); <-done }()
	for range 3 {
		waitFor(t, func() bool {
			m.snapshotMu.RLock()
			defer m.snapshotMu.RUnlock()
			return m.snapshot.ScanPaused || !m.snapshot.ReconciliationPending
		})
		m.resume <- struct{}{}
		time.Sleep(250 * time.Millisecond)
	}
	waitFor(t, func() bool {
		m.snapshotMu.RLock()
		defer m.snapshotMu.RUnlock()
		return !m.snapshot.ReconciliationPending
	})
	if state := func() store.MonitorState { m.snapshotMu.RLock(); defer m.snapshotMu.RUnlock(); return m.snapshot }(); state.ScannedEntries != 4 {
		t.Fatal(state)
	}
}

func TestRestartRecordsGapAndReconcilesConfiguredRoot(t *testing.T) {
	directory := t.TempDir()
	db, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	policy := testPolicy(directory)
	factory := func() (eventSource, error) { return &fakeSource{stream: make(chan sourceEvent, 32)}, nil }
	first, err := newController(&policy, db, factory)
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, func() bool { s, _ := first.Status("root"); return s.State == "watching" })
	first.Close()
	os.WriteFile(filepath.Join(directory, "during-stop.mp4"), []byte("x"), 0600)
	second, err := newController(&policy, db, factory)
	if err != nil {
		t.Fatal(err)
	}
	defer second.Close()
	waitFor(t, func() bool { s, _ := second.Status("root"); return s.State == "watching" && s.ScannedEntries == 1 })
	state, _ := second.Status("root")
	if state.GapCount < 1 {
		t.Fatal(state)
	}
}

func TestRemovedOldPathCannotReplaceANewerRenameObservation(t *testing.T) {
	m, directory := testRoot(t)
	os.WriteFile(filepath.Join(directory, "old.mp4"), []byte("x"), 0600)
	m.enqueue("old.mp4", closeEvent, false)
	m.probe("old.mp4", m.pending["old.mp4"], time.Now())
	m.flush()
	os.Rename(filepath.Join(directory, "old.mp4"), filepath.Join(directory, "new.mp4"))
	m.enqueue("new.mp4", moveEvent, false)
	m.probe("new.mp4", m.pending["new.mp4"], time.Now())
	m.queueRemoval("old.mp4", false)
	m.processRemoved()
	for _, item := range m.changes {
		if item.Path != "new.mp4" || item.State == "missing" {
			t.Fatal(item)
		}
	}
}

func TestMissingProbesAndDirectoryTraversalRespectTheirBudgets(t *testing.T) {
	m, directory := testRoot(t)
	m.policy.MaxPending = 2
	for _, name := range []string{"one", "two", "three", "four"} {
		m.enqueue(name, closeEvent, false)
		m.probe(name, m.pending[name], time.Now())
	}
	if len(m.removed) != 2 || !m.state.ReconciliationPending {
		t.Fatal(m.removed, m.state)
	}
	m.policy.MaxDirectories = 2
	os.MkdirAll(filepath.Join(directory, "a/b/c"), 0700)
	m.scanner = directoryWalk{}
	m.scanner.add(".", 2)
	for m.scanner.active() {
		m.scanner.step(m, true, 32)
	}
	if len(m.scanner.visited) != 2 || !m.hardGap {
		t.Fatal(len(m.scanner.visited), m.state)
	}
}

func TestCurrentObservationChecksObjectAndVersion(t *testing.T) {
	m, directory := testRoot(t)
	name := filepath.Join(directory, "version.mp4")
	os.WriteFile(name, []byte("old"), 0600)
	m.enqueue("version.mp4", closeEvent, false)
	m.probe("version.mp4", m.pending["version.mp4"], time.Now())
	controller := &Controller{roots: map[string]*rootMonitor{"root": m}}
	var item store.MonitorCandidate
	for _, value := range m.changes {
		item = value
	}
	current, err := controller.Current(item)
	if err != nil || current.Identity != item.Identity || current.Version != item.Version {
		t.Fatal("current observation did not match")
	}
	previous, _ := os.Stat(name)
	os.WriteFile(filepath.Join(directory, "replacement"), []byte("new"), 0600)
	os.Chtimes(filepath.Join(directory, "replacement"), previous.ModTime(), previous.ModTime())
	os.Rename(filepath.Join(directory, "replacement"), name)
	current, err = controller.Current(item)
	if err != nil || current.Identity == item.Identity {
		t.Fatal("same length and timestamp concealed a replaced object")
	}
}

func TestBufferedObservationsApplyBackpressureWithoutCreatingANewGap(t *testing.T) {
	m, directory := testRoot(t)
	m.policy.MaxPending = 1
	m.changes["existing"] = store.MonitorCandidate{ID: "existing"}
	os.WriteFile(filepath.Join(directory, "next.mp4"), []byte("x"), 0600)
	m.enqueue("next.mp4", closeEvent, false)
	m.probe("next.mp4", m.pending["next.mp4"], time.Now())
	if m.pending["next.mp4"] == nil || m.state.DroppedCount != 0 || m.state.ReconciliationPending {
		t.Fatal(m.pending, m.state)
	}
	delete(m.changes, "existing")
	m.probe("next.mp4", m.pending["next.mp4"], time.Now().Add(2*time.Second))
	if len(m.pending) != 0 || len(m.changes) != 1 {
		t.Fatal(m.pending, m.changes)
	}
}

func TestMetadataAfterClosePreservesVerificationAndActiveWritersStayWaiting(t *testing.T) {
	m, directory := testRoot(t)
	os.WriteFile(filepath.Join(directory, "video.mp4"), []byte("x"), 0600)
	start := time.Now()
	m.enqueue("video.mp4", writeEvent, false)
	m.probe("video.mp4", m.pending["video.mp4"], start)
	m.enqueue("video.mp4", metadataEvent, false)
	m.probe("video.mp4", m.pending["video.mp4"], start.Add(2*time.Second))
	if !m.pending["video.mp4"].waiting {
		t.Fatal("metadata ended an active writer")
	}
	m.enqueue("video.mp4", closeEvent, false)
	m.enqueue("video.mp4", metadataEvent, false)
	m.probe("video.mp4", m.pending["video.mp4"], start.Add(3*time.Second))
	for _, item := range m.changes {
		if item.State != "awaiting_verification" {
			t.Fatal("metadata erased close", item)
		}
	}
}

func TestManagedRootWatchTracksNestedFilesWithoutPrefixingDot(t *testing.T) {
	m, dir := testRoot(t)
	m.mounts = []*watchMount{{prefix: ".", root: m.root}}
	m.root, m.onDemand = nil, true
	if err := os.Mkdir(filepath.Join(dir, "课程"), 0700); err != nil {
		t.Fatal(err)
	}
	name := "课程/video.mp4"
	if err := os.WriteFile(filepath.Join(dir, name), []byte("data"), 0600); err != nil {
		t.Fatal(err)
	}
	if root, rel := m.mountFor(name); root == nil || rel != name {
		t.Fatal(rel)
	}
	m.enqueue(name, closeEvent, false)
	now := time.Now()
	m.probe(name, m.pending[name], now)
	m.probe(name, m.pending[name], now.Add(2*time.Second))
	if len(m.changes) == 0 {
		t.Fatal("missing observation")
	}
	for _, item := range m.changes {
		if item.Path != name || item.State != "awaiting_verification" {
			t.Fatal(item)
		}
	}
	m.mounts[0].disabled.Store(true)
	if root, _ := m.mountFor(name); root != nil {
		t.Fatal("inactive mount still resolved")
	}
}

func TestIgnoreSynologyMetadata(t *testing.T) {
	for _, name := range []string{"a/@eaDir/test.mov", "#recycle/a", "foo/#RECYCLE", "@eadir"} {
		if observablePath(name) {
			t.Fatal(name)
		}
	}
	if !observablePath("a/@eaDir2/movie.mp4") {
		t.Fatal("regular folder")
	}
}
