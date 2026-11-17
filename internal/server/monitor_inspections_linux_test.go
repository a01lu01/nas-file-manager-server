//go:build linux

package server

import (
	"bytes"
	"context"
	"encoding/json"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/a01lu01/nas-file-manager-server/internal/config"
	"github.com/a01lu01/nas-file-manager-server/internal/files"
	"github.com/a01lu01/nas-file-manager-server/internal/media"
	"github.com/a01lu01/nas-file-manager-server/internal/monitor"
)

type inspectionTestFS struct {
	files.FileSystem
	reads      atomic.Int64
	closed     atomic.Int64
	beforeRead func() error
	denied     bool
}

type inspectionTestFile struct {
	files.File
	owner *inspectionTestFS
}

func (fs *inspectionTestFS) OpenFile(name string, flags int, mode os.FileMode) (files.File, error) {
	if fs.denied {
		return nil, os.ErrPermission
	}
	file, err := fs.FileSystem.OpenFile(name, flags, mode)
	if err != nil {
		return nil, err
	}
	return &inspectionTestFile{file, fs}, nil
}

func (file *inspectionTestFile) Read(data []byte) (int, error) {
	file.owner.reads.Add(1)
	if file.owner.beforeRead != nil {
		if err := file.owner.beforeRead(); err != nil {
			return 0, err
		}
	}
	return file.File.Read(data)
}

func (file *inspectionTestFile) Close() error {
	file.owner.closed.Add(1)
	return file.File.Close()
}

func TestLinuxHeaderInspectionThroughAuthenticatedRoutes(t *testing.T) {
	f := newFixture(t)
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
		t.Fatal("inspection route condition timed out")
	}
	wait(func() bool { state, _ := controller.Status("test"); return state.State == "watching" })
	var data bytes.Buffer
	if err := png.Encode(&data, image.NewRGBA(image.Rect(0, 0, 7, 9))); err != nil {
		t.Fatal(err)
	}
	name := filepath.Join(f.root, "picture-with-video-extension.mp4")
	if err := os.WriteFile(name, data.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	var item candidateView
	wait(func() bool {
		status, body, _ := f.request("GET", "/api/v1/file-monitoring/candidates?root=test", f.key, "", nil)
		if status != 200 {
			t.Fatal(status, string(body))
		}
		var page struct {
			Candidates []candidateView `json:"candidates"`
		}
		if err := json.Unmarshal(body, &page); err != nil {
			t.Fatal(err)
		}
		if len(page.Candidates) != 1 || page.Candidates[0].State != "awaiting_verification" || !page.Candidates[0].InspectionReady {
			return false
		}
		item = page.Candidates[0]
		return true
	})
	original := f.app.roots["test"].FS
	tracked := &inspectionTestFS{FileSystem: original}
	f.app.roots["test"].FS = tracked
	defer func() { f.app.roots["test"].FS = original }()
	endpoint := "/api/v1/file-monitoring/candidates/" + item.ID + "/inspect"
	body := `{"root_id":"test","version":"` + item.Version + `"}`
	status, response, _ := f.request("POST", endpoint, f.workerKey, body, nil)
	if status != 403 {
		t.Fatal(status, string(response))
	}
	status, response, _ = f.request("POST", endpoint, f.key, `{"root_id":"test","version":""}`, nil)
	if status != 400 {
		t.Fatal(status, string(response))
	}
	status, response, _ = f.request("POST", endpoint, f.key, `{"root_id":"test","version":"`+strings.Repeat("0", 64)+`"}`, nil)
	if status != 412 || tracked.reads.Load() != 0 {
		t.Fatal(status, string(response), tracked.reads.Load())
	}
	f.app.inspectionSlot <- struct{}{}
	status, response, _ = f.request("POST", endpoint, f.key, body, nil)
	<-f.app.inspectionSlot
	if status != 429 || tracked.reads.Load() != 0 {
		t.Fatal(status, string(response))
	}
	status, response, _ = f.request("POST", endpoint, f.key, body, nil)
	var result struct {
		Inspection inspectionView `json:"inspection"`
		Cached     bool           `json:"cached"`
	}
	if err := json.Unmarshal(response, &result); err != nil {
		t.Fatal(err)
	}
	if status != 200 || result.Cached || result.Inspection.MediaType != "image/png" || result.Inspection.Width != 7 || result.Inspection.Height != 9 || result.Inspection.BytesRead > media.MaxInspectionBytes {
		t.Fatal(status, string(response))
	}
	for _, private := range []string{f.root, "LocalVersion", "ReadVersion", "Identity"} {
		if strings.Contains(string(response), private) {
			t.Fatal("inspection leaked private fields", string(response))
		}
	}
	readCount := tracked.reads.Load()
	status, response, _ = f.request("POST", endpoint, f.key, body, nil)
	if err := json.Unmarshal(response, &result); err != nil {
		t.Fatal(err)
	}
	if status != 200 || !result.Cached || tracked.reads.Load() != readCount {
		t.Fatal("repeat inspection read content", status, string(response))
	}
	tracked.denied = true
	status, response, _ = f.request("POST", endpoint, f.key, body, nil)
	tracked.denied = false
	if status != 403 || tracked.reads.Load() != readCount {
		t.Fatal("cache bypassed current permission", status, string(response))
	}
	stored, err := f.app.store.GetMonitorCandidate(context.Background(), "test", policyRevision(controller), item.ID)
	if err != nil {
		t.Fatal(err)
	}
	// Invalidate the stored read-version so the next request exercises real I/O.
	stale := *stored.Inspection
	stale.ReadVersion = "old-read-version"
	if err := f.app.store.SaveMonitorInspection(context.Background(), stored, stale); err != nil {
		t.Fatal(err)
	}
	tracked.beforeRead = func() error { return context.Canceled }
	status, response, _ = f.request("POST", endpoint, f.key, body, nil)
	tracked.beforeRead = nil
	if status != 499 || len(f.app.inspectionSlot) != 0 {
		t.Fatal("cancelled inspection leaked its slot", status, string(response))
	}
	status, response, _ = f.request("POST", endpoint, f.key, body, nil)
	if status != 200 {
		t.Fatal("next inspection failed after cancellation", status, string(response))
	}
	stored, err = f.app.store.GetMonitorCandidate(context.Background(), "test", policyRevision(controller), item.ID)
	if err != nil {
		t.Fatal(err)
	}
	stale = *stored.Inspection
	stale.ReadVersion = "old-read-version"
	if err := f.app.store.SaveMonitorInspection(context.Background(), stored, stale); err != nil {
		t.Fatal(err)
	}
	tracked.beforeRead = func() error {
		file, err := os.OpenFile(name, os.O_APPEND|os.O_WRONLY, 0)
		if err != nil {
			return err
		}
		_, err = file.Write([]byte("changed while inspecting"))
		file.Close()
		return err
	}
	status, response, _ = f.request("POST", endpoint, f.key, body, nil)
	tracked.beforeRead = nil
	if status != 409 || len(f.app.inspectionSlot) != 0 {
		t.Fatal("changed file accepted", status, string(response))
	}
	status, response, _ = f.request("GET", "/api/v1/file-monitoring/candidates?root=test", f.key, "", nil)
	if status != 200 || strings.Contains(string(response), `"inspection"`) {
		t.Fatal("changed observation exposed stale inspection", status, string(response))
	}
	if tracked.closed.Load() < 5 {
		t.Fatal("inspection handles were not closed")
	}
}

func policyRevision(controller *monitor.Controller) string {
	state, _ := controller.Status("test")
	return state.Revision
}
