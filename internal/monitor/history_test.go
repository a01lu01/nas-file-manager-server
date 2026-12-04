package monitor

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestHistoryRetainsRapidRenamesAndDeduplicatesSourceEvents(t *testing.T) {
	m, _ := testRoot(t)
	parent := watchedDirectory{name: ".", identity: "parent"}
	now := time.Now()
	for index, names := range [][2]string{{"a.mov", "b.mov"}, {"b.mov", "c.mov"}} {
		cookie := uint32(index + 1)
		from := sourceEvent{Kind: removeEvent | moveFromEvent, Cookie: cookie, Sequence: uint64(index*2 + 1), When: now}
		to := sourceEvent{Kind: moveEvent, Cookie: cookie, Sequence: uint64(index*2 + 2), When: now}
		m.observeHistory(from, parent, names[0])
		m.observeHistory(to, parent, names[1])
		m.observeHistory(to, parent, names[1])
	}
	if len(m.history) != 2 || m.history[0].OldPath != "a.mov" || m.history[0].NewPath != "b.mov" || m.history[1].NewPath != "c.mov" {
		t.Fatal(m.history)
	}
}

func TestHistoryMovesDirectoriesAndExpiresUnpairedChanges(t *testing.T) {
	m, _ := testRoot(t)
	now := time.Now()
	first := watchedDirectory{name: "first", identity: "parent-one"}
	second := watchedDirectory{name: "second", identity: "parent-two"}
	m.observeHistory(sourceEvent{Kind: moveFromEvent | removeEvent | directoryEvent, Cookie: 1, When: now}, first, "first/folder")
	m.observeHistory(sourceEvent{Kind: moveEvent | directoryEvent, Cookie: 1, When: now.Add(time.Millisecond)}, second, "second/folder")
	if m.history[0].Kind != "moved" || !m.history[0].Directory || m.history[0].OldParentIdentity != first.identity || m.history[0].NewParentIdentity != second.identity {
		t.Fatal(m.history)
	}
	m.observeHistory(sourceEvent{Kind: moveFromEvent | removeEvent, Cookie: 2, When: now}, first, "first/outside")
	m.expireMoves(now.Add(movePairLifetime + time.Second))
	last := m.history[len(m.history)-1]
	if last.Kind != "path_changed" || last.Reason != "unpaired_move" || last.NewPath != "" {
		t.Fatal(last)
	}
}

func TestHistoryNeverPairsAcrossAReportedGap(t *testing.T) {
	m, _ := testRoot(t)
	m.watches[1] = watchedDirectory{name: ".", identity: "parent"}
	m.handle(sourceEvent{Watch: 1, Name: "old", Kind: removeEvent | moveFromEvent, Cookie: 1, Epoch: 1, Sequence: 1})
	m.handle(sourceEvent{Kind: overflowEvent, HistoryLost: true, Epoch: 2})
	m.handle(sourceEvent{Watch: 1, Name: "new", Kind: moveEvent, Cookie: 1, Epoch: 2, Sequence: 2})
	for _, change := range m.history {
		if change.Kind == "renamed" {
			t.Fatal("invented a rename through a gap", m.history)
		}
	}
	if len(m.history) != 2 || m.history[0].Kind != "gap" || m.history[1].Reason != "unpaired_move" {
		t.Fatal(m.history)
	}
}

func TestDirectoryRemovalClosesWalkersAndScopesReconciliation(t *testing.T) {
	m, directory := testRoot(t)
	os.Mkdir(filepath.Join(directory, "folder"), 0700)
	os.WriteFile(filepath.Join(directory, "folder/one"), []byte("x"), 0600)
	m.registration.add("folder", 32)
	m.registration.step(m, false, 1)
	if m.registration.file == nil {
		t.Fatal("walk did not open")
	}
	m.watches[99] = watchedDirectory{name: ".", identity: "parent"}
	m.handle(sourceEvent{Watch: 99, Name: "folder", Kind: removeEvent | moveFromEvent | directoryEvent, Cookie: 1})
	if m.registration.file != nil || m.registration.active() {
		t.Fatal("moved subtree retained its directory handle")
	}
	m.gapAt("event_overflow", "folder", true)
	if len(m.scanner.queue) != 1 || m.scanner.queue[0] != "folder" {
		t.Fatal(m.scanner.queue)
	}
	for range 100 {
		m.gapAt("event_overflow", "folder", true)
	}
	if len(m.rescans) != 1 || !m.rescans["folder"] {
		t.Fatal(m.rescans)
	}
}

func TestHistoryRecordingStaysBounded(t *testing.T) {
	m, _ := testRoot(t)
	m.policy.MaxPending = 2
	for _, name := range []string{"one", "two", "three", "four"} {
		m.observeHistory(sourceEvent{Kind: createEvent}, watchedDirectory{name: ".", identity: "parent"}, name)
	}
	if len(m.history) != 2 || m.state.HistoryDroppedCount != 2 || !m.historyGapPending {
		t.Fatal(m.history, m.state)
	}
}

func TestControlGapReleasesUnknownWriterSignalsForReconciliation(t *testing.T) {
	m, directory := testRoot(t)
	os.WriteFile(filepath.Join(directory, "video.mp4"), []byte("x"), 0600)
	m.enqueue("video.mp4", writeEvent, false)
	m.probe("video.mp4", m.pending["video.mp4"], time.Now())
	if !m.pending["video.mp4"].waiting {
		t.Fatal("missing writer state")
	}
	m.handle(sourceEvent{Kind: overflowEvent, HistoryLost: true, Epoch: 2})
	if m.pending["video.mp4"].waiting || m.pending["video.mp4"].activeWriter {
		t.Fatal("lost close could stall reconciliation")
	}
	m.probe("video.mp4", m.pending["video.mp4"], time.Now().Add(2*time.Second))
	if m.pending["video.mp4"] != nil {
		t.Fatal("uncertain writer never settled for further verification")
	}
}

func TestCancelledScopeDoesNotLeaveReconciliationPending(t *testing.T) {
	m, _ := testRoot(t)
	m.gapAt("event_overflow", "gone", true)
	m.scanner.cancelScope("gone")
	m.finishReconciliation()
	if m.state.ReconciliationPending || m.state.GapCode != "" {
		t.Fatal(m.state)
	}
}
