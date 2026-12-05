package store

import (
	"context"
	"encoding/json"
	"errors"
	"path"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/a01lu01/nas-file-manager-server/internal/media"
)

func addVideoOutput(t *testing.T, f *videoFixture, name string) (MonitorCandidate, VideoAsset) {
	t.Helper()
	ctx := context.Background()
	item := f.item
	item.ID, item.Identity, item.Version, item.Path = ID(), ID(), ID(), name
	item.ObservedMS = time.Now().UnixMilli()
	output := f.asset
	output.Identity, output.Version, output.Path, output.Name = item.Identity, item.Version, name, path.Base(name)
	output.ReadIdentity, output.ReadVersion, output.MediaType = ID(), ID(), "video/mp4"
	item.ReadVersion = output.ReadVersion
	output.HeaderCheckedMS = time.Now().UnixMilli()
	if _, err := f.db.SaveMonitorBatch(ctx, f.state, []MonitorCandidate{item}, nil, f.policy); err != nil {
		t.Fatal(err)
	}
	inspection := MonitorInspection{LocalVersion: output.Version, ReadVersion: output.ReadVersion, Revision: media.InspectionRevision,
		CheckedMS: output.HeaderCheckedMS, Result: media.Result{Status: "header_recognized", Kind: "video", MediaType: output.MediaType}}
	if err := f.db.SaveMonitorInspection(ctx, item, inspection); err != nil {
		t.Fatal(err)
	}
	return item, output
}

func TestVideoReplacementKeepsPointersAndEvidenceAcrossRestart(t *testing.T) {
	f := newVideoFixture(t)
	ctx := context.Background()
	video := f.register(t)
	item, output := addVideoOutput(t, f, "output/成品.MP4")
	result, created, err := f.db.ProposeVideoReplacement(ctx, "manager", video, item, output)
	if err != nil || !created || result.State != VideoReplacementPending || result.SourceAssetID != video.CurrentAssetID || result.MappingRevision != video.MappingRevision || result.Output != output {
		t.Fatal(result, created, err)
	}
	repeated, created, err := f.db.ProposeVideoReplacement(ctx, "other manager", video, item, output)
	if err != nil || created || repeated != result {
		t.Fatal(repeated, created, err)
	}
	if _, _, err := f.db.RegisterVideo(ctx, "reader", item, output); !errors.Is(err, ErrVideoOutputInUse) {
		t.Fatal("pending output was registered independently", err)
	}
	if _, err := f.db.db.Exec("DELETE FROM monitor_candidates WHERE id=?", item.ID); err != nil {
		t.Fatal(err)
	}
	var filename string
	if err := f.db.db.QueryRow("SELECT file FROM pragma_database_list WHERE name='main'").Scan(&filename); err != nil {
		t.Fatal(err)
	}
	if err := f.db.Close(); err != nil {
		t.Fatal(err)
	}
	db, err := Open(filepath.Dir(filename))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	saved, err := db.LatestVideoReplacement(ctx, f.item.RootID, video.ID)
	if err != nil || saved != result {
		t.Fatal(saved, err)
	}
	if _, err := db.LatestVideoReplacement(ctx, "other", video.ID); !errors.Is(err, ErrNotFound) {
		t.Fatal("read across roots", err)
	}
	kept, err := db.KeepVideoVersion(ctx, "new manager", video, result.ID)
	if err != nil || kept.State != VideoReplacementKept || kept.ProposedBy != "manager" || kept.KeptBy != "new manager" || kept.DecidedMS < kept.CreatedMS {
		t.Fatal(kept, err)
	}
	repeated, err = db.KeepVideoVersion(ctx, "not the decision maker", video, result.ID)
	if err != nil || repeated != kept {
		t.Fatal(repeated, err)
	}
	current, err := db.GetVideo(ctx, f.item.RootID, video.ID)
	if err != nil || current != video {
		t.Fatal("proposing or keeping changed an asset or pointer", current, err)
	}
}

func TestVideoReplacementRevisionAndKeepProtectAgainstLateDecisions(t *testing.T) {
	f := newVideoFixture(t)
	ctx := context.Background()
	video := f.register(t)
	first, output := addVideoOutput(t, f, "one.mp4")
	second, other := addVideoOutput(t, f, "two.mp4")
	before, _, err := f.db.ProposeVideoReplacement(ctx, "manager", video, first, output)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := f.db.ProposeVideoReplacement(ctx, "manager", video, second, other); !errors.Is(err, ErrVideoPending) {
		t.Fatal(err)
	}
	f.change(t, MonitorChange{Kind: "renamed", OldPath: "parent/one.mov", NewPath: "parent/renamed.mov", OldParentIdentity: "parent-id", NewParentIdentity: "parent-id"})
	current, err := f.db.GetVideo(ctx, f.item.RootID, video.ID)
	if err != nil || current.MappingRevision <= video.MappingRevision {
		t.Fatal(current, err)
	}
	if _, err := f.db.KeepVideoVersion(ctx, "manager", video, before.ID); !errors.Is(err, ErrConflict) {
		t.Fatal(err)
	}
	if _, _, err := f.db.ProposeVideoReplacement(ctx, "manager", current, first, output); !errors.Is(err, ErrConflict) {
		t.Fatal(err)
	}
	if _, err := f.db.KeepVideoVersion(ctx, "manager", current, before.ID); err != nil {
		t.Fatal(err)
	}
	if _, _, err := f.db.ProposeVideoReplacement(ctx, "manager", current, first, output); !errors.Is(err, ErrVideoKept) {
		t.Fatal(err)
	}
	next, created, err := f.db.ProposeVideoReplacement(ctx, "manager", current, second, other)
	if err != nil || !created || next.ID == before.ID {
		t.Fatal(next, created, err)
	}
	if _, err := f.db.KeepVideoVersion(ctx, "manager", current, before.ID); !errors.Is(err, ErrConflict) {
		t.Fatal("stale keep affected a different candidate", err)
	}
	latest, err := f.db.LatestVideoReplacement(ctx, f.item.RootID, video.ID)
	if err != nil || latest != next {
		t.Fatal(latest, err)
	}
}

func TestVideoReplacementRequiresAnUnclaimedObjectInBothNamespaces(t *testing.T) {
	f := newVideoFixture(t)
	ctx := context.Background()
	video := f.register(t)
	item, output := addVideoOutput(t, f, "candidate.mp4")
	otherItem, otherOutput := addVideoOutput(t, f, "another-video.mp4")
	otherVideo, _, err := f.db.RegisterVideo(ctx, "other", otherItem, otherOutput)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := f.db.ProposeVideoReplacement(ctx, "manager", video, otherItem, otherOutput); !errors.Is(err, ErrVideoOutputInUse) {
		t.Fatal("already registered object", err)
	}
	alias := output
	alias.ReadIdentity = otherOutput.ReadIdentity
	if _, _, err := f.db.ProposeVideoReplacement(ctx, "manager", video, item, alias); !errors.Is(err, ErrVideoOutputInUse) {
		t.Fatal("NAS object reuse under a different local identity", err)
	}
	stale := output
	stale.ReadVersion = "superseded-version"
	if _, _, err := f.db.ProposeVideoReplacement(ctx, "manager", video, item, stale); !errors.Is(err, ErrConflict) {
		t.Fatal("incorrect read version", err)
	}
	var workers sync.WaitGroup
	results := make(chan error, 2)
	for _, source := range []Video{video, otherVideo} {
		workers.Go(func() {
			_, _, err := f.db.ProposeVideoReplacement(ctx, "manager", source, item, output)
			results <- err
		})
	}
	workers.Wait()
	close(results)
	var succeeded, refused int
	for err := range results {
		switch {
		case err == nil:
			succeeded++
		case errors.Is(err, ErrVideoOutputInUse):
			refused++
		default:
			t.Fatal(err)
		}
	}
	if succeeded != 1 || refused != 1 {
		t.Fatal(succeeded, refused)
	}
}

func TestSchemaSevenUpgradeRetainsRegisteredVideoAndInstance(t *testing.T) {
	f := newVideoFixture(t)
	ctx := context.Background()
	video := f.register(t)
	instance := f.db.InstanceID
	var filename string
	if err := f.db.db.QueryRow("SELECT file FROM pragma_database_list WHERE name='main'").Scan(&filename); err != nil {
		t.Fatal(err)
	}
	if _, err := f.db.db.Exec("DROP TABLE video_replacements; DROP INDEX video_asset_read_object; PRAGMA user_version=7"); err != nil {
		t.Fatal(err)
	}
	if err := f.db.Close(); err != nil {
		t.Fatal(err)
	}
	db, err := Open(filepath.Dir(filename))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	current, err := db.GetVideo(ctx, f.item.RootID, video.ID)
	if err != nil || current != video || instance != db.InstanceID {
		t.Fatal(current, err)
	}
	if _, err := db.LatestVideoReplacement(ctx, f.item.RootID, video.ID); !errors.Is(err, ErrNotFound) {
		t.Fatal(err)
	}
	var schema int
	if err := db.db.QueryRow("PRAGMA user_version").Scan(&schema); err != nil || schema != schemaVersion {
		t.Fatal(schema, err)
	}
}

func TestKeptCandidateReopensAfterSchemaEightUpgradeWithoutLosingDecision(t *testing.T) {
	f := newVideoFixture(t)
	ctx := context.Background()
	video := f.register(t)
	item, output := addVideoOutput(t, f, "成品.mp4")
	pending, _, err := f.db.ProposeVideoReplacement(ctx, "proposer", video, item, output)
	if err != nil {
		t.Fatal(err)
	}
	kept, err := f.db.KeepVideoVersion(ctx, "reviewer", video, pending.ID)
	if err != nil {
		t.Fatal(err)
	}
	var filename string
	if err := f.db.db.QueryRow("SELECT file FROM pragma_database_list WHERE name='main'").Scan(&filename); err != nil {
		t.Fatal(err)
	}
	if _, err := f.db.db.Exec("DROP TABLE video_replacement_reopens; PRAGMA user_version=8"); err != nil {
		t.Fatal(err)
	}
	if err := f.db.Close(); err != nil {
		t.Fatal(err)
	}
	db, err := Open(filepath.Dir(filename))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	old, err := db.LatestVideoReplacement(ctx, item.RootID, video.ID)
	if err != nil || old != kept {
		t.Fatal(old, err)
	}
	keptOutput, err := db.WasVideoOutputKept(ctx, video.ID, item)
	if err != nil || !keptOutput {
		t.Fatal(keptOutput, err)
	}
	wrong := output
	wrong.ReadVersion = "changed"
	if _, err = db.ReopenVideoReplacement(ctx, "manager", video, kept.ID, kept.ID, wrong); !errors.Is(err, ErrConflict) {
		t.Fatal("a changed MP4 could be reopened", err)
	}
	reopened, err := db.ReopenVideoReplacement(ctx, "manager", video, kept.ID, kept.ID, output)
	if err != nil || reopened.ID == kept.ID || reopened.State != VideoReplacementPending || reopened.Output != output || reopened.DecidedMS != 0 {
		t.Fatal(reopened, err)
	}
	var archived []byte
	if err := db.db.QueryRow("SELECT record_json FROM video_replacement_reopens WHERE kept_id=? AND reopened_id=?", kept.ID, reopened.ID).Scan(&archived); err != nil {
		t.Fatal(err)
	}
	var preserved VideoReplacement
	if err := json.Unmarshal(archived, &preserved); err != nil || preserved != kept {
		t.Fatal(preserved, err)
	}
	if _, err = db.KeepVideoVersion(ctx, "delayed-reviewer", video, kept.ID); !errors.Is(err, ErrConflict) {
		t.Fatal("an old keep request affected the reopened candidate", err)
	}
	retried, err := db.ReopenVideoReplacement(ctx, "manager", video, kept.ID, reopened.ID, output)
	if err != nil || retried.ID != reopened.ID {
		t.Fatal(retried, err)
	}
	if _, err = db.KeepVideoVersion(ctx, "new-reviewer", video, reopened.ID); err != nil {
		t.Fatal(err)
	}
	if _, err = db.ReopenVideoReplacement(ctx, "old-request", video, kept.ID, reopened.ID, output); !errors.Is(err, ErrConflict) {
		t.Fatal("a delayed reopen undid a newer decision", err)
	}
	actual, err := db.GetVideo(ctx, item.RootID, video.ID)
	if err != nil || video != actual {
		t.Fatal(actual, err)
	}
}

func TestCannotReopenCandidateClaimedByAnotherVideoAfterKeep(t *testing.T) {
	f := newVideoFixture(t)
	ctx := context.Background()
	source := f.register(t)
	item, output := addVideoOutput(t, f, "output.mp4")
	pending, _, err := f.db.ProposeVideoReplacement(ctx, "manager", source, item, output)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.db.KeepVideoVersion(ctx, "manager", source, pending.ID); err != nil {
		t.Fatal(err)
	}
	if _, created, err := f.db.RegisterVideo(ctx, "other", item, output); err != nil || !created {
		t.Fatal(created, err)
	}
	if _, err := f.db.ReopenVideoReplacement(ctx, "manager", source, pending.ID, pending.ID, output); !errors.Is(err, ErrVideoOutputInUse) {
		t.Fatal(err)
	}
}
