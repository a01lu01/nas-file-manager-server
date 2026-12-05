package store

import (
	"context"
	"errors"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/a01lu01/nas-file-manager-server/internal/config"
	"github.com/a01lu01/nas-file-manager-server/internal/media"
)

type videoFixture struct {
	db       *Store
	state    MonitorState
	policy   config.FileMonitoring
	item     MonitorCandidate
	asset    VideoAsset
	sequence uint64
}

func newVideoFixture(t *testing.T) *videoFixture {
	t.Helper()
	db, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	ctx := context.Background()
	f := &videoFixture{db: db, state: MonitorState{RootID: "root", Revision: "local-root", RunID: "run"}, policy: config.FileMonitoring{MaxCandidates: 10, MaxChanges: 10, ChangeRetentionDays: 7}}
	f.item = MonitorCandidate{ID: "candidate", RootID: "root", Revision: "local-root", Identity: "local-object", Version: "local-version", Path: "parent/one.mov", State: "awaiting_verification", SizeBytes: 20, ModifiedMS: 10, ObservedMS: time.Now().UnixMilli()}
	if _, err = db.SaveMonitorBatch(ctx, f.state, []MonitorCandidate{f.item}, nil, f.policy); err != nil {
		t.Fatal(err)
	}
	inspection := MonitorInspection{LocalVersion: f.item.Version, ReadVersion: "read-version", Revision: media.InspectionRevision, CheckedMS: time.Now().UnixMilli(), Result: media.Result{Status: "header_recognized", Kind: "video", MediaType: "video/quicktime"}}
	if err = db.SaveMonitorInspection(ctx, f.item, inspection); err != nil {
		t.Fatal(err)
	}
	f.asset = VideoAsset{RootID: f.item.RootID, RootRevision: f.item.Revision, ParentIdentity: "parent-id", Name: "one.mov", Path: f.item.Path, Identity: f.item.Identity, Version: f.item.Version,
		ReadRevision: "read-root", ReadParentIdentity: "read-parent", ReadIdentity: "read-object", ReadVersion: "read-version", SizeBytes: 20, ModifiedMS: 10, MediaType: "video/quicktime", HeaderCheckedMS: inspection.CheckedMS}
	f.item.ReadVersion = f.asset.ReadVersion
	return f
}

func (f *videoFixture) register(t *testing.T) Video {
	t.Helper()
	v, created, err := f.db.RegisterVideo(context.Background(), "owner", f.item, f.asset)
	if err != nil || !created || v.ID == "" || v.CurrentAssetID == "" || v.PublishedAssetID != "" {
		t.Fatal(v, created, err)
	}
	return v
}

func (f *videoFixture) change(t *testing.T, change MonitorChange) {
	t.Helper()
	change.ID, change.RunID = ID(), f.state.RunID
	f.sequence++
	change.RunSequence = f.sequence
	change.RootID, change.Revision = f.state.RootID, f.state.Revision
	if change.ObservedMS == 0 {
		change.ObservedMS = time.Now().Add(time.Second).UnixMilli()
	}
	if _, err := f.db.SaveMonitorBatch(context.Background(), f.state, nil, []MonitorChange{change}, f.policy); err != nil {
		t.Fatal(err)
	}
}

func TestVideoRegistrationIsConcurrentScopedAndIndependentOfCreator(t *testing.T) {
	f := newVideoFixture(t)
	var workers sync.WaitGroup
	ids := make(chan string, 12)
	errorsFound := make(chan error, 12)
	for range 12 {
		workers.Go(func() {
			v, _, err := f.db.RegisterVideo(context.Background(), ID(), f.item, f.asset)
			if err != nil {
				errorsFound <- err
				return
			}
			ids <- v.ID
		})
	}
	workers.Wait()
	close(ids)
	close(errorsFound)
	for err := range errorsFound {
		t.Fatal(err)
	}
	known := ""
	for id := range ids {
		if known != "" && known != id {
			t.Fatal("duplicate videos for one object version")
		}
		known = id
	}
	var count int
	f.db.db.QueryRow("SELECT count(*) FROM videos").Scan(&count)
	if count != 1 {
		t.Fatal(count)
	}
	if _, err := f.db.GetVideo(context.Background(), "other", known); !errors.Is(err, ErrNotFound) {
		t.Fatal(err)
	}
	asset := f.asset
	asset.ReadRevision = "remapped-root"
	if _, _, err := f.db.RegisterVideo(context.Background(), "owner", f.item, asset); !errors.Is(err, ErrConflict) {
		t.Fatal(err)
	}
	if _, err := f.db.VideoForObject(context.Background(), "root", "other", f.asset.Identity, f.asset.Version); !errors.Is(err, ErrNotFound) {
		t.Fatal(err)
	}
}

func TestVideoLocationSurvivesExpiredHistoryObservationsAndRestart(t *testing.T) {
	f := newVideoFixture(t)
	v := f.register(t)
	ctx := context.Background()
	old := time.Now().Add(-10 * 24 * time.Hour).UnixMilli()
	if _, err := f.db.db.Exec("UPDATE video_assets SET created_ms=?", old); err != nil {
		t.Fatal(err)
	}
	change := MonitorChange{Kind: "renamed", OldPath: "parent/one.mov", NewPath: "parent/two.mov", OldParentIdentity: "parent-id", NewParentIdentity: "parent-id", ObservedMS: time.Now().Add(-8 * 24 * time.Hour).UnixMilli()}
	f.change(t, change)
	page, err := f.db.ListMonitorChanges(ctx, "root", "local-root", 0, 10, f.policy)
	if err != nil || len(page.Changes) != 0 {
		t.Fatal(page, err)
	}
	loaded, err := f.db.GetVideo(ctx, "root", v.ID)
	if err != nil || loaded.ID != v.ID || loaded.CurrentAssetID != v.CurrentAssetID || loaded.Asset.Name != "two.mov" || loaded.Asset.State != "location_pending" {
		t.Fatal(loaded, err)
	}
	f.change(t, MonitorChange{Kind: "moved", OldPath: "parent/two.mov", NewPath: "next/three.mov", OldParentIdentity: "parent-id", NewParentIdentity: "next-id"})
	loaded, err = f.db.GetVideo(ctx, "root", v.ID)
	if err != nil || loaded.Asset.ParentIdentity != "next-id" || loaded.Asset.Name != "three.mov" {
		t.Fatal(loaded, err)
	}
	asset := loaded.Asset
	asset.Path = "next/three.mov"
	asset.ReadParentIdentity = "read-next"
	confirmed, err := f.db.ConfirmVideoLocation(ctx, loaded, asset, false)
	if err != nil || confirmed.Asset.Path != "next/three.mov" || confirmed.Asset.State != "tracked" {
		t.Fatal(confirmed, err)
	}
	if _, err = f.db.ConfirmVideoLocation(ctx, loaded, asset, false); !errors.Is(err, ErrConflict) {
		t.Fatal("stale location response committed", err)
	}
	f.policy.MaxCandidates = 1
	other := f.item
	other.ID = "new-candidate"
	other.Identity = "copy-object"
	other.Path = "copy.mov"
	other.ObservedMS = time.Now().Add(time.Second).UnixMilli()
	if _, err = f.db.SaveMonitorBatch(ctx, f.state, []MonitorCandidate{other}, nil, f.policy); err != nil {
		t.Fatal(err)
	}
	if _, err = f.db.GetMonitorCandidate(ctx, "root", "local-root", f.item.ID); !errors.Is(err, ErrNotFound) {
		t.Fatal(err)
	}
	var database string
	if err = f.db.db.QueryRow("SELECT file FROM pragma_database_list WHERE name='main'").Scan(&database); err != nil {
		t.Fatal(err)
	}
	instance := f.db.InstanceID
	if err = f.db.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(filepath.Dir(database))
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	after, err := reopened.GetVideo(ctx, "root", v.ID)
	if err != nil || after.ID != v.ID || after.CurrentAssetID != v.CurrentAssetID || after.Asset.Path != "next/three.mov" || reopened.InstanceID != instance {
		t.Fatal(after, err)
	}
}

func TestVideoGapsDeletionReplacementAndRevisionSafety(t *testing.T) {
	f := newVideoFixture(t)
	v := f.register(t)
	ctx := context.Background()
	f.change(t, MonitorChange{Kind: "gap", Reason: "restart_gap"})
	gap, err := f.db.GetVideo(ctx, "root", v.ID)
	if err != nil || gap.Asset.State != "needs_verification" {
		t.Fatal(gap, err)
	}
	f.change(t, MonitorChange{Kind: "renamed", OldPath: "parent/one.mov", NewPath: "parent/two.mov", OldParentIdentity: "parent-id", NewParentIdentity: "parent-id"})
	unchanged, _ := f.db.GetVideo(ctx, "root", v.ID)
	if unchanged.Asset.Name != "one.mov" {
		t.Fatal("gap used an uncertain rename chain")
	}
	asset := gap.Asset
	asset.Name = "two.mov"
	asset.Path = "parent/two.mov"
	checked, err := f.db.ConfirmVideoLocation(ctx, gap, asset, true)
	if err != nil || checked.ID != v.ID || checked.Asset.State != "tracked" {
		t.Fatal(checked, err)
	}
	replacement := checked.Asset
	replacement.Identity = "new-object"
	if _, err = f.db.ConfirmVideoLocation(ctx, checked, replacement, true); !errors.Is(err, ErrConflict) {
		t.Fatal("replacement inherited video identity", err)
	}
	f.change(t, MonitorChange{Kind: "removed", OldPath: "parent/two.mov", OldParentIdentity: "parent-id"})
	missing, _ := f.db.GetVideo(ctx, "root", v.ID)
	if missing.Asset.State != "missing" {
		t.Fatal(missing)
	}
	f.change(t, MonitorChange{Kind: "renamed", OldPath: "parent/two.mov", NewPath: "parent/new.mov", OldParentIdentity: "parent-id", NewParentIdentity: "parent-id"})
	missing, _ = f.db.GetVideo(ctx, "root", v.ID)
	if missing.Asset.Name != "two.mov" || missing.Asset.State != "missing" {
		t.Fatal("deleted binding followed a reused name", missing)
	}
}

func TestVideoChangeIsAtomicAndDuplicateSignalsAreHarmless(t *testing.T) {
	f := newVideoFixture(t)
	v := f.register(t)
	ctx := context.Background()
	change := MonitorChange{ID: "move", RootID: "root", Revision: "local-root", RunID: "run", Kind: "renamed", OldPath: "parent/one.mov", NewPath: "parent/two.mov", OldParentIdentity: "parent-id", NewParentIdentity: "parent-id", ObservedMS: time.Now().Add(time.Second).UnixMilli()}
	if _, err := f.db.db.Exec(`CREATE TRIGGER fail_video_location BEFORE UPDATE OF name ON video_assets BEGIN SELECT RAISE(FAIL,'test failure'); END`); err != nil {
		t.Fatal(err)
	}
	if _, err := f.db.SaveMonitorBatch(ctx, f.state, nil, []MonitorChange{change}, f.policy); err == nil {
		t.Fatal("fault was not applied")
	}
	before, _ := f.db.GetVideo(ctx, "root", v.ID)
	page, err := f.db.ListMonitorChanges(ctx, "root", "local-root", 0, 10, f.policy)
	if err != nil || before.MappingRevision != v.MappingRevision || len(page.Changes) != 0 {
		t.Fatal(before, page, err)
	}
	if _, err = f.db.db.Exec("DROP TRIGGER fail_video_location"); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if _, err = f.db.SaveMonitorBatch(ctx, f.state, nil, []MonitorChange{change}, f.policy); err != nil {
			t.Fatal(err)
		}
	}
	after, _ := f.db.GetVideo(ctx, "root", v.ID)
	if after.MappingRevision != v.MappingRevision+1 {
		t.Fatal("duplicate change reapplied", after)
	}
}

func TestVideoRegistrationWindowsAndLateForeignMovesKeepTheSource(t *testing.T) {
	f := newVideoFixture(t)
	v := f.register(t)
	f.change(t, MonitorChange{Kind: "gap", Reason: "registration_window"})
	after, err := f.db.GetVideo(context.Background(), "root", v.ID)
	if err != nil || after.Asset.State != "tracked" || after.MappingRevision != v.MappingRevision {
		t.Fatal(after, err)
	}
	f.change(t, MonitorChange{Kind: "renamed", OldPath: "parent/one.mov", NewPath: "parent/other.mov", OldParentIdentity: "parent-id", NewParentIdentity: "parent-id", DestinationIdentity: "other-object", DestinationVersion: "other-version"})
	after, err = f.db.GetVideo(context.Background(), "root", v.ID)
	if err != nil || after.Asset.Name != "one.mov" || after.MappingRevision != v.MappingRevision {
		t.Fatal("late foreign movement changed the registered source", after, err)
	}
	updated := f.item
	updated.Version = "new-version"
	updated.ObservedMS = time.Now().Add(time.Second).UnixMilli()
	if _, err = f.db.SaveMonitorBatch(context.Background(), f.state, []MonitorCandidate{updated}, nil, f.policy); err != nil {
		t.Fatal(err)
	}
	after, err = f.db.GetVideo(context.Background(), "root", v.ID)
	if err != nil || after.Asset.State != "needs_verification" || after.Asset.Version != v.Asset.Version {
		t.Fatal("changed version inherited a registered source", after, err)
	}
}

func TestVideoCursorRejectsOldMovesAfterTheirHistoryWasPruned(t *testing.T) {
	f := newVideoFixture(t)
	video := f.register(t)
	ctx := context.Background()
	old := time.Now().Add(-10 * 24 * time.Hour).UnixMilli()
	if _, err := f.db.db.Exec("UPDATE video_assets SET created_ms=?", old); err != nil {
		t.Fatal(err)
	}
	first := MonitorChange{ID: "first", RootID: "root", Revision: "local-root", RunID: "run", RunSequence: 1, Kind: "renamed", OldPath: "parent/one.mov", NewPath: "parent/two.mov", OldParentIdentity: "parent-id", NewParentIdentity: "parent-id", ObservedMS: time.Now().Add(-8 * 24 * time.Hour).UnixMilli()}
	if _, err := f.db.SaveMonitorBatch(ctx, f.state, nil, []MonitorChange{first}, f.policy); err != nil {
		t.Fatal(err)
	}
	second := first
	second.ID = "second"
	second.RunSequence = 2
	second.OldPath, second.NewPath = first.NewPath, first.OldPath
	second.ObservedMS = time.Now().UnixMilli()
	if _, err := f.db.SaveMonitorBatch(ctx, f.state, nil, []MonitorChange{second}, f.policy); err != nil {
		t.Fatal(err)
	}
	before, _ := f.db.GetVideo(ctx, "root", video.ID)
	if _, err := f.db.SaveMonitorBatch(ctx, f.state, nil, []MonitorChange{first}, f.policy); err != nil {
		t.Fatal(err)
	}
	after, err := f.db.GetVideo(ctx, "root", video.ID)
	if err != nil || after.Asset.Name != "one.mov" || after.MappingRevision != before.MappingRevision {
		t.Fatal("pruned history replay changed mapping", before, after, err)
	}
}

func TestSchemaSixUpgradePreservesInspectionAndServiceIdentity(t *testing.T) {
	f := newVideoFixture(t)
	var database string
	if err := f.db.db.QueryRow("SELECT file FROM pragma_database_list WHERE name='main'").Scan(&database); err != nil {
		t.Fatal(err)
	}
	instance := f.db.InstanceID
	if _, err := f.db.db.Exec("DROP TABLE video_assets; DROP TABLE videos; PRAGMA user_version=6;"); err != nil {
		t.Fatal(err)
	}
	if err := f.db.Close(); err != nil {
		t.Fatal(err)
	}
	db, err := Open(filepath.Dir(database))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	item, err := db.GetMonitorCandidate(context.Background(), f.item.RootID, f.item.Revision, f.item.ID)
	if err != nil || item.Inspection == nil || db.InstanceID != instance {
		t.Fatal(item, err)
	}
	item.ReadVersion = f.asset.ReadVersion
	if _, created, err := db.RegisterVideo(context.Background(), "owner", item, f.asset); err != nil || !created {
		t.Fatal(created, err)
	}
	var schema int
	if err := db.db.QueryRow("PRAGMA user_version").Scan(&schema); err != nil || schema != schemaVersion {
		t.Fatal(schema, err)
	}
}
