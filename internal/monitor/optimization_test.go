package monitor

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/a01lu01/nas-file-manager-server/internal/config"
	"github.com/a01lu01/nas-file-manager-server/internal/files"
	"github.com/a01lu01/nas-file-manager-server/internal/store"
)

func onDemandPolicy(dir string, maxDirs int) config.FileMonitoring {
	return config.FileMonitoring{
		Roots: []config.MonitorRoot{{
			RootID:           "root",
			OnDemand:         true,
			WatchDirectories: []config.WatchDirectory{{Prefix: ".", Path: dir}},
		}},
		MaxDirectories:      maxDirs,
		MaxTotalDirectories: maxDirs * 2,
		MaxPending:          1024,
		MaxCandidates:       1024,
		ScanEntryBudget:     1024,
		QuietSeconds:        1,
	}
}

func runWalk(ctx context.Context, m *rootMonitor) {
	for m.registration.active() || len(m.seed) > 0 {
		m.registerBatch(ctx)
	}
	m.publish()
}

func TestWarmIndexV2SkipsReadDirOnUnchangedDirectories(t *testing.T) {
	dir := t.TempDir()
	for i := 0; i < 10; i++ {
		sub := filepath.Join(dir, fmt.Sprintf("grp-%02d", i))
		if err := os.MkdirAll(filepath.Join(sub, "leaf"), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(sub, "clip.mp4"), []byte("v"), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	db, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	policy := onDemandPolicy(dir, 1024)
	factory := func() (eventSource, error) { return &fakeSource{stream: make(chan sourceEvent, 64)}, nil }

	c1, err := newController(&policy, db, factory)
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, func() bool { st, ok := c1.Status("root"); return ok && st.State == "watching" && st.WatchCount == 21 })
	c1.Close()
	if c1.roots["root"].registration.readCalls == 0 {
		t.Fatal("expected initial cold walk to read directories")
	}

	c2, err := newController(&policy, db, factory)
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, func() bool {
		st, ok := c2.Status("root")
		return ok && st.State == "watching" && st.WatchCount == 21 && st.Restored == 21
	})
	c2.Close()
	if got := c2.roots["root"].registration.readCalls; got != 0 {
		t.Fatalf("expected 0 ReadDir/Getdents calls on unchanged warm restart, got %d", got)
	}
}

func TestWarmIndexV2ReconcilesOnlyChangedAndDeletedDirectories(t *testing.T) {
	dir := t.TempDir()
	for i := 0; i < 8; i++ {
		sub := filepath.Join(dir, fmt.Sprintf("bucket-%02d", i))
		if err := os.MkdirAll(filepath.Join(sub, "inner"), 0o700); err != nil {
			t.Fatal(err)
		}
	}

	db, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	policy := onDemandPolicy(dir, 1024)
	factory := func() (eventSource, error) { return &fakeSource{stream: make(chan sourceEvent, 64)}, nil }

	c1, err := newController(&policy, db, factory)
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, func() bool { st, ok := c1.Status("root"); return ok && st.State == "watching" && st.WatchCount == 17 })
	c1.Close()
	coldReads := c1.roots["root"].registration.readCalls

	// Offline mutation: add a subdirectory in bucket-00/inner, delete bucket-01/inner.
	if err := os.Mkdir(filepath.Join(dir, "bucket-00/inner/brand-new"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(dir, "bucket-01/inner")); err != nil {
		t.Fatal(err)
	}

	c2, err := newController(&policy, db, factory)
	if err != nil {
		t.Fatal(err)
	}
	// 17 original - 1 deleted + 1 added = 17 live watches
	waitFor(t, func() bool {
		st, ok := c2.Status("root")
		return ok && st.State == "watching" && st.WatchCount == 17
	})
	c2.Close()

	warmReads := c2.roots["root"].registration.readCalls
	if warmReads == 0 || warmReads >= coldReads/2 {
		t.Fatalf("expected partial scan only for changed paths: warmReads=%d coldReads=%d", warmReads, coldReads)
	}
	watched := map[string]bool{}
	for _, w := range c2.roots["root"].watches {
		watched[w.name] = true
	}
	if !watched["bucket-00/inner/brand-new"] {
		t.Fatal("missing newly created offline subdirectory")
	}
	if watched["bucket-01/inner"] {
		t.Fatal("deleted offline subdirectory should not remain watched")
	}
}

func TestV1CompatibilityAndCorruptV2Fallback(t *testing.T) {
	ctx := t.Context()
	m, dir := testRoot(t)
	m.mounts = []*watchMount{{prefix: ".", root: m.root}}
	m.root = nil
	m.onDemand = true
	for _, sub := range []string{"alpha", "beta"} {
		if err := os.Mkdir(filepath.Join(dir, sub), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	m.startWalk(&m.registration, ".")
	runWalk(ctx, m)
	m.saveIndex(ctx, true)

	// Migrate stored checkpoint manually back to v1 key without v2.
	v2Raw, err := m.store.ReadMetadata(ctx, watchIndexPrefix+"root")
	if err != nil || v2Raw == "" {
		t.Fatal(err)
	}
	oldV1, _ := m.store.ReadMetadata(ctx, legacyWatchIndexPrefix+"root")
	if ok, err := m.store.WriteMetadata(ctx, legacyWatchIndexPrefix+"root", oldV1, v2Raw); err != nil || !ok {
		t.Fatal(err)
	}
	if ok, err := m.store.WriteMetadata(ctx, watchIndexPrefix+"root", v2Raw, ""); err != nil || !ok {
		t.Fatal(err)
	}

	// Add an unindexed directory while stopped; v1 fallback must trigger full walk and rewrite v2.
	if err := os.Mkdir(filepath.Join(dir, "gamma"), 0o700); err != nil {
		t.Fatal(err)
	}
	m.removeWatches(".")
	m.restoreIndex(ctx)
	if !m.seedNeedsWalk || len(m.seed) != 3 {
		t.Fatalf("expected v1 fallback full-walk seed=3, got needsWalk=%v len=%d", m.seedNeedsWalk, len(m.seed))
	}
	m.startWalk(&m.registration, ".")
	runWalk(ctx, m)
	if len(m.watches) != 4 {
		t.Fatalf("expected 4 watches after v1 fallback, got %d", len(m.watches))
	}
	m.saveIndex(ctx, true)
	upgraded, err := m.store.ReadMetadata(ctx, watchIndexPrefix+"root")
	if err != nil || upgraded == "" {
		t.Fatalf("expected upgraded v2 index, err=%v", err)
	}

	// Corrupt v2 payload must fall back cleanly without crashing or keeping partial seed.
	if ok, err := m.store.WriteMetadata(ctx, watchIndexPrefix+"root", upgraded, "{bad-json"); err != nil || !ok {
		t.Fatal(err)
	}
	m.removeWatches(".")
	m.restoreIndex(ctx)
	if len(m.seed) != 0 {
		t.Fatalf("expected corrupt v2 index to be ignored, got %d entries", len(m.seed))
	}
	m.startWalk(&m.registration, ".")
	runWalk(ctx, m)
	if len(m.watches) != 4 {
		t.Fatalf("expected 4 watches after corrupt v2 fallback, got %d", len(m.watches))
	}
}

func TestShallowAndHotDirectoryRestoreOrder(t *testing.T) {
	ctx := t.Context()
	m, dir := testRoot(t)
	m.mounts = []*watchMount{{prefix: ".", root: m.root}}
	m.root = nil
	m.onDemand = true
	m.policy.MaxDirectories = 128

	paths := []string{
		"a-top/b-mid/c-cold",
		"z-top/y-mid/x-hot",
		"m-top/n-mid",
	}
	for _, p := range paths {
		if err := os.MkdirAll(filepath.Join(dir, p), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	coldTime := time.Now().Add(-48 * time.Hour)
	hotTime := time.Now().Add(-1 * time.Minute)
	if err := os.Chtimes(filepath.Join(dir, "a-top/b-mid/c-cold"), coldTime, coldTime); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(filepath.Join(dir, "z-top/y-mid/x-hot"), hotTime, hotTime); err != nil {
		t.Fatal(err)
	}

	m.startWalk(&m.registration, ".")
	runWalk(ctx, m)
	m.saveIndex(ctx, true)

	raw, err := m.store.ReadMetadata(ctx, watchIndexPrefix+"root")
	if err != nil {
		t.Fatal(err)
	}
	var idx checkpoint
	if err := json.Unmarshal([]byte(raw), &idx); err != nil {
		t.Fatal(err)
	}

	pos := map[string]int{}
	for i, e := range idx.Entries {
		pos[e.Name] = i
	}
	if pos["."] != 0 {
		t.Fatalf("expected '.' first, got index %d", pos["."])
	}
	// depth <= 2 must precede all depth > 2 entries
	for _, shallow := range []string{"a-top", "m-top", "z-top", "a-top/b-mid", "m-top/n-mid", "z-top/y-mid"} {
		for _, deep := range []string{"a-top/b-mid/c-cold", "z-top/y-mid/x-hot"} {
			if pos[shallow] >= pos[deep] {
				t.Fatalf("expected shallow %s (%d) before deep %s (%d)", shallow, pos[shallow], deep, pos[deep])
			}
		}
	}
	// Hot deep directory must precede cold deep directory even though 'z-top' > 'a-top'
	if pos["z-top/y-mid/x-hot"] >= pos["a-top/b-mid/c-cold"] {
		t.Fatalf("expected hot deep dir before cold deep dir, got %v", pos)
	}
}

func TestDirectoryFilteringSymlinkAndSpecialFolders(t *testing.T) {
	ctx := t.Context()
	m, dir := testRoot(t)
	m.policy.MaxDirectories = 64

	outside := t.TempDir()
	for _, d := range []string{"valid", "valid/sub", "@eaDir", "#recycle", files.InternalDirectory} {
		if err := os.MkdirAll(filepath.Join(dir, d), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	for i := 0; i < 40; i++ {
		if err := os.WriteFile(filepath.Join(dir, "valid", fmt.Sprintf("img-%02d.jpg", i)), []byte("img"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(outside, filepath.Join(dir, "valid/escape-link")); err != nil {
		t.Fatal(err)
	}

	m.startWalk(&m.registration, ".")
	runWalk(ctx, m)
	if len(m.watches) != 3 {
		t.Fatalf("expected exactly 3 watched dirs (., valid, valid/sub), got %d", len(m.watches))
	}
	for _, w := range m.watches {
		if w.name != "." && w.name != "valid" && w.name != "valid/sub" {
			t.Fatalf("unexpected directory watched: %s", w.name)
		}
	}
}

func TestScaleComparison10kDirs50kFiles(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping 10000-directory scale test in -short mode")
	}
	dir := t.TempDir()
	const (
		topCount   = 10
		level2     = 10
		level3     = 10
		level4     = 9 // 10 + 100 + 1000 + 9000 = 10110 subdirectories (+ root = 10111 dirs), max depth up to 6 below
		filesPerL3 = 50
	)
	createdDirs := 0
	var sampleTarget string
	for a := 0; a < topCount; a++ {
		p1 := filepath.Join(dir, fmt.Sprintf("t%02d", a))
		if err := os.Mkdir(p1, 0o700); err != nil {
			t.Fatal(err)
		}
		createdDirs++
		for b := 0; b < level2; b++ {
			p2 := filepath.Join(p1, fmt.Sprintf("b%02d", b))
			if err := os.Mkdir(p2, 0o700); err != nil {
				t.Fatal(err)
			}
			createdDirs++
			for c := 0; c < level3; c++ {
				p3 := filepath.Join(p2, fmt.Sprintf("c%02d", c))
				if err := os.Mkdir(p3, 0o700); err != nil {
					t.Fatal(err)
				}
				createdDirs++
				for f := 0; f < filesPerL3; f++ {
					if err := os.WriteFile(filepath.Join(p3, fmt.Sprintf("f%02d.bin", f)), nil, 0o600); err != nil {
						t.Fatal(err)
					}
				}
				for d := 0; d < level4; d++ {
					p4 := filepath.Join(p3, fmt.Sprintf("d%02d", d))
					if err := os.Mkdir(p4, 0o700); err != nil {
						t.Fatal(err)
					}
					createdDirs++
				}
				if a == 0 && b == 0 && c == 0 {
					// Add depth-5 and depth-6 branch for depth verification.
					p5 := filepath.Join(p3, "d00", "d5")
					p6 := filepath.Join(p5, "d6")
					if err := os.MkdirAll(p6, 0o700); err != nil {
						t.Fatal(err)
					}
					createdDirs += 2
					sampleTarget = p6
				}
			}
		}
	}
	totalDirs := createdDirs + 1 // including root "."

	db, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	policy := onDemandPolicy(dir, 20000)
	factory := func() (eventSource, error) { return &fakeSource{stream: make(chan sourceEvent, 256)}, nil }

	coldStart := time.Now()
	c1, err := newController(&policy, db, factory)
	if err != nil {
		t.Fatal(err)
	}
	waitForLong(t, 45*time.Second, func() bool {
		st, ok := c1.Status("root")
		return ok && st.State == "watching" && st.WatchCount == totalDirs
	})
	coldElapsed := time.Since(coldStart)
	c1.Close()
	coldReads := c1.roots["root"].registration.readCalls

	// Mutate ~1% of top/mid branches (100 subdirs added under t00/b00..b09/c00..c09)
	for b := 0; b < level2; b++ {
		for c := 0; c < level3; c++ {
			added := filepath.Join(dir, "t00", fmt.Sprintf("b%02d", b), fmt.Sprintf("c%02d", c), "offline-added")
			if err := os.Mkdir(added, 0o700); err != nil {
				t.Fatal(err)
			}
		}
	}
	_ = sampleTarget
	expectedAfter := totalDirs + level2*level3

	warmStart := time.Now()
	c2, err := newController(&policy, db, factory)
	if err != nil {
		t.Fatal(err)
	}
	waitForLong(t, 45*time.Second, func() bool {
		st, ok := c2.Status("root")
		return ok && st.State == "watching" && st.WatchCount == expectedAfter
	})
	warmElapsed := time.Since(warmStart)
	c2.Close()
	warmReads := c2.roots["root"].registration.readCalls

	reduction := float64(coldReads-warmReads) * 100 / float64(coldReads)
	t.Logf("scale dirs=%d files=50000 cold=%v (reads=%d) warm_1pct=%v (reads=%d) read_reduction=%.2f%%",
		totalDirs, coldElapsed, coldReads, warmElapsed, warmReads, reduction)
	if reduction < 90.0 {
		t.Fatalf("expected >= 90%% read reduction on 1%% warm restart, got %.2f%% (cold=%d, warm=%d)", reduction, coldReads, warmReads)
	}
}

func waitForLong(t *testing.T, timeout time.Duration, condition func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if condition() {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("monitor condition timed out")
}
