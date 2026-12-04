package store

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/a01lu01/nas-file-manager-server/internal/config"
)

func TestRecordingDiscoveryDuringWritesAndMoves(t *testing.T) {
	f := newVideoFixture(t)
	ctx := context.Background()
	f.policy.Roots = []config.MonitorRoot{{RootID: f.state.RootID, VideoRegistration: &config.VideoRegistration{}}}
	item := f.item
	save := func() MonitorCandidate {
		t.Helper()
		_, err := f.db.SaveMonitorBatch(ctx, f.state, []MonitorCandidate{item}, nil, f.policy)
		if err != nil {
			t.Fatal(err)
		}
		saved, err := f.db.GetMonitorCandidate(ctx, item.RootID, item.Revision, item.ID)
		if err != nil {
			t.Fatal(err)
		}
		return saved
	}

	item.State, item.Path = "writing", "parent/one.MOV"
	first := save()
	if first.Recording == nil || first.Recording.ID == "" || first.Inspection != nil {
		t.Fatal("recording should be discovered before inspection", first)
	}
	id := first.Recording.ID
	item.Version = "growing-version"
	item.SizeBytes++
	if updated := save(); updated.Recording == nil || updated.Recording.ID != id {
		t.Fatal("writes must update the existing discovery", updated)
	}
	item.Path, item.State = "next/renamed.mov", "awaiting_verification"
	if moved := save(); moved.Recording == nil || moved.Recording.ID != id || moved.Inspection != nil {
		t.Fatal("moving the same object must retain its discovery", moved)
	}
	f.state.RunID = "restarted"
	if updated := save(); updated.Recording == nil || updated.Recording.ID != id {
		t.Fatal("unchanged object version lost its discovery after restart", updated)
	}
	if _, err := f.db.GetVideo(ctx, item.RootID, id); !errors.Is(err, ErrNotFound) {
		t.Fatal("metadata alone must not create a verified video", err)
	}
	item.State = "missing"
	if gone := save(); gone.Recording != nil {
		t.Fatal("removed object retained its discovery", gone)
	}
	item.State = "writing"
	if recreated := save(); recreated.Recording == nil || recreated.Recording.ID == id {
		t.Fatal("recreated object reused a removed discovery", recreated)
	}
	item.Path = "next/extensionless"
	if ignored := save(); ignored.Recording != nil {
		t.Fatal("extensionless file was registered", ignored)
	}
	item.Path = "next/upload.mov.uploading"
	if ignored := save(); ignored.Recording != nil {
		t.Fatal("temporary file was registered", ignored)
	}
	f.policy.Roots[0].VideoRegistration = nil
	item.Path = "next/file.mov"
	if disabled := save(); disabled.Recording != nil {
		t.Fatal("disabled share registered a recording", disabled)
	}
}

func TestVideoRegistrationKeepsExistingRecordAndPromotesCheckedDiscovery(t *testing.T) {
	for _, test := range []struct {
		name     string
		existing bool
	}{{"new", false}, {"existing", true}} {
		t.Run(test.name, func(t *testing.T) {
			f := newVideoFixture(t)
			ctx := context.Background()
			var known string
			if test.existing {
				known = f.register(t).ID
			}
			f.policy.Roots = []config.MonitorRoot{{RootID: f.state.RootID, VideoRegistration: &config.VideoRegistration{}}}
			if _, err := f.db.SaveMonitorBatch(ctx, f.state, []MonitorCandidate{f.item}, nil, f.policy); err != nil {
				t.Fatal(err)
			}
			saved, err := f.db.GetMonitorCandidate(ctx, f.item.RootID, f.item.Revision, f.item.ID)
			if err != nil || saved.Recording == nil || saved.Inspection == nil {
				t.Fatal(saved, err)
			}
			if !test.existing {
				known = saved.Recording.ID
			}
			// The verified write must adopt the ID from the transaction's
			// current metadata, never an ID supplied by the client.
			saved.Recording.ID = "forged"
			saved.ReadVersion = f.asset.ReadVersion
			v, created, err := f.db.RegisterVideo(ctx, "owner", saved, f.asset)
			if err != nil || created == test.existing || v.ID != known || v.PublishedAssetID != "" {
				t.Fatal(v, created, err)
			}
		})
	}
}

func TestRecordingSourceQueryIsLiteralAndScoped(t *testing.T) {
	f := newVideoFixture(t)
	ctx := context.Background()
	rules := &config.VideoRegistration{OutputSuffixes: []string{"_1"}}
	f.policy.MaxCandidates = 30
	f.policy.Roots = []config.MonitorRoot{
		{RootID: "root", VideoRegistration: rules},
		{RootID: "other", VideoRegistration: rules},
	}
	save := func(state MonitorState, names ...string) []MonitorCandidate {
		t.Helper()
		items := make([]MonitorCandidate, 0, len(names))
		for pos, name := range names {
			item := f.item
			item.ID, item.Identity = ID(), ID()
			item.RootID, item.Revision, item.Path = state.RootID, state.Revision, name
			item.ObservedMS += int64(pos)
			items = append(items, item)
		}
		if _, err := f.db.SaveMonitorBatch(ctx, state, items, nil, f.policy); err != nil {
			t.Fatal(err)
		}
		return items
	}
	output := save(f.state, "all/课%程_1.mp4", "all/课%程.MP4", "all/课%程_1.MoV", "next/课%程.mov", "all/课十程.mov", "all/课%程", "all/课%程.mp4.uploading")[0]
	other := f.state
	other.RootID = "other"
	save(other, "all/课%程.mov")
	other.RootID, other.Revision = f.state.RootID, "reconfigured-root"
	save(other, "all/课%程.mov")

	matches, err := f.db.ListRecordingSources(ctx, output, rules.SourceStems(output.Path), 0, "", 100)
	if err != nil {
		t.Fatal(err)
	}
	var paths []string
	for _, match := range matches {
		paths = append(paths, match.Path)
	}
	if !slices.Equal(paths, []string{"all/课%程_1.MoV", "all/课%程.MP4"}) {
		t.Fatal("expected two possible sources from the same root and directory", paths)
	}
	next, err := f.db.ListRecordingSources(ctx, output, rules.SourceStems(output.Path), matches[0].ObservedMS, matches[0].ID, 1)
	if err != nil || len(next) != 1 || next[0].Path != matches[1].Path {
		t.Fatal("next page", next, err)
	}
	disabledTailMatches, err := f.db.ListRecordingSources(ctx, output, (&config.VideoRegistration{}).SourceStems(output.Path), 0, "", 100)
	if err != nil || len(disabledTailMatches) != 1 || disabledTailMatches[0].Path != "all/课%程_1.MoV" {
		t.Fatal("disabling a suffix should leave exact stem matches", disabledTailMatches, err)
	}
}
