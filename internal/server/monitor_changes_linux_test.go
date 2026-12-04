//go:build linux

package server

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/a01lu01/nas-file-manager-server/internal/config"
	"github.com/a01lu01/nas-file-manager-server/internal/files"
	"github.com/a01lu01/nas-file-manager-server/internal/monitor"
)

type hiddenHistoryDirectoryFS struct{ files.FileSystem }

func (f hiddenHistoryDirectoryFS) OpenFile(name string, flags int, mode os.FileMode) (files.File, error) {
	if name == "hidden" || strings.HasPrefix(name, "hidden/") {
		return nil, os.ErrPermission
	}
	return f.FileSystem.OpenFile(name, flags, mode)
}

func TestLinuxChangeHistoryRoutesAndCurrentParentAuthorization(t *testing.T) {
	f := newFixture(t)
	policy := &config.FileMonitoring{Roots: []config.MonitorRoot{{RootID: "test", Path: f.root}}, QuietSeconds: 1}
	policy.Defaults()
	f.app.monitor.Close()
	controller, err := monitor.New(policy, f.app.store)
	if err != nil {
		t.Fatal(err)
	}
	f.app.monitor = controller
	wait := func(condition func() bool) {
		t.Helper()
		deadline := time.Now().Add(10 * time.Second)
		for time.Now().Before(deadline) {
			if condition() {
				return
			}
			time.Sleep(50 * time.Millisecond)
		}
		t.Fatal("history condition timed out")
	}
	wait(func() bool { state, _ := controller.Status("test"); return state.State == "watching" })
	page := func() []monitorChangeView {
		t.Helper()
		status, body, _ := f.request("GET", "/api/v1/file-monitoring/changes?root=test", f.key, "", nil)
		if status != 200 || strings.Contains(string(body), f.root) || strings.Contains(string(body), "ParentIdentity") {
			t.Fatal(status, string(body))
		}
		var value struct {
			Changes []monitorChangeView `json:"changes"`
		}
		if err := json.Unmarshal(body, &value); err != nil {
			t.Fatal(err)
		}
		return value.Changes
	}
	os.WriteFile(filepath.Join(f.root, "first.mov"), []byte("x"), 0600)
	os.Rename(filepath.Join(f.root, "first.mov"), filepath.Join(f.root, "second.mov"))
	os.Rename(filepath.Join(f.root, "second.mov"), filepath.Join(f.root, "final.mov"))
	wait(func() bool {
		count := 0
		for _, item := range page() {
			if item.Kind == "renamed" && (item.OldPath == "first.mov" && item.NewPath == "second.mov" || item.OldPath == "second.mov" && item.NewPath == "final.mov") {
				count++
			}
		}
		return count == 2
	})
	os.Mkdir(filepath.Join(f.root, "folder"), 0700)
	wait(func() bool { state, _ := controller.Status("test"); return state.WatchCount == 2 })
	os.WriteFile(filepath.Join(f.root, "folder/inside.txt"), []byte("x"), 0600)
	os.Rename(filepath.Join(f.root, "folder"), filepath.Join(f.root, "renamed-folder"))
	wait(func() bool {
		for _, item := range page() {
			if item.Kind == "renamed" && item.Directory && item.OldPath == "folder" && item.NewPath == "renamed-folder" {
				return true
			}
		}
		return false
	})
	os.Mkdir(filepath.Join(f.root, "hidden"), 0700)
	wait(func() bool { state, _ := controller.Status("test"); return state.WatchCount == 3 })
	os.WriteFile(filepath.Join(f.root, "hidden/private.txt"), []byte("private"), 0600)
	os.Rename(filepath.Join(f.root, "hidden/private.txt"), filepath.Join(f.root, "hidden/renamed.txt"))
	wait(func() bool {
		for _, item := range page() {
			if item.NewPath == "hidden/renamed.txt" {
				return true
			}
		}
		return false
	})
	original := f.app.roots["test"].FS
	f.app.roots["test"].FS = hiddenHistoryDirectoryFS{original}
	for _, item := range page() {
		if strings.HasPrefix(item.OldPath, "hidden/") || strings.HasPrefix(item.NewPath, "hidden/") {
			t.Fatal("hidden parent disclosed", item)
		}
	}
	f.app.roots["test"].FS = monitorOpenFailureFS{original}
	status, body, _ := f.request("GET", "/api/v1/file-monitoring/changes?root=test", f.key, "", nil)
	f.app.roots["test"].FS = original
	if status != 504 {
		t.Fatal("history read failure was hidden", status, string(body))
	}
	status, body, _ = f.request("GET", "/api/v1/file-monitoring/changes?root=test&before=-1", f.key, "", nil)
	if status != 400 {
		t.Fatal(status, string(body))
	}
	f.cfg.Principals[0].Grants[0].Permissions = []string{"read"}
	f.app.setCredentials(f.cfg.Principals)
	status, body, _ = f.request("GET", "/api/v1/file-monitoring/changes?root=test", f.key, "", nil)
	if status != 403 {
		t.Fatal("history bypassed list permission", status, string(body))
	}
}
