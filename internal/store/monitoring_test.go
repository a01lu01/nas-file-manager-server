package store

import (
	"context"
	"github.com/a01lu01/nas-file-manager-server/internal/config"
	"testing"
)

func TestMonitorRecordsAreScopedBoundedAndPersisted(t *testing.T) {
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ctx := context.Background()
	state := MonitorState{RootID: "root", Revision: "revision", State: "watching", RunID: "run"}
	items := []MonitorCandidate{
		{ID: "a", RootID: "root", Revision: "revision", Path: "a.mp4", ObservedMS: 1, State: "writing"},
		{ID: "b", RootID: "root", Revision: "revision", Path: "b.mp4", ObservedMS: 2, State: "awaiting_verification"},
		{ID: "c", RootID: "root", Revision: "revision", Path: "c.mp4", ObservedMS: 3, State: "writing"},
	}
	policy := config.FileMonitoring{MaxCandidates: 2, MaxChanges: 10, ChangeRetentionDays: 7}
	dropped, err := s.SaveMonitorBatch(ctx, state, items, nil, policy)
	if err != nil || dropped != 1 {
		t.Fatal(dropped, err)
	}
	page, err := s.ListMonitorCandidates(ctx, "root", "revision", 0, "", 1)
	if err != nil || len(page) != 1 || page[0].ID != "c" {
		t.Fatal(page, err)
	}
	page, err = s.ListMonitorCandidates(ctx, "root", "revision", page[0].ObservedMS, page[0].ID, 10)
	if err != nil || len(page) != 1 || page[0].ID != "b" {
		t.Fatal(page, err)
	}
	if page, err = s.ListMonitorCandidates(ctx, "other", "revision", 0, "", 10); err != nil || len(page) != 0 {
		t.Fatal(page, err)
	}
	if page, err = s.ListMonitorCandidates(ctx, "root", "old-revision", 0, "", 10); err != nil || len(page) != 0 {
		t.Fatal(page, err)
	}
	loaded, err := s.LoadMonitorState(ctx, "root")
	if err != nil || loaded.DroppedCount != 1 || !loaded.ReconciliationPending {
		t.Fatal(loaded, err)
	}
	foreign := items[0]
	foreign.RootID = "other"
	if _, err = s.SaveMonitorBatch(ctx, state, []MonitorCandidate{foreign}, nil, policy); err == nil {
		t.Fatal("cross-root observation accepted")
	}
}

func TestConfirmedPublicationRequiresExactObjectAndVersion(t *testing.T) {
	s := newEventStore(t, 10)
	ctx := context.Background()
	u := registeredEventUpload(t, s, "owner")
	if err := s.SaveUpload(ctx, u); err != nil {
		t.Fatal(err)
	}
	owner, err := s.ConfirmedPublication(ctx, u.RootID, u.RootRevision, u.Identity, u.FinalVersion)
	if err != nil || owner != u.Owner {
		t.Fatal(owner, err)
	}
	for _, values := range [][4]string{{"other", u.RootRevision, u.Identity, u.FinalVersion}, {u.RootID, u.RootRevision, "replaced", u.FinalVersion}, {u.RootID, u.RootRevision, u.Identity, "modified"}} {
		if owner, err = s.ConfirmedPublication(ctx, values[0], values[1], values[2], values[3]); err != nil || owner != "" {
			t.Fatal(owner, err)
		}
	}
}
