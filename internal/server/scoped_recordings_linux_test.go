package server

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/a01lu01/nas-file-manager-server/internal/config"
	"github.com/a01lu01/nas-file-manager-server/internal/files"
	"github.com/a01lu01/nas-file-manager-server/internal/monitor"
	"github.com/a01lu01/nas-file-manager-server/internal/store"
)

// The test uses Linux inotify and distinct simulated SMB object IDs. Access
// is checked through the normal read backend and real HTTP share handlers.
type scopedReadFS struct {
	files.FileSystem
	hideOriginal atomic.Bool
}

type scopedReadInfo struct{ os.FileInfo }

func (i scopedReadInfo) Sys() any { return i }
func (i scopedReadInfo) ObjectIdentity() string {
	return "smb:" + files.Describe(i.FileInfo).Identity
}

type scopedReadFile struct{ files.File }

func (f scopedReadFile) Stat() (os.FileInfo, error) {
	info, err := f.File.Stat()
	return scopedReadInfo{info}, err
}

func (f *scopedReadFS) Lstat(name string) (os.FileInfo, error) {
	if f.hideOriginal.Load() && (name == "original" || strings.HasPrefix(name, "original/")) {
		return nil, os.ErrPermission
	}
	info, err := f.FileSystem.Lstat(name)
	return scopedReadInfo{info}, err
}

func (f *scopedReadFS) OpenFile(name string, flags int, mode os.FileMode) (files.File, error) {
	file, err := f.FileSystem.OpenFile(name, flags, mode)
	if err != nil {
		return nil, err
	}
	return scopedReadFile{file}, nil
}

func TestScopedWatcherKeepsExistingLinksAndFindsCrossDirectoryReplacement(t *testing.T) {
	f := newFixture(t)
	f.http.Close()
	if err := f.app.Close(); err != nil {
		t.Fatal(err)
	}
	for _, directory := range []string{"original/class", "encoded", "original-extra"} {
		if err := os.MkdirAll(filepath.Join(f.root, directory), 0700); err != nil {
			t.Fatal(err)
		}
	}
	cfg := f.cfg.Snapshot()
	cfg.Roots[0].ReadOnly = true
	cfg.PublicURL = "https://share.example.test/"
	cfg.Principals[0].Grants = []config.Grant{{RootID: "test", Permissions: []string{"list", "read", config.VideoShare}}}
	cfg.Principals[1].Grants = []config.Grant{{RootID: "test", Permissions: []string{"list", "read", config.VideoShare, config.VideoManage}}}
	cfg.VideoSharing = &config.VideoSharing{RootIDs: []string{"test"}}
	cfg.FileMonitoring = &config.FileMonitoring{Roots: []config.MonitorRoot{{RootID: "test", OnDemand: true}}}
	cfg.FileMonitoring.Defaults()
	app, err := New(cfg, "")
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	f.app = app
	root := app.roots["test"]
	readFS := &scopedReadFS{FileSystem: root.FS}
	root.FS, root.Remote = readFS, true
	f.http = httptest.NewServer(app)
	defer func() { f.http.Close() }()

	const endpoint = "/api/v1/files/share"
	readVersion := func(name string) string {
		t.Helper()
		info, err := root.Stat(name)
		if err != nil {
			t.Fatal(err)
		}
		return info.Version
	}
	put := func(name, brand string, value byte) {
		t.Helper()
		data := bytes.Repeat([]byte{value}, 100)
		binary.BigEndian.PutUint32(data, 20)
		copy(data[4:], "ftyp"+brand+"\x00\x00\x00\x00"+brand)
		if err := os.WriteFile(filepath.Join(f.root, name), data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	move := func(from, to string) {
		t.Helper()
		if err := os.Rename(filepath.Join(f.root, from), filepath.Join(f.root, to)); err != nil {
			t.Fatal(err)
		}
	}
	shareAs := func(key, name, videoID string, revision int64, want int) fileShareResult {
		t.Helper()
		body, err := json.Marshal(fileShareInput{Root: "test", Kind: "video", Path: name, Version: readVersion(name), VideoID: videoID, Revision: revision})
		if err != nil {
			t.Fatal(err)
		}
		status, data, _ := f.request("POST", endpoint, key, string(body), nil)
		if status != want {
			t.Fatalf("share %s got %d want %d: %s", name, status, want, data)
		}
		var result fileShareResult
		if want < 300 {
			if err := json.Unmarshal(data, &result); err != nil || result.VideoID == "" || result.URL == "" {
				t.Fatal(result, err)
			}
		}
		return result
	}
	share := func(name, videoID string, revision int64, want int) fileShareResult {
		t.Helper()
		return shareAs(f.adminKey, name, videoID, revision, want)
	}
	play := func(link fileShareResult, title string, sample byte) {
		t.Helper()
		u, err := url.Parse(link.URL)
		if err != nil {
			t.Fatal(err)
		}
		status, page, headers := f.request("GET", u.RequestURI(), "", "", nil)
		stream := headers.Get("X-NFM-Playback")
		if status != 200 || stream == "" || !bytes.Contains(page, []byte("<title>"+title+"</title>")) {
			t.Fatal("old link lost its current title or playback", status, string(page))
		}
		status, data, _ := f.request("GET", stream, "", "", map[string]string{"Range": "bytes=20-25"})
		if status != 206 || !bytes.Equal(data, bytes.Repeat([]byte{sample}, 6)) {
			t.Fatal("old link did not resolve the expected object", status, data)
		}
	}
	await := func(condition func() bool) {
		t.Helper()
		for deadline := time.Now().Add(8 * time.Second); time.Now().Before(deadline); {
			if condition() {
				return
			}
			time.Sleep(40 * time.Millisecond)
		}
		t.Fatal("timed out waiting for a scoped event")
	}
	ctx := context.Background()
	assetAt := func(id, name string) bool {
		video, err := app.store.GetVideo(ctx, "test", id)
		return err == nil && video.Asset.Path == name
	}

	put("original/lesson.mov", "qt  ", 'a')
	put("original/class/unit.mov", "qt  ", 'b')
	put("original-extra/keep.mov", "qt  ", 'c')
	lesson := share("original/lesson.mov", "", 0, 201)
	unit := share("original/class/unit.mov", "", 0, 201)
	outside := share("original-extra/keep.mov", "", 0, 201)
	previous, _ := app.monitor.Status("test")

	// Enable independent subdirectory watches for the existing sharing root.
	f.http.Close()
	app.monitor.Close()
	policy := cfg.Snapshot().FileMonitoring
	policy.Roots[0].WatchDirectories = []config.WatchDirectory{
		{Prefix: "original", Path: filepath.Join(f.root, "original")},
		{Prefix: "encoded", Path: filepath.Join(f.root, "encoded")},
	}
	policy.QuietSeconds = 1
	policy.Roots[0].VideoRegistration = &config.VideoRegistration{
		OutputSuffixes:    []string{"_压缩"},
		OutputDirectories: []config.VideoOutputDirectory{{SourceDirectory: "original", OutputDirectory: "encoded"}},
		AutomaticReplacements: []config.VideoOutputDirectory{
			{SourceDirectory: "original", OutputDirectory: "original"},
			{SourceDirectory: "original", OutputDirectory: "encoded"},
		},
	}
	controller, err := monitor.New(policy, app.store)
	if err != nil {
		t.Fatal(err)
	}
	app.monitor, app.config.FileMonitoring = controller, policy
	app.startAutomaticVideoReplacements()
	f.http = httptest.NewServer(app)
	await(func() bool {
		state, _ := controller.Status("test")
		return state.State == "watching" && state.WatchCount == 3 && state.Revision == previous.Revision && state.ScannedEntries == 0
	})
	play(lesson, "lesson.mov", 'a')
	play(outside, "keep.mov", 'c')

	// Test a leaf rename, parent rename and a move between the two watch roots.
	move("original/lesson.mov", "original/lesson-2.mov")
	move("original/class", "original/renamed")
	await(func() bool {
		return assetAt(lesson.VideoID, "original/lesson-2.mov") && assetAt(unit.VideoID, "original/renamed/unit.mov")
	})
	put("original/lesson.mov", "qt  ", 'x')
	play(lesson, "lesson-2.mov", 'a')
	play(unit, "unit.mov", 'b')
	move("original/renamed/unit.mov", "encoded/unit.mov")
	await(func() bool { return assetAt(unit.VideoID, "encoded/unit.mov") })
	play(unit, "unit.mov", 'b')

	// Discover a recording before the writer closes and do not index a
	// sibling directory with the same string prefix.
	const newVideo = "original/new.mov"
	writer, err := os.Create(filepath.Join(f.root, newVideo))
	if err != nil {
		t.Fatal(err)
	}
	defer writer.Close()
	recording := bytes.Repeat([]byte{'n'}, 100)
	binary.BigEndian.PutUint32(recording, 20)
	copy(recording[4:], "ftypqt  \x00\x00\x00\x00qt  ")
	part := len(recording) / 2
	if _, err = writer.Write(recording[:part]); err != nil {
		t.Fatal(err)
	}
	put("original-extra/unwatched.mp4", "mp42", 'x')
	var discovery store.MonitorCandidate
	await(func() bool {
		items, err := app.store.ListMonitorCandidates(ctx, "test", previous.Revision, 0, "", 100)
		if err != nil {
			t.Fatal(err)
		}
		for _, item := range items {
			if item.Path == "original-extra/unwatched.mp4" {
				t.Fatal("observed a sibling outside the mounted prefixes")
			}
			if item.Path == newVideo && item.Recording != nil && item.State == "writing" {
				discovery = item
			}
		}
		return discovery.ID != ""
	})
	if _, err := writer.Write(recording[part:]); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	newShare := share(newVideo, "", 0, 201)
	if newShare.VideoID != discovery.Recording.ID {
		t.Fatal("sharing failed to adopt the automatic registration ID", newShare.VideoID, discovery.Recording.ID)
	}

	const output = "encoded/lesson-2_压缩.mp4"
	put(output, "mp42", 'z')
	query := endpoint + "?root=test&kind=video&path=" + url.QueryEscape(output) + "&version=" + readVersion(output)
	choices := func() []fileShareChoice {
		t.Helper()
		status, data, _ := f.request("GET", query, f.adminKey, "", nil)
		var options fileShareOptions
		if err := json.Unmarshal(data, &options); err != nil || status != 200 {
			t.Fatal(status, string(data), err)
		}
		return options.Choices
	}
	readFS.hideOriginal.Store(true)
	if got := choices(); len(got) != 0 {
		t.Fatal("cross-directory rule exposed an inaccessible source", got)
	}
	readFS.hideOriginal.Store(false)
	got := choices()
	if len(got) != 1 || got[0].VideoID != lesson.VideoID || got[0].Path != "original/lesson-2.mov" {
		t.Fatal("cross-directory rule lost the original share", got)
	}
	put("original-extra/lesson-2_压缩.mp4", "mp42", 'u')
	share("original-extra/lesson-2_压缩.mp4", lesson.VideoID, got[0].Revision, 409)
	play(lesson, "lesson-2.mov", 'a')
	updated := share(output, lesson.VideoID, got[0].Revision, 201)
	if updated.URL != lesson.URL || updated.VideoID != lesson.VideoID {
		t.Fatal("replacement made a new link", updated, lesson)
	}
	play(lesson, "lesson-2_压缩.mp4", 'z')

	remove := func(name string) {
		t.Helper()
		location := filepath.Join(f.root, name)
		held, err := os.Open(location)
		if err != nil {
			t.Fatal(err)
		}
		// Keep the fixture inode allocated so a later independent case does
		// not collide with an earlier published test object.
		t.Cleanup(func() { held.Close() })
		if err := os.Remove(location); err != nil {
			t.Fatal(err)
		}
	}
	observed := func(name string) bool {
		items, err := app.store.ListMonitorCandidates(ctx, "test", previous.Revision, 0, "", 100)
		if err != nil {
			t.Fatal(err)
		}
		for _, item := range items {
			if item.Path == name && item.State == "awaiting_verification" && item.WriteClosed {
				return true
			}
		}
		return false
	}
	queued := func(id string) bool {
		jobs, err := app.store.AutomaticRemovals(ctx, "test", previous.Revision, "", time.Now().UnixMilli())
		if err != nil {
			t.Fatal(err)
		}
		for _, job := range jobs {
			if job.VideoID == id {
				return true
			}
		}
		return false
	}

	put("original/same.mov", "qt  ", 's')
	same := share("original/same.mov", "", 0, 201)
	other := shareAs(f.key, "original/same.mov", "", 0, 201)
	if other.VideoID != same.VideoID || other.URL == same.URL || other.ID == same.ID {
		t.Fatal("same recording must keep distinct links for different owners")
	}
	play(other, "same.mov", 's')
	put("encoded/same_压缩.mp4", "mp42", 'm')
	put("original/same_压缩.mp4", "mp42", 'm')
	await(func() bool { return observed("original/same_压缩.mp4") && observed("encoded/same_压缩.mp4") })
	play(same, "same.mov", 's')
	remove("original/same.mov")
	await(func() bool { return assetAt(same.VideoID, "original/same_压缩.mp4") })
	play(same, "same_压缩.mp4", 'm')
	play(other, "same_压缩.mp4", 'm')

	put("original/cross.mov", "qt  ", 'c')
	cross := share("original/cross.mov", "", 0, 201)
	remove("original/cross.mov")
	await(func() bool { return queued(cross.VideoID) })
	const crossTarget = "encoded/cross_压缩.mp4"
	crossTemporary := crossTarget + ".uploading"
	outputWriter, err := os.Create(filepath.Join(f.root, crossTemporary))
	if err != nil {
		t.Fatal(err)
	}
	defer outputWriter.Close()
	crossOutput := bytes.Repeat([]byte{'w'}, 100)
	binary.BigEndian.PutUint32(crossOutput, 20)
	copy(crossOutput[4:], "ftypisom\x00\x00\x00\x00isom")
	if _, err := outputWriter.Write(crossOutput[:50]); err != nil {
		t.Fatal(err)
	}
	await(func() bool {
		items, err := app.store.ListMonitorCandidates(ctx, "test", previous.Revision, 0, "", 100)
		if err != nil {
			t.Fatal(err)
		}
		for _, item := range items {
			if item.Path == crossTemporary && item.State == "writing" && item.SizeBytes == 50 {
				return true
			}
		}
		return false
	})
	if !assetAt(cross.VideoID, "original/cross.mov") {
		t.Fatal("published an unfinished output")
	}
	if _, err := outputWriter.Write(crossOutput[50:]); err != nil {
		t.Fatal(err)
	}
	if err := outputWriter.Close(); err != nil {
		t.Fatal(err)
	}
	move(crossTemporary, crossTarget)
	await(func() bool { return assetAt(cross.VideoID, crossTarget) })
	play(cross, "cross_压缩.mp4", 'w')

	put("original/ambiguous.mov", "qt  ", 'a')
	ambiguous := share("original/ambiguous.mov", "", 0, 201)
	put("original/ambiguous_压缩.mp4", "mp42", 'b')
	put("original/ambiguous.mp4", "mp42", 'd')
	await(func() bool {
		return observed("original/ambiguous.mp4") && observed("original/ambiguous_压缩.mp4")
	})
	remove("original/ambiguous.mov")
	await(func() bool { return queued(ambiguous.VideoID) })
	if !assetAt(ambiguous.VideoID, "original/ambiguous.mov") {
		t.Fatal("published one of several candidates")
	}

	move("original", "former-original")
	await(func() bool {
		state, _ := controller.Status("test")
		return state.State == "degraded" && state.WatchCount == 1
	})
	play(outside, "keep.mov", 'c')
	play(lesson, "lesson-2_压缩.mp4", 'z')
}
