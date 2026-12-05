package monitor

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestAppUploadPromotionRequiresClosureAndMatchingVersion(t *testing.T) {
	for _, tc := range []struct {
		name          string
		earlyRename   bool
		closeSeen     bool
		probeTemp     bool
		writeAgain    bool
		gap           bool
		versionChange bool
		target        string
		want          bool
	}{
		{name: "rapid close and rename", earlyRename: true, closeSeen: true, target: "lesson.mp4", want: true},
		{name: "after temporary probe", closeSeen: true, probeTemp: true, target: "lesson.mp4", want: true},
		{name: "rename without close", target: "lesson.mp4"},
		{name: "write after close", closeSeen: true, writeAgain: true, target: "lesson.mp4"},
		{name: "events lost after close", closeSeen: true, gap: true, target: "lesson.mp4"},
		{name: "different final name", closeSeen: true, target: "other.mp4"},
		{name: "version changed after rename", closeSeen: true, versionChange: true, target: "lesson.mp4"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m, directory := testRoot(t)
			m.uploadOutputs = map[string]bool{".": true}
			m.uploadClosures = make(map[string]uploadClosure)
			m.watches[1] = watchedDirectory{name: ".", identity: "test-directory"}
			const temp = "lesson.mp4.uploading"
			write := func(name, body string) {
				t.Helper()
				if err := os.WriteFile(filepath.Join(directory, name), []byte(body), 0600); err != nil {
					t.Fatal(err)
				}
			}
			rename := func() {
				t.Helper()
				if err := os.Rename(filepath.Join(directory, temp), filepath.Join(directory, tc.target)); err != nil {
					t.Fatal(err)
				}
			}
			event := func(kind eventKind, name string, cookie uint32) {
				m.handle(sourceEvent{Watch: 1, Name: name, Kind: kind, Cookie: cookie, When: time.Now()})
			}
			write(temp, "first")
			if tc.earlyRename {
				rename()
			}
			if tc.closeSeen {
				event(closeEvent, temp, 0)
			}
			if tc.probeTemp {
				m.probe(temp, m.pending[temp], time.Now())
				if m.pending[temp] != nil {
					t.Fatal("fixture should finish the temporary-file probe")
				}
			}
			if tc.writeAgain {
				write(temp, "resumed write")
				event(writeEvent, temp, 0)
			}
			if tc.gap {
				event(overflowEvent, "", 0)
				// Even if coverage recovers, the previous write proof is invalid.
				m.state.ReconciliationPending = false
			}
			if !tc.earlyRename {
				rename()
			}
			event(removeEvent|moveFromEvent, temp, 21)
			event(moveEvent, tc.target, 21)
			if tc.versionChange {
				write(tc.target, "a different version")
			}
			entry := m.pending[tc.target]
			if entry == nil {
				t.Fatal("no final-path observation")
			}
			now := time.Now()
			m.probe(tc.target, entry, now)
			m.probe(tc.target, entry, now.Add(2*time.Second))
			info, err := m.stat(tc.target)
			if err != nil {
				t.Fatal(err)
			}
			id := CandidateID(m.state.RootID, m.state.Revision, info.Identity)
			item := m.changes[id]
			if item.State != "awaiting_verification" || item.Signal != "moved" || item.WriteClosed != tc.want {
				t.Fatalf("wrong promotion evidence: %+v", item)
			}
		})
	}
}
