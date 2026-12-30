package server

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/a01lu01/nas-file-manager-server/internal/config"
	"github.com/a01lu01/nas-file-manager-server/internal/monitor"
	"github.com/a01lu01/nas-file-manager-server/internal/store"
)

// Run as an unprivileged NAS-style UID, in a private tmpfs. The two views use
// different object identities and real close/move/delete notifications.
func TestManagedWatchEndToEnd(t *testing.T) {
	t.Run("delete", func(t *testing.T) { managedWatchEndToEnd(t, false) })
	t.Run("recycle", func(t *testing.T) { managedWatchEndToEnd(t, true) })
}

func managedWatchEndToEnd(t *testing.T, recycle bool) {
	if os.Getuid() < 1024 {
		t.Skip("requires a non-system NAS uid")
	}
	f := newFixture(t)
	app := f.app
	f.cfg.Principals[1].Grants = []config.Grant{{RootID: "test", Permissions: []string{"list", "read"}}}
	app.setCredentials(f.cfg.Principals)
	ctx := context.Background()
	root := app.roots["test"]
	root.FS = &scopedReadFS{FileSystem: root.FS}
	root.Remote = true
	dir := t.TempDir()
	for k, v := range map[string]string{"passwd": fmt.Sprintf("admin:x:%d:100::/:/bin/sh\n", os.Getuid()), "group": "users:x:100:admin\n"} {
		if err := os.WriteFile(filepath.Join(dir, k), []byte(v), 0600); err != nil {
			t.Fatal(err)
		}
	}
	app.config.Administration = &config.Administration{Users: []string{"admin"}}
	app.config.NAS = &config.NAS{IdentityDirectory: dir}
	app.config.VideoSharing = &config.VideoSharing{RootIDs: []string{"test"}}
	rules := &config.VideoRegistration{ManagedPrefix: ".", OutputSuffixes: config.DefaultRecordingSuffixes()}
	policy := &config.FileMonitoring{Roots: []config.MonitorRoot{{RootID: "test", ManagedWatch: true, OnDemand: true,
		VideoRegistration: rules, WatchDirectories: []config.WatchDirectory{{Prefix: ".", Path: f.root}}}}}
	policy.Defaults()
	policy.QuietSeconds = 1
	app.config.FileMonitoring = policy
	var err error
	app.monitor, err = monitor.New(policy, app.store)
	if err != nil {
		t.Fatal(err)
	}
	app.startAutomaticVideoReplacements()
	wait := func(condition func() bool) {
		t.Helper()
		end := time.Now().Add(18 * time.Second)
		for !condition() {
			if time.Now().After(end) {
				t.Fatalf("timeout %+v", app.watchState("test"))
			}
			time.Sleep(40 * time.Millisecond)
		}
	}
	if err = os.MkdirAll(filepath.Join(f.root, "a/b"), 0700); err != nil {
		t.Fatal(err)
	}
	wait(func() bool { st := app.watchState("test"); return st.State == "watching" && st.WatchCount >= 3 })
	st := app.watchState("test")
	put := func(name string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(f.root, name), []byte("sample video "+name), 0600); err != nil {
			t.Fatal(err)
		}
	}
	ready := func(name string) bool {
		local, err := app.monitor.Current(store.MonitorCandidate{RootID: "test", Revision: st.Revision, Path: name})
		if err != nil {
			return false
		}
		item, err := app.store.GetMonitorCandidate(ctx, "test", st.Revision, monitor.CandidateID("test", st.Revision, local.Identity))
		return err == nil && item.Recording != nil && item.Path == name && item.State == "awaiting_verification" && item.WriteClosed
	}
	src, out := "a/b/lesson.MOV", "a/b/lesson_压缩.mp4"
	put(src)
	wait(func() bool { return ready(src) })
	info, err := root.Stat(src)
	if err != nil {
		t.Fatal(err)
	}
	a, id, code := app.checkShareVideoFile(ctx, st, root, src, info.Version)
	if code != "" || a.Identity == a.ReadIdentity || id == "" {
		t.Fatal(code, id, a)
	}
	now := time.Now().UnixMilli()
	link, _, err := app.store.ShareVideoFile(ctx, "admin", store.VideoShareSelection{Asset: a, RecordingID: id}, now, now+120000)
	if err != nil {
		t.Fatal(err)
	}
	orig, _ := app.store.GetVideo(ctx, "test", id)
	put(out + ".uploading")
	if err = os.Rename(filepath.Join(f.root, out+".uploading"), filepath.Join(f.root, out)); err != nil {
		t.Fatal(err)
	}
	wait(func() bool { return ready(out) })
	if current, _ := app.store.GetVideo(ctx, "test", id); current.CurrentAssetID != orig.CurrentAssetID {
		t.Fatal("adopted before removal")
	}
	if recycle {
		trash := filepath.Join(f.root, "#recycle")
		if err = os.Mkdir(trash, 0700); err != nil {
			t.Fatal(err)
		}
		err = os.Rename(filepath.Join(f.root, src), filepath.Join(trash, "lesson.MOV"))
	} else {
		err = os.Remove(filepath.Join(f.root, src))
	}
	if err != nil {
		t.Fatal(err)
	}
	wait(func() bool {
		v, err := app.store.GetVideo(ctx, "test", id)
		if err == nil && len(v.Asset.Reason) > 6 && v.Asset.Reason[:6] == "watch_" {
			t.Fatal(v.Asset.Reason)
		}
		return err == nil && v.Asset.Path == out && v.PublishedAssetID != orig.PublishedAssetID
	})
	v, err := app.store.GetVideo(ctx, "test", id)
	if err != nil {
		t.Fatal(err)
	}
	p, err := app.store.GetVideoPublication(ctx, v.PublishedAssetID, id, "test")
	if err != nil {
		t.Fatal(err)
	}
	file, done, code := app.openPlaybackVersion(ctx, link.Share, p)
	if code != "" {
		t.Fatal(code)
	}
	file.Close()
	done()
	if _, _, code = app.openPlaybackVersion(ctx, link.Share, store.VideoPublication{ID: orig.PublishedAssetID, SourceAssetID: orig.CurrentAssetID}); code == "" {
		t.Fatal("stale range allowed")
	}
}
