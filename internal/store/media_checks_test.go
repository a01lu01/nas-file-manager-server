package store

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
)

func mediaCheckFixture(t *testing.T) (*videoFixture, Video, VideoReplacement, MediaCheckInputs) {
	t.Helper()
	fixture := newVideoFixture(t)
	video := fixture.register(t)
	item, output := addVideoOutput(t, fixture, "verified-candidate.mp4")
	replacement, _, err := fixture.db.ProposeVideoReplacement(context.Background(), "owner", video, item, output)
	if err != nil {
		t.Fatal(err)
	}
	return fixture, video, replacement, MediaCheckInputs{Source: video.Asset, Candidate: output}
}

func TestMediaCheckQueueKeepsIdempotencyAndHonorsOwnerCancellation(t *testing.T) {
	fixture, video, replacement, inputs := mediaCheckFixture(t)
	ctx := context.Background()
	original, created, err := fixture.db.QueueMediaCheck(ctx, "owner", "check-first", video, replacement, inputs, 100)
	if err != nil || !created || original.State != "queued" || original.Inputs != inputs {
		t.Fatal(original, created, err)
	}
	same, created, err := fixture.db.QueueMediaCheck(ctx, "owner", "check-first", video, replacement, inputs, 110)
	if err != nil || created || same != original {
		t.Fatal(same, created, err)
	}
	if _, _, err = fixture.db.QueueMediaCheck(ctx, "another-owner", "other-intent", video, replacement, inputs, 111); !errors.Is(err, ErrMediaCheckActive) {
		t.Fatal(err)
	}
	if _, err = fixture.db.CancelMediaCheck(ctx, "another-owner", video.Asset.RootID, video.ID, original.ID, 120); !errors.Is(err, ErrNotFound) {
		t.Fatal(err)
	}
	held, err := fixture.db.ClaimMediaCheck(ctx, "node", 1, 130, 160, func(MediaCheck) bool { return true })
	if err != nil || held.ID != original.ID || held.AttemptID == "" {
		t.Fatal(held, err)
	}
	stopped, err := fixture.db.CancelMediaCheck(ctx, "owner", video.Asset.RootID, video.ID, original.ID, 140)
	if err != nil || stopped.State != "cancelled" {
		t.Fatal(stopped, err)
	}
	if _, err = fixture.db.MediaCheckLease(ctx, held.ID, "node", held.AttemptID, 141); !errors.Is(err, ErrMediaLeaseLost) {
		t.Fatal(err)
	}
	again, created, err := fixture.db.QueueMediaCheck(ctx, "owner", "check-first", video, replacement, inputs, 150)
	if err != nil || created || again.State != "cancelled" || again.ID != original.ID {
		t.Fatal(again, created, err)
	}
}

func TestMediaCheckLeaseExpiryIsFencedAndAttemptsAreBounded(t *testing.T) {
	fixture, video, replacement, inputs := mediaCheckFixture(t)
	ctx := context.Background()
	check, _, err := fixture.db.QueueMediaCheck(ctx, "owner", "check-lease", video, replacement, inputs, 100)
	if err != nil {
		t.Fatal(err)
	}
	allow := func(MediaCheck) bool { return true }
	missing, err := fixture.db.ClaimMediaCheck(ctx, "wrong-scope", 1, 110, 200, func(MediaCheck) bool { return false })
	if err != nil || missing.ID != "" {
		t.Fatal(missing, err)
	}
	lease, err := fixture.db.ClaimMediaCheck(ctx, "node-a", 1, 111, 200, allow)
	if err != nil || lease.ID != check.ID || lease.Attempts != 1 {
		t.Fatal(lease, err)
	}
	if _, err = fixture.db.MediaCheckLease(ctx, lease.ID, "node-b", lease.AttemptID, 130); !errors.Is(err, ErrMediaLeaseLost) {
		t.Fatal(err)
	}
	expiry, err := fixture.db.RenewMediaCheck(ctx, lease.ID, "node-a", lease.AttemptID, 150, 240)
	if err != nil || expiry != 240 {
		t.Fatal(expiry, err)
	}
	if _, err = fixture.db.RenewMediaCheck(ctx, lease.ID, "node-a", lease.AttemptID, 240, 500); !errors.Is(err, ErrMediaLeaseLost) {
		t.Fatal(err)
	}
	next, err := fixture.db.ClaimMediaCheck(ctx, "node-b", 1, 240, 340, allow)
	if err != nil || next.ID != lease.ID || next.AttemptID == lease.AttemptID || next.Attempts != 2 {
		t.Fatal(next, err)
	}
	if _, err = fixture.db.MediaCheckLease(ctx, lease.ID, "node-a", lease.AttemptID, 250); !errors.Is(err, ErrMediaLeaseLost) {
		t.Fatal(err)
	}
	last, err := fixture.db.ClaimMediaCheck(ctx, "node-b", 1, 340, 440, allow)
	if err != nil || last.Attempts != MaxMediaAttempts || last.AttemptID == next.AttemptID {
		t.Fatal(last, err)
	}
	empty, err := fixture.db.ClaimMediaCheck(ctx, "node-a", 1, 440, 540, allow)
	if err != nil || empty.ID != "" {
		t.Fatal(empty, err)
	}
	settled, err := fixture.db.LatestMediaCheck(ctx, "owner", check.RootID, video.ID, 440)
	if err != nil || settled.State != "attempts_exhausted" {
		t.Fatal(settled, err)
	}
}

func TestKeptOrReopenedReplacementImmediatelyFencesMediaLease(t *testing.T) {
	fixture, video, replacement, inputs := mediaCheckFixture(t)
	ctx := context.Background()
	_, _, err := fixture.db.QueueMediaCheck(ctx, "owner", "check-kept", video, replacement, inputs, 100)
	if err != nil {
		t.Fatal(err)
	}
	lease, err := fixture.db.ClaimMediaCheck(ctx, "worker", 1, 110, 200, func(MediaCheck) bool { return true })
	if err != nil || lease.ID == "" {
		t.Fatal(lease, err)
	}
	if _, err := fixture.db.KeepVideoVersion(ctx, "owner", video, replacement.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := fixture.db.MediaCheckLease(ctx, lease.ID, "worker", lease.AttemptID, 120); !errors.Is(err, ErrMediaLeaseLost) {
		t.Fatal(err)
	}
	reopened, err := fixture.db.ReopenVideoReplacement(ctx, "owner", video, replacement.ID, replacement.ID, replacement.Output)
	if err != nil {
		t.Fatal(err)
	}
	check, created, err := fixture.db.QueueMediaCheck(ctx, "owner", "new-check", video, reopened, inputs, 130)
	if err != nil || !created || check.ID == lease.ID {
		t.Fatal(check, created, err)
	}
	if _, err := fixture.db.MediaCheckLease(ctx, lease.ID, "worker", lease.AttemptID, 140); !errors.Is(err, ErrMediaLeaseLost) {
		t.Fatal(err)
	}
	var state string
	if err := fixture.db.db.QueryRow("SELECT state FROM media_checks WHERE id=?", lease.ID).Scan(&state); err != nil || state != "invalidated" {
		t.Fatal(state, err)
	}
}

func TestSchemaNineMediaMigrationKeepsReplacementAndQueueSurvivesRestart(t *testing.T) {
	fixture, video, replacement, inputs := mediaCheckFixture(t)
	ctx := context.Background()
	var filename string
	if err := fixture.db.db.QueryRow("SELECT file FROM pragma_database_list WHERE name='main'").Scan(&filename); err != nil {
		t.Fatal(err)
	}
	if _, err := fixture.db.db.Exec("DROP TABLE media_checks; PRAGMA user_version=9"); err != nil {
		t.Fatal(err)
	}
	if err := fixture.db.Close(); err != nil {
		t.Fatal(err)
	}
	database, err := Open(filepath.Dir(filename))
	if err != nil {
		t.Fatal(err)
	}
	before, err := database.LatestVideoReplacement(ctx, video.Asset.RootID, video.ID)
	if err != nil || before != replacement {
		database.Close()
		t.Fatal(before, err)
	}
	check, _, err := database.QueueMediaCheck(ctx, "owner", "migrated-check", video, replacement, inputs, 100)
	if closeErr := database.Close(); err != nil || closeErr != nil {
		t.Fatal(err, closeErr)
	}
	database, err = Open(filepath.Dir(filename))
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	current, err := database.LatestMediaCheck(ctx, "owner", check.RootID, video.ID, 120)
	if err != nil || current != check || current.State != "queued" || database.InstanceID != fixture.db.InstanceID {
		t.Fatal(current, err)
	}
}

func TestMediaCheckCannotReadAfterSourceMappingChanges(t *testing.T) {
	fixture, video, replacement, inputs := mediaCheckFixture(t)
	ctx := context.Background()
	if _, _, err := fixture.db.QueueMediaCheck(ctx, "owner", "check-moved", video, replacement, inputs, 100); err != nil {
		t.Fatal(err)
	}
	lease, err := fixture.db.ClaimMediaCheck(ctx, "worker", 1, 110, 200, func(MediaCheck) bool { return true })
	if err != nil || lease.ID == "" {
		t.Fatal(lease, err)
	}
	fixture.change(t, MonitorChange{Kind: "renamed", OldPath: "parent/one.mov", NewPath: "parent/moved.mov",
		OldParentIdentity: video.Asset.ParentIdentity, NewParentIdentity: video.Asset.ParentIdentity})
	if _, err := fixture.db.MediaCheckLease(ctx, lease.ID, "worker", lease.AttemptID, 120); !errors.Is(err, ErrMediaLeaseLost) {
		t.Fatal(err)
	}
	check, err := fixture.db.LatestMediaCheck(ctx, "owner", video.Asset.RootID, video.ID, 120)
	if err != nil || check.State != "invalidated" {
		t.Fatal(check, err)
	}
}
