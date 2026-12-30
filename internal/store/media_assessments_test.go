package store

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/a01lu01/nas-file-manager-server/internal/config"
)

func TestAutomaticMediaAssessmentCompletionScopeAndRetry(t *testing.T) {
	db, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx := t.Context()
	rule := config.AutomaticMedia{Directory: "recordings", MinBytes: 10, MaxBytes: 200, SkipBitrateBPS: 20_000,
		Profile: MediaEncodingProfile{Name: "course-avc", Revision: strings.Repeat("b", 64)}}
	state := MonitorState{RootID: "root", Revision: "mount-revision", RunID: "current-run"}
	policy := config.FileMonitoring{Roots: []config.MonitorRoot{{RootID: state.RootID, AutomaticMedia: &rule}}}
	policy.Defaults()
	candidate := func(key, path, signal, observed string, size int64) MonitorCandidate {
		return MonitorCandidate{ID: strings.Repeat(key, 64), RootID: state.RootID, Revision: state.Revision, Identity: "object-" + key,
			Version: strings.Repeat("d", 64), Path: path, Signal: signal, State: observed, SizeBytes: size,
			ObservedMS: time.Now().UnixMilli()}
	}
	save := func(records ...MonitorCandidate) {
		t.Helper()
		if _, err := db.SaveMonitorBatch(ctx, state, records, nil, policy); err != nil {
			t.Fatal(err)
		}
	}
	scope := MediaAssessmentScope{RootID: state.RootID, RootRevision: state.Revision, RuleRevision: rule.Revision(), Rule: rule}
	now := time.Now().UnixMilli()
	claim := func(scope MediaAssessmentScope) MediaCheck {
		t.Helper()
		check, err := db.ClaimNewMediaAssessment(ctx, "node", 1, []MediaAssessmentScope{scope}, now, now+120000)
		if err != nil {
			t.Fatal(err)
		}
		return check
	}
	active := candidate("a", "recordings/part.mov", "changed", "writing", 100)
	save(active,
		candidate("b", "recordings/old.mp4", "reconciled", "awaiting_verification", 75),
		candidate("c", "recordings-backup/off-limit.mp4", "closed", "awaiting_verification", 75),
		candidate("d", "recordings/movie.mp4.uploading", "closed", "awaiting_verification", 75),
		candidate("e", "recordings/tiny.mp4", "closed", "awaiting_verification", 9),
		candidate("f", "recordings/huge.mp4", "closed", "awaiting_verification", 201),
		candidate("7", "recordings/unverified-move.mov", "moved", "awaiting_verification", 80),
	)
	if check := claim(scope); check.ID != "" {
		t.Fatal("admitted without completed writes inside the scope", check)
	}

	active.Signal, active.State, active.WriteClosed = "moved", "awaiting_verification", true
	save(active)
	leased := claim(scope)
	if leased.ID == "" || leased.Kind != MediaKindAssess || leased.Inputs.Source.ReadVersion != active.Version ||
		leased.Inputs.Assessment == nil || leased.LeaseExpiresMS <= now {
		t.Fatal("invalid first assessment", leased)
	}
	if second := claim(scope); second.ID != "" {
		t.Fatal("lease limit exceeded", second)
	}
	result := MediaAssessment{RuleRevision: scope.RuleRevision, Outcome: "skip", Reason: "matches_profile", Codec: "h264",
		Width: 640, Height: 360, FPSMilli: 24000, BitrateBPS: 1200,
		Source: MediaInputEvidence{Version: active.Version, SizeBytes: active.SizeBytes,
			TransferSHA: strings.Repeat("c", 64), DiskSHA: strings.Repeat("c", 64), VideoTracks: 1, DurationMS: 1000}}
	if _, err := db.SaveMediaAssessment(ctx, leased.ID, "different-node", leased.AttemptID, result, now+1); !errors.Is(err, ErrMediaLeaseLost) {
		t.Fatal("another node submitted evidence", err)
	}
	if saved, err := db.SaveMediaAssessment(ctx, leased.ID, "node", leased.AttemptID, result, now+2); err != nil ||
		saved.Report == nil || saved.Report.Assessment == nil || *saved.Report.Assessment != result {
		t.Fatal(saved, err)
	}
	if repeat, err := db.SaveMediaAssessment(ctx, leased.ID, "node", leased.AttemptID, result, now+3); err != nil || repeat.Report.ReceivedMS != now+2 {
		t.Fatal("receipt was rewritten", repeat, err)
	}
	changed := result
	changed.BitrateBPS++
	if _, err := db.SaveMediaAssessment(ctx, leased.ID, "node", leased.AttemptID, changed, now+4); !errors.Is(err, ErrMediaReportConflict) {
		t.Fatal("conflicting repeat accepted", err)
	}

	active.Path, active.Signal = "recordings/renamed.MOV", "moved"
	save(active)
	if second := claim(scope); second.ID != "" {
		t.Fatal("same version after rename was scheduled again", second)
	}
	newScope := scope
	newScope.Rule.SkipBitrateBPS++
	newScope.RuleRevision = newScope.Rule.Revision()
	newLease := claim(newScope)
	if newLease.ID == "" {
		t.Fatal("rule change did not schedule its own assessment")
	}
	active.Version = strings.Repeat("f", 64)
	active.Signal, active.State, active.WriteClosed = "changed", "writing", false
	save(active)
	if _, err := db.MediaCheckLease(ctx, newLease.ID, "node", newLease.AttemptID, now+4); !errors.Is(err, ErrMediaLeaseLost) {
		t.Fatal("changed source did not fence its lease", err)
	}
	if _, err := db.ClaimMediaCheck(ctx, "node", 1, now+5, now+120000, func(MediaCheck) bool { return false }); err != nil {
		t.Fatal(err)
	}
	active.Signal, active.State = "closed", "awaiting_verification"
	// An uploader completion can also be represented by an exact local receipt.
	active.Signal = "moved"
	if _, err := db.db.Exec(`INSERT INTO upload_events(source_kind,source_id,owner,root_id,root_revision,path,object_id,version,size_bytes,modified_ms,committed_ms)
	 VALUES('upload','fixture','owner',?,?,?,?,?,?,0,?)`,
		state.RootID, state.Revision, active.Path, eventObject(state.Revision, active.Identity), active.Version, active.SizeBytes, now+5); err != nil {
		t.Fatal(err)
	}
	save(active)
	if next := claim(scope); next.ID == "" || next.Inputs.Source.ReadVersion != active.Version {
		t.Fatal("confirmed new version was not scheduled", next)
	}
}

func TestConfirmedReplacementIsNotAutomaticallyAssessedAgain(t *testing.T) {
	db, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx := t.Context()
	root := MonitorState{RootID: "root", Revision: "mount", RunID: "run"}
	rule := config.AutomaticMedia{Directory: ".", MinBytes: 1, SkipBitrateBPS: 10000,
		Profile: MediaEncodingProfile{Name: "course-avc", Revision: strings.Repeat("e", 64)}}
	policy := config.FileMonitoring{Roots: []config.MonitorRoot{{RootID: root.RootID, AutomaticMedia: &rule}}}
	policy.Defaults()
	now := time.Now().UnixMilli()
	makeAsset := func(name, identity, version string) VideoAsset {
		return VideoAsset{RootID: root.RootID, RootRevision: root.Revision, Path: name, Name: name,
			Identity: identity, Version: strings.Repeat(version, 64), ReadRevision: "read",
			ReadIdentity: "read-" + identity, ReadVersion: strings.Repeat(version, 64), ReadParentIdentity: "read-parent",
			ParentIdentity: "parent", SizeBytes: 100, MediaType: "video/mp4", HeaderCheckedMS: now}
	}
	source := makeAsset("one.mov", "source", "c")
	output := makeAsset("one_压缩.mp4", "output", "d")
	unrelated := makeAsset("another_压缩.mp4", "unrelated", "a")
	link, _, err := db.ShareVideoFile(ctx, "owner", VideoShareSelection{Asset: source}, now, now+600000)
	if err != nil {
		t.Fatal(err)
	}
	shared, _, err := db.ShareVideoFile(ctx, "owner", VideoShareSelection{
		Asset: output, VideoID: link.VideoID, MappingRevision: link.MappingRevision}, now+1, now+600000)
	if err != nil || shared.Share.ID != link.Share.ID {
		t.Fatal(shared, err)
	}
	var observations []MonitorCandidate
	for _, asset := range []VideoAsset{output, unrelated} {
		observations = append(observations, MonitorCandidate{ID: ID() + ID(), RootID: root.RootID, Revision: root.Revision,
			Path: asset.Path, Identity: asset.Identity, Version: asset.Version, SizeBytes: asset.SizeBytes,
			State: "awaiting_verification", Signal: "closed", ObservedMS: now + 2})
	}
	if _, err := db.SaveMonitorBatch(ctx, root, observations, nil, policy); err != nil {
		t.Fatal(err)
	}
	// Disable the optional common suffixes to isolate the confirmed
	// replacement check even when both names end in "_压缩".
	rule.NoCommonSuffixes = true
	scope := MediaAssessmentScope{RootID: root.RootID, RootRevision: root.Revision, RuleRevision: rule.Revision(), Rule: rule}
	task, err := db.ClaimNewMediaAssessment(ctx, "worker", 2, []MediaAssessmentScope{scope}, now+3, now+120000)
	if err != nil || task.Inputs.Source.Identity != unrelated.Identity {
		t.Fatal("only trusted replacement evidence should skip work", task, err)
	}
	if next, err := db.ClaimNewMediaAssessment(ctx, "worker", 2, []MediaAssessmentScope{scope}, now+4, now+120000); err != nil || next.ID != "" {
		t.Fatal("confirmed output was scheduled", next, err)
	}
}

func TestAutomaticEncodingClaimUsesAssessmentIdentityThroughLease(t *testing.T) {
	db, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx := t.Context()
	rule := config.AutomaticMedia{Dispatch: "automatic", Directory: "course", MinBytes: 1, SkipBitrateBPS: 4000,
		Profile: MediaEncodingProfile{Name: "course-avc", Revision: strings.Repeat("b", 64)}}
	state := MonitorState{RootID: "root", Revision: "revision", RunID: "run"}
	policy := config.FileMonitoring{Roots: []config.MonitorRoot{{RootID: state.RootID, AutomaticMedia: &rule}}}
	policy.Defaults()
	now := time.Now().UnixMilli()
	item := MonitorCandidate{ID: strings.Repeat("a", 64), RootID: state.RootID, Revision: state.Revision, Path: "course/session.mov",
		Identity: "media-file", Version: strings.Repeat("c", 64), SizeBytes: 100, ObservedMS: now, Signal: "closed", State: "awaiting_verification"}
	if _, err := db.SaveMonitorBatch(ctx, state, []MonitorCandidate{item}, nil, policy); err != nil {
		t.Fatal(err)
	}
	scope := MediaAssessmentScope{RootID: state.RootID, RootRevision: state.Revision, RuleRevision: rule.Revision(), Rule: rule}
	check, err := db.ClaimNewMediaAssessment(ctx, "worker", 1, []MediaAssessmentScope{scope}, now, now+60000)
	if err != nil || check.ID == "" || check.Kind != MediaKindEncode || check.Inputs.Assessment == nil {
		t.Fatal(check, err)
	}
	if current, err := db.MediaCheckLease(ctx, check.ID, "worker", check.AttemptID, now+1); err != nil || current.Kind != MediaKindEncode {
		t.Fatal(current, err)
	}
	item.Version = strings.Repeat("d", 64)
	if _, err := db.SaveMonitorBatch(ctx, state, []MonitorCandidate{item}, nil, policy); err != nil {
		t.Fatal(err)
	}
	if _, err := db.MediaCheckLease(ctx, check.ID, "worker", check.AttemptID, now+2); !errors.Is(err, ErrMediaLeaseLost) {
		t.Fatal(err)
	}
}
