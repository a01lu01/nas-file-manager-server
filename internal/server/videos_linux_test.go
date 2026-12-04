//go:build linux

package server

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/a01lu01/nas-file-manager-server/internal/config"
	"github.com/a01lu01/nas-file-manager-server/internal/monitor"
)

func TestLinuxVideoCatalogRoutesTrackIdentityAndRecoverExplicitly(t *testing.T) {
	f := newFixture(t)
	for _, name := range []string{"first", "destination"} {
		if err := os.Mkdir(filepath.Join(f.root, name), 0700); err != nil {
			t.Fatal(err)
		}
	}
	policy := &config.FileMonitoring{Roots: []config.MonitorRoot{{RootID: "test", Path: f.root}}, QuietSeconds: 1}
	policy.Defaults()
	f.app.monitor.Close()
	controller, err := monitor.New(policy, f.app.store)
	if err != nil {
		t.Fatal(err)
	}
	f.app.monitor = controller
	wait := func(check func() bool) {
		t.Helper()
		deadline := time.Now().Add(15 * time.Second)
		for time.Now().Before(deadline) {
			if check() {
				return
			}
			time.Sleep(50 * time.Millisecond)
		}
		t.Fatal("video route condition timed out")
	}
	wait(func() bool { state, _ := controller.Status("test"); return state.State == "watching" })
	data := make([]byte, 20)
	binary.BigEndian.PutUint32(data[:4], 20)
	copy(data[4:], []byte("ftypqt  \x00\x00\x00\x00qt  "))
	current := "first/original.mov"
	if err := os.WriteFile(filepath.Join(f.root, current), data, 0600); err != nil {
		t.Fatal(err)
	}
	candidate := func(name string) candidateView {
		t.Helper()
		var item candidateView
		wait(func() bool {
			status, body, _ := f.request("GET", "/api/v1/file-monitoring/candidates?root=test", f.key, "", nil)
			if status != 200 {
				t.Fatal(status, string(body))
			}
			var page struct {
				Candidates []candidateView `json:"candidates"`
			}
			json.Unmarshal(body, &page)
			for _, value := range page.Candidates {
				if value.Path == name && value.InspectionReady {
					item = value
					return true
				}
			}
			return false
		})
		return item
	}
	inspect := func(item candidateView) {
		t.Helper()
		body, _ := json.Marshal(map[string]any{"root_id": "test", "version": item.Version})
		status, response, _ := f.request("POST", "/api/v1/file-monitoring/candidates/"+item.ID+"/inspect", f.key, string(body), nil)
		if status != 200 {
			t.Fatal(status, string(response))
		}
	}
	register := func(item candidateView, expected int) string {
		t.Helper()
		body, _ := json.Marshal(map[string]any{"root_id": "test", "candidate_id": item.ID, "version": item.Version})
		status, response, _ := f.request("POST", "/api/v1/videos", f.key, string(body), nil)
		if status != expected {
			t.Fatal(status, string(response))
		}
		var value struct {
			ID string `json:"video_id"`
		}
		json.Unmarshal(response, &value)
		return value.ID
	}
	get := func(id string) videoView {
		t.Helper()
		status, body, _ := f.request("GET", "/api/v1/videos/"+id+"?root=test", f.key, "", nil)
		if status != 200 {
			t.Fatal(status, string(body))
		}
		for _, private := range []string{f.root, "read_identity", "parent_identity", "creator"} {
			if strings.Contains(string(body), private) {
				t.Fatal("private catalog field leaked", string(body))
			}
		}
		var value videoView
		if err := json.Unmarshal(body, &value); err != nil {
			t.Fatal(err)
		}
		if value.Published || value.MediaVerification != "unverified" {
			t.Fatal("registration claimed publication or inspection", value)
		}
		return value
	}
	item := candidate(current)
	if item.Inspection != nil {
		t.Fatal("fixture should reach registration without inspection")
	}
	videoID := register(item, 201)
	if repeated := register(item, 200); repeated != videoID {
		t.Fatal("duplicate registration changed video ID")
	}
	initial := get(videoID)
	if initial.State != "tracked" || initial.Path != current {
		t.Fatal(initial)
	}
	status, body, _ := f.request("GET", "/api/v1/videos?root=test", f.workerKey, "", nil)
	if status != 403 {
		t.Fatal(status, string(body))
	}
	status, body, _ = f.request("GET", "/api/v1/videos?root=test&before=invalid", f.key, "", nil)
	if status != 400 {
		t.Fatal(status, string(body))
	}
	originalFS := f.app.roots["test"].FS
	tracked := &inspectionTestFS{FileSystem: originalFS}
	f.app.roots["test"].FS = tracked
	defer func() { f.app.roots["test"].FS = originalFS }()
	if err := os.Rename(filepath.Join(f.root, "first"), filepath.Join(f.root, "renamed-parent")); err != nil {
		t.Fatal(err)
	}
	current = "renamed-parent/original.mov"
	wait(func() bool { value := get(videoID); return value.Path == current && value.State == "tracked" })
	if get(videoID).AssetID != initial.AssetID {
		t.Fatal("directory rename created a new asset")
	}
	for _, next := range []string{"renamed-parent/second.mov", "renamed-parent/third.mov"} {
		if err := os.Rename(filepath.Join(f.root, current), filepath.Join(f.root, next)); err != nil {
			t.Fatal(err)
		}
		current = next
	}
	wait(func() bool { value := get(videoID); return value.Path == current && value.State == "tracked" })
	next := "destination/moved.mov"
	if err := os.Rename(filepath.Join(f.root, current), filepath.Join(f.root, next)); err != nil {
		t.Fatal(err)
	}
	current = next
	wait(func() bool { value := get(videoID); return value.Path == current && value.State == "tracked" })
	if tracked.reads.Load() != 0 {
		t.Fatal("catalog resolution read media content", tracked.reads.Load())
	}
	tracked.denied = true
	status, body, _ = f.request("GET", "/api/v1/videos/"+videoID+"?root=test", f.key, "", nil)
	if status != 404 {
		t.Fatal("catalog bypassed NAS permission", status, string(body))
	}
	status, body, _ = f.request("GET", "/api/v1/videos?root=test", f.key, "", nil)
	if status != 200 || bytes.Contains(body, []byte(videoID)) {
		t.Fatal(status, string(body))
	}
	tracked.denied = false
	copyName := "destination/copy.mov"
	if err := os.WriteFile(filepath.Join(f.root, copyName), data, 0600); err != nil {
		t.Fatal(err)
	}
	copyItem := candidate(copyName)
	inspect(copyItem)
	copyID := register(copyItem, 201)
	if copyID == videoID {
		t.Fatal("copy inherited original video ID")
	}
	// Replace the same path with a different inode while retaining byte length.
	if err := os.WriteFile(filepath.Join(f.root, "replacement.mov"), data, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(filepath.Join(f.root, "replacement.mov"), filepath.Join(f.root, current)); err != nil {
		t.Fatal(err)
	}
	changed := get(videoID)
	if changed.State != "needs_verification" || changed.CanVerify {
		t.Fatal("replacement used the old video", changed)
	}
	// A stopped watcher cannot pair this rename. Explicit same-object recovery
	// must retain the registered video ID and reject a late revision.
	controller.Close()
	recoveredName := "destination/offline-renamed.mov"
	if err := os.Rename(filepath.Join(f.root, copyName), filepath.Join(f.root, recoveredName)); err != nil {
		t.Fatal(err)
	}
	controller, err = monitor.New(policy, f.app.store)
	if err != nil {
		t.Fatal(err)
	}
	f.app.monitor = controller
	wait(func() bool {
		state, _ := controller.Status("test")
		return state.State == "watching" && !state.ReconciliationPending
	})
	newItem := candidate(recoveredName)
	inspect(newItem)
	copyView := get(copyID)
	if copyView.State != "needs_verification" {
		t.Fatal(copyView)
	}
	input, _ := json.Marshal(map[string]any{"root_id": "test", "candidate_id": newItem.ID, "version": newItem.Version, "mapping_revision": copyView.MappingRevision})
	status, body, _ = f.request("POST", "/api/v1/videos/"+copyID+"/relocate", f.key, string(input), nil)
	if status != 200 {
		t.Fatal(status, string(body))
	}
	recovered := get(copyID)
	if recovered.ID != copyID || recovered.AssetID == "" || recovered.Path != recoveredName || recovered.State != "tracked" {
		t.Fatal(recovered)
	}
	status, body, _ = f.request("POST", "/api/v1/videos/"+copyID+"/relocate", f.key, string(input), nil)
	if status != 409 {
		t.Fatal("old revision overwrote recovery", status, string(body))
	}
	wrong := candidate(current)
	inspect(wrong)
	input, _ = json.Marshal(map[string]any{"root_id": "test", "candidate_id": wrong.ID, "version": wrong.Version, "mapping_revision": recovered.MappingRevision})
	status, body, _ = f.request("POST", "/api/v1/videos/"+copyID+"/relocate", f.key, string(input), nil)
	if status != 409 || !bytes.Contains(body, []byte("video_source_mismatch")) {
		t.Fatal("different object recovered an old video ID", status, string(body))
	}
	if err := os.Remove(filepath.Join(f.root, recoveredName)); err != nil {
		t.Fatal(err)
	}
	wait(func() bool { return get(copyID).State == "missing" })
}
