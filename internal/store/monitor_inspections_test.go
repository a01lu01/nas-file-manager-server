package store

import (
	"context"
	"errors"
	"testing"

	"github.com/a01lu01/nas-file-manager-server/internal/config"
	"github.com/a01lu01/nas-file-manager-server/internal/media"
)

func TestMonitorInspectionPersistsAndTracksOnlyItsVersion(t *testing.T) {
	directory := t.TempDir()
	db, err := Open(directory)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { db.Close() }()
	ctx := context.Background()
	state := MonitorState{RootID: "root", Revision: "revision", RunID: "run"}
	policy := config.FileMonitoring{MaxCandidates: 10, MaxChanges: 10, ChangeRetentionDays: 7}
	item := MonitorCandidate{ID: "a", RootID: state.RootID, Revision: state.Revision, Path: "one.png", Identity: "object", Version: "local", SizeBytes: 100, ModifiedMS: 5, ObservedMS: 10, State: "awaiting_verification"}
	save := func() {
		t.Helper()
		if _, err := db.SaveMonitorBatch(ctx, state, []MonitorCandidate{item}, nil, policy); err != nil {
			t.Fatal(err)
		}
	}
	save()
	inspection := MonitorInspection{LocalVersion: "local", ReadVersion: "read", Revision: media.InspectionRevision, CheckedMS: 20, Result: media.Result{Status: "header_recognized", MediaType: "image/png", Width: 7, Height: 9}}
	if err := db.SaveMonitorInspection(ctx, item, inspection); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	db, err = Open(directory)
	if err != nil {
		t.Fatal(err)
	}
	loaded, err := db.GetMonitorCandidate(ctx, "root", "revision", "a")
	if err != nil || loaded.Inspection == nil || loaded.Inspection.Result.Width != 7 || loaded.ObservedMS != 10 {
		t.Fatal(loaded, err)
	}
	item.Path = "renamed.png"
	item.ObservedMS++
	save()
	loaded, _ = db.GetMonitorCandidate(ctx, "root", "revision", "a")
	if loaded.Inspection == nil {
		t.Fatal("unchanged content lost its inspection after rename")
	}
	stale := item
	item.Version = "new-local"
	save()
	loaded, _ = db.GetMonitorCandidate(ctx, "root", "revision", "a")
	if loaded.Inspection != nil {
		t.Fatal("new content inherited an inspection")
	}
	if err := db.SaveMonitorInspection(ctx, stale, inspection); !errors.Is(err, ErrConflict) {
		t.Fatal(err)
	}
	inspection.LocalVersion = item.Version
	if err := db.SaveMonitorInspection(ctx, item, inspection); err != nil {
		t.Fatal(err)
	}
	item.State = "writing"
	save()
	loaded, _ = db.GetMonitorCandidate(ctx, "root", "revision", "a")
	if loaded.Inspection != nil {
		t.Fatal("active writer retained an inspection")
	}
	if err := db.SaveMonitorInspection(ctx, item, inspection); !errors.Is(err, ErrConflict) {
		t.Fatal(err)
	}
	if _, err := db.GetMonitorCandidate(ctx, "other", "revision", "a"); !errors.Is(err, ErrNotFound) {
		t.Fatal(err)
	}
	if _, err := db.GetMonitorCandidate(ctx, "root", "old", "a"); !errors.Is(err, ErrNotFound) {
		t.Fatal(err)
	}
}
