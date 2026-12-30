package store

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/a01lu01/nas-file-manager-server/internal/config"
)

func TestWatchAdoptionPreservesLinksAndFirstShare(t *testing.T) {
	for _, mode := range []string{"never", "expired", "revoked", "two", "gap", "ambiguous", "wrong-version", "moved"} {
		t.Run(mode, func(t *testing.T) {
			ctx := context.Background()
			f := newVideoFixture(t)
			rules := &config.VideoRegistration{ManagedPrefix: ".", OutputSuffixes: config.DefaultRecordingSuffixes()}
			f.policy.Roots = []config.MonitorRoot{{RootID: "root", VideoRegistration: rules, ManagedWatch: true, WatchDirectories: []config.WatchDirectory{{Prefix: "."}}}}
			f.state.State = "watching"
			save := func(items ...MonitorCandidate) {
				t.Helper()
				if _, err := f.db.SaveMonitorBatch(ctx, f.state, items, nil, f.policy); err != nil {
					t.Fatal(err)
				}
			}
			save(f.item)
			original, err := f.db.GetMonitorCandidate(ctx, "root", "local-root", f.item.ID)
			if err != nil || original.Recording == nil {
				t.Fatal(err)
			}
			id := original.Recording.ID
			now := f.item.ObservedMS
			var shares []VideoShare
			if mode != "never" {
				for _, who := range []string{"reader-a", "reader-b"} {
					link, _, err := f.db.ShareVideoFile(ctx, who, VideoShareSelection{Asset: f.asset, RecordingID: id, KeepPublication: true}, now, now+5000)
					if err != nil || link.VideoID != id {
						t.Fatal(link, err)
					}
					shares = append(shares, link.Share)
					if mode == "revoked" {
						if err = f.db.RevokeVideoShare(ctx, link.Share.ID, who, "root", id, now+1); err != nil {
							t.Fatal(err)
						}
					}
				}
			}
			if mode == "moved" {
				f.change(t, MonitorChange{Kind: "renamed", OldPath: "parent", NewPath: "new", Directory: true, OldParentIdentity: "top", NewParentIdentity: "top"})
				f.item.Path = "new/one.mov"
				save(f.item)
			}
			target := f.item
			target.Identity, target.Version, target.ID = "output", "output-proof", "output-key"
			target.WriteClosed = true
			target.Path = strings.TrimSuffix(f.item.Path, ".mov") + "_压缩.mp4"
			save(target)
			if mode == "ambiguous" {
				other := target
				other.ID, other.Version, other.Identity, other.Path = "other", "other-proof", "other", "parent/one.mp4"
				save(other)
			}
			f.change(t, MonitorChange{Kind: "removed", OldPath: f.item.Path, OldParentIdentity: "parent-id"})
			if mode == "gap" {
				f.state.GapCount++
			}
			jobs, err := f.db.WatchRemovals(ctx, f.state, "")
			if err != nil {
				t.Fatal(err)
			}
			if mode == "gap" {
				if len(jobs) != 0 {
					t.Fatal(jobs)
				}
				return
			}
			if len(jobs) != 1 || jobs[0].VideoID != id {
				t.Fatal(jobs)
			}
			job := jobs[0]
			if mode == "expired" {
				now += 6000
			}
			if mode == "wrong-version" {
				target.Version = "late"
			}
			err = f.db.AdoptWatchOutput(ctx, job, target, "parent-id", rules, now+1500)
			if mode == "wrong-version" || mode == "ambiguous" {
				if err == nil {
					t.Fatal("unsafe adoption")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if err = f.db.AdoptWatchOutput(ctx, job, target, "parent-id", rules, now+1501); !errors.Is(err, ErrConflict) {
				t.Fatal("replay", err)
			}
			v, err := f.db.GetVideo(ctx, "root", id)
			if err != nil || v.Asset.Identity != target.Identity || v.PublishedAssetID == "" {
				t.Fatal(v, err)
			}
			for _, share := range shares {
				result, err := f.db.GetVideoShare(ctx, share.ID, now+1600)
				if mode == "expired" || mode == "revoked" {
					if err == nil {
						t.Fatal("restored invalid share")
					}
				} else if err != nil || share != result {
					t.Fatal(result, err)
				}
			}
			a := v.Asset
			a.ReadRevision, a.ReadIdentity, a.ReadParentIdentity, a.ReadVersion = "read-root", "read-new", "read-parent", "read-output"
			link, _, err := f.db.ShareVideoFile(ctx, "reader-new", VideoShareSelection{Asset: a, KeepPublication: true}, now+1700, now+7000)
			if err != nil || link.VideoID != id || link.MappingRevision != v.MappingRevision {
				t.Fatal(link, err)
			}
		})
	}
}

func TestFirstPublicationDoesNotCancelLease(t *testing.T) {
	ctx := context.Background()
	f := newVideoFixture(t)
	v := f.register(t)
	profile := MediaEncodingProfile{Name: "cpu", Revision: strings.Repeat("b", 64)}
	if _, _, err := f.db.QueueMediaEncoding(ctx, "manager", "encoding-job", v, v.Asset, profile, 100); err != nil {
		t.Fatal(err)
	}
	check, err := f.db.ClaimMediaCheck(ctx, "worker", 1, 110, 200, func(MediaCheck) bool { return true })
	if err != nil || check.ID == "" {
		t.Fatal(err)
	}
	link, _, err := f.db.ShareVideoFile(ctx, "colleague", VideoShareSelection{Asset: v.Asset, KeepPublication: true}, 120, 160)
	if err != nil {
		t.Fatal(err)
	}
	if err = f.db.RevokeVideoShare(ctx, link.Share.ID, "colleague", "root", v.ID, 123); err != nil {
		t.Fatal(err)
	}
	if _, err = f.db.RenewMediaCheck(ctx, check.ID, "worker", check.AttemptID, 125, 300); err != nil {
		t.Fatal(err)
	}
}
