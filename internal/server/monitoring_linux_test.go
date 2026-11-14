//go:build linux

package server

import (
	"context"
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

type monitorOpenFailureFS struct{ files.FileSystem }

func (f monitorOpenFailureFS) OpenFile(string, int, os.FileMode) (files.File, error) {
	return nil, context.DeadlineExceeded
}

func TestLinuxMonitoringThroughAuthenticatedRoutes(t *testing.T) {
	f := newFixture(t, eventPolicy(100))
	os.WriteFile(filepath.Join(f.root, "historical.mp4"), []byte("old"), 0600)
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
		deadline := time.Now().Add(10 * time.Second)
		for time.Now().Before(deadline) {
			if check() {
				return
			}
			time.Sleep(50 * time.Millisecond)
		}
		t.Fatal("monitor route condition timed out")
	}
	wait(func() bool { state, _ := controller.Status("test"); return state.State == "watching" })
	page := func() []candidateView {
		t.Helper()
		status, body, _ := f.request("GET", "/api/v1/file-monitoring/candidates?root=test", f.key, "", nil)
		if status != 200 || strings.Contains(string(body), f.root) || strings.Contains(string(body), "private payload") {
			t.Fatal(status, string(body))
		}
		var result struct {
			Candidates []candidateView `json:"candidates"`
		}
		if err := json.Unmarshal(body, &result); err != nil {
			t.Fatal(err)
		}
		return result.Candidates
	}
	if len(page()) != 0 {
		t.Fatal("initial registration imported historical files")
	}
	os.WriteFile(filepath.Join(f.root, "direct.mp4"), []byte("private payload"), 0600)
	var identity string
	wait(func() bool {
		items := page()
		if len(items) != 1 || items[0].State != "awaiting_verification" {
			return false
		}
		identity = items[0].ID
		return items[0].Uploader == "unknown"
	})
	os.Rename(filepath.Join(f.root, "direct.mp4"), filepath.Join(f.root, "renamed.mp4"))
	wait(func() bool {
		items := page()
		return len(items) == 1 && items[0].Path == "renamed.mp4" && items[0].ID == identity
	})
	os.WriteFile(filepath.Join(f.root, "replacement"), []byte("new"), 0600)
	os.Rename(filepath.Join(f.root, "replacement"), filepath.Join(f.root, "renamed.mp4"))
	for _, item := range page() {
		if item.Path == "renamed.mp4" && item.ID == identity {
			t.Fatal("replaced object retained the old candidate identity")
		}
	}
	u := f.register("confirmed.mp4", 3, "monitor-confirmed-upload")
	endpoint := "/api/v1/uploads/" + u.ID
	status, body, _ := f.request("PUT", endpoint+"/content?offset=0", f.key, "abc", nil)
	if status != 200 {
		t.Fatal(status, string(body))
	}
	status, body, _ = f.request("POST", endpoint+"/complete", f.key, "{}", nil)
	if status != 200 {
		t.Fatal(status, string(body))
	}
	wait(func() bool {
		for _, item := range page() {
			if item.Path == "confirmed.mp4" {
				return item.State == "confirmed_upload" && item.Uploader == "current_account"
			}
		}
		return false
	})
	original := f.app.roots["test"].FS
	f.app.roots["test"].FS = monitorOpenFailureFS{original}
	status, body, _ = f.request("GET", "/api/v1/file-monitoring/candidates?root=test", f.key, "", nil)
	f.app.roots["test"].FS = original
	if status != 504 || !strings.Contains(string(body), `"timeout"`) {
		t.Fatal("NAS read failure was hidden as an empty page", status, string(body))
	}
	status, body, _ = f.request("GET", "/api/v1/file-monitoring/candidates?root=test", f.workerKey, "", nil)
	if status != 403 {
		t.Fatal(status, string(body))
	}
}
