package store

import (
	"context"
	"testing"
	"time"

	"github.com/a01lu01/nas-file-manager-server/internal/config"
)

func TestChangeHistoryIsAtomicIdempotentAndRootScoped(t *testing.T) {
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ctx := context.Background()
	policy := config.FileMonitoring{MaxCandidates: 10, MaxChanges: 10, ChangeRetentionDays: 7}
	state := MonitorState{RootID: "root", Revision: "revision", RunID: "run"}
	now := time.Now().UnixMilli()
	change := MonitorChange{ID: "one", RootID: "root", Revision: "revision", RunID: "run", Kind: "renamed", OldPath: "old", NewPath: "new", ObservedMS: now}
	item := MonitorCandidate{ID: "file", RootID: "root", Revision: "revision", Path: "old", ObservedMS: now}
	if _, err = s.SaveMonitorBatch(ctx, state, []MonitorCandidate{item}, nil, policy); err != nil {
		t.Fatal(err)
	}
	if _, err = s.db.Exec(`CREATE TRIGGER fail_history BEFORE INSERT ON monitor_changes BEGIN SELECT RAISE(ABORT,'injected'); END`); err != nil {
		t.Fatal(err)
	}
	item.Path = "new"
	if _, err = s.SaveMonitorBatch(ctx, state, []MonitorCandidate{item}, []MonitorChange{change}, policy); err == nil {
		t.Fatal("expected injected failure")
	}
	items, err := s.ListMonitorCandidates(ctx, "root", "revision", 0, "", 10)
	if err != nil || len(items) != 1 || items[0].Path != "old" {
		t.Fatal(items, err)
	}
	s.db.Exec(`DROP TRIGGER fail_history`)
	for range 2 {
		if _, err = s.SaveMonitorBatch(ctx, state, []MonitorCandidate{item}, []MonitorChange{change}, policy); err != nil {
			t.Fatal(err)
		}
	}
	page, err := s.ListMonitorChanges(ctx, "root", "revision", 0, 10, policy)
	if err != nil || len(page.Changes) != 1 || page.Changes[0].OldPath != "old" || page.Changes[0].Sequence < 1 {
		t.Fatal(page, err)
	}
	for _, scope := range [][2]string{{"other", "revision"}, {"root", "old-revision"}} {
		page, err = s.ListMonitorChanges(ctx, scope[0], scope[1], 0, 10, policy)
		if err != nil || len(page.Changes) != 0 {
			t.Fatal(scope, page, err)
		}
	}
}

func TestChangeHistoryRetentionAndPagination(t *testing.T) {
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ctx := context.Background()
	policy := config.FileMonitoring{MaxCandidates: 10, MaxChanges: 2, ChangeRetentionDays: 7}
	state := MonitorState{RootID: "root", Revision: "revision", RunID: "run"}
	var changes []MonitorChange
	for index, name := range []string{"expired", "one", "two", "three"} {
		stamp := time.Now().UnixMilli() + int64(index)
		if index == 0 {
			stamp = time.Now().Add(-8 * 24 * time.Hour).UnixMilli()
		}
		changes = append(changes, MonitorChange{ID: name, RootID: "root", Revision: "revision", RunID: "run", Kind: "created", NewPath: name, ObservedMS: stamp})
	}
	if _, err = s.SaveMonitorBatch(ctx, state, nil, changes, policy); err != nil {
		t.Fatal(err)
	}
	page, err := s.ListMonitorChanges(ctx, "root", "revision", 0, 1, policy)
	if err != nil || len(page.Changes) != 1 || page.Changes[0].NewPath != "three" || page.Removed != 2 {
		t.Fatal(page, err)
	}
	page, err = s.ListMonitorChanges(ctx, "root", "revision", page.Changes[0].Sequence, 10, policy)
	if err != nil || len(page.Changes) != 1 || page.Changes[0].NewPath != "two" {
		t.Fatal(page, err)
	}
}

func TestSchemaFiveUpgradePreservesMonitoringAndInstance(t *testing.T) {
	directory := t.TempDir()
	s, err := Open(directory)
	if err != nil {
		t.Fatal(err)
	}
	instance := s.InstanceID
	ctx := context.Background()
	state := MonitorState{RootID: "root", Revision: "revision", RunID: "run", OverflowCount: 216}
	policy := config.FileMonitoring{MaxCandidates: 10, MaxChanges: 10, ChangeRetentionDays: 7}
	if _, err = s.SaveMonitorBatch(ctx, state, nil, nil, policy); err != nil {
		t.Fatal(err)
	}
	_, err = s.db.Exec(`DROP TABLE monitor_changes; PRAGMA user_version=5`)
	if err != nil {
		t.Fatal(err)
	}
	s.Close()
	s, err = Open(directory)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if s.InstanceID != instance {
		t.Fatal("instance changed")
	}
	loaded, err := s.LoadMonitorState(ctx, "root")
	if err != nil || loaded.OverflowCount != 216 {
		t.Fatal(loaded, err)
	}
	var schema int
	if err = s.db.QueryRow(`PRAGMA user_version`).Scan(&schema); err != nil || schema != schemaVersion {
		t.Fatal(schema, err)
	}
	page, err := s.ListMonitorChanges(ctx, "root", "revision", 0, 10, policy)
	if err != nil || len(page.Changes) != 0 {
		t.Fatal(page, err)
	}
}

func TestChangeFiltersUseStoredPathsAndEvents(t *testing.T) {
	db, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx := t.Context()
	policy := config.FileMonitoring{MaxCandidates: 10, MaxChanges: 10, ChangeRetentionDays: 7}
	state := MonitorState{RootID: "root", Revision: "revision", RunID: "run"}
	now := time.Now().UnixMilli()
	changes := []MonitorChange{
		{ID: "one", RootID: state.RootID, Revision: state.Revision, RunID: state.RunID, Kind: "renamed", OldPath: "course/中文%_old.mov", NewPath: "course/new.mov", ObservedMS: now},
		{ID: "two", RootID: state.RootID, Revision: state.Revision, RunID: state.RunID, Kind: "created", NewPath: "course-other/other.mov", ObservedMS: now},
	}
	if _, err := db.SaveMonitorBatch(ctx, state, nil, changes, policy); err != nil {
		t.Fatal(err)
	}
	filter := RecordFilter{Query: "中文%_", Directory: "course", State: "renamed", FromMS: now - 1, UntilMS: now + 1}
	page, err := db.FilterMonitorChanges(ctx, state.RootID, state.Revision, 0, 10, policy, filter)
	if err != nil || len(page.Changes) != 1 || page.Changes[0].ID != "one" {
		t.Fatal(page, err)
	}
	filter.State = "created"
	page, err = db.FilterMonitorChanges(ctx, state.RootID, state.Revision, 0, 10, policy, filter)
	if err != nil || len(page.Changes) != 0 {
		t.Fatal(page, err)
	}
}
