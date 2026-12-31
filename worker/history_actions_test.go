package main

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
)

func TestHistoryChangesAreLocalAndSnapshotScoped(t *testing.T) {
	c := consoleFixture(t)
	b := c.work.board
	token := loginUI(t, c, "")
	send := func(action string, a activity, status int) {
		data, _ := json.Marshal(historyEdit{action, []historyRef{{a.Key, a.Ended, a.Reviewed}}})
		callUI(t, c, "POST", "/api/history", token, string(data), status)
	}
	callUI(t, c, "POST", "/api/history", "", "{}", 401)
	add := func(attempt string) activity {
		_, tr := testTrace(b, "active.json")
		tr.start(strings.Repeat("1", 32), attempt, "encoding", 5, profileReference{})
		tr.complete(runResult{}, fault("disk_full"))
		return b.snapshot(5).History[0]
	}
	a := add("old")
	send("review", a, 200)
	s := loadBoard(b.root, "test").snapshot(5)
	if s.Summary.Attention != 0 || s.Summary.Completed != 1 || s.History[0].Reason != "disk_full" || s.History[0].Readback || s.History[0].Reviewed == 0 {
		t.Fatal(s)
	}
	send("delete", a, 409)
	send("undo", s.History[0], 200)
	other := add("new")
	send("delete", a, 200)
	b.flush()
	if h := loadBoard(b.root, "test").history; len(h) != 1 || h[0].Key != other.Key {
		t.Fatal(h)
	}
	_, tr := testTrace(b, "active-2.json")
	tr.start(other.ID, "new", other.Kind, 5, profileReference{})
	send("delete", other, 409)
	tr.complete(runResult{}, fault("disk_full"))
	l := sampleLease()
	l.Check.ID = other.ID
	l.AttemptID = "new"
	if err := writeState(b.root, "active-2.json", activeCheck{Task: l}); err != nil {
		t.Fatal(err)
	}
	send("delete", b.snapshot(5).History[0], 409)
}
func TestHistoryWriteFailureRetainsEntries(t *testing.T) {
	w, _ := testWork(t, sampleLease())
	b := loadBoard(w.root, "node")
	_, tr := testTrace(b, "active.json")
	tr.startLease(sampleLease())
	tr.complete(runResult{}, fault("failed"))
	a := b.history[0]
	if err := w.root.Mkdir(historyFile, 0700); err != nil {
		t.Fatal(err)
	}
	if b.applyEdit(historyEdit{"delete", []historyRef{{a.Key, a.Ended, 0}}}) == nil || len(b.history) != 1 {
		t.Fatal("history lost")
	}
}

func TestHistoryProtectsConfiguredWorkDisk(t *testing.T) {
	w := testNodeWork(t, "managed")
	disk, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer disk.Close()
	b := w.board
	b.checkpoints = disk
	l := sampleLease()
	if err := writeState(disk, "active-2.json", activeCheck{Task: l}); err != nil {
		t.Fatal(err)
	}
	_, tr := testTrace(b, "active-2.json")
	tr.startLease(l)
	tr.complete(runResult{}, fault("timeout"))
	row := b.snapshot(1).History[0]
	if !row.Protected {
		t.Fatal("other disk checkpoint not protected")
	}
	if e := b.applyEdit(historyEdit{Action: "delete", Rows: []historyRef{{Key: row.Key, Ended: row.Ended}}}); codeOf(e) != "history_changed" {
		t.Fatal(e)
	}
}
