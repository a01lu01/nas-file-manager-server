//go:build linux

package server

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/a01lu01/nas-file-manager-server/internal/config"
	"github.com/a01lu01/nas-file-manager-server/internal/files"
	"github.com/a01lu01/nas-file-manager-server/internal/monitor"
)

type recordingReadFS struct {
	files.FileSystem
	reads atomic.Int64
}

type recordingReadFile struct {
	files.File
	reads *atomic.Int64
}

func (f *recordingReadFS) OpenFile(name string, flag int, mode os.FileMode) (files.File, error) {
	if name == "private.mov" {
		return nil, os.ErrPermission
	}
	file, err := f.FileSystem.OpenFile(name, flag, mode)
	if err != nil {
		return nil, err
	}
	return recordingReadFile{File: file, reads: &f.reads}, nil
}

func (f recordingReadFile) Read(buffer []byte) (int, error) {
	f.reads.Add(1)
	return 0, errors.New("recording discovery must not read content")
}

func TestLinuxRecordingDiscoveryAndScopedSourceLookup(t *testing.T) {
	f := newFixture(t)
	policy := &config.FileMonitoring{
		Roots: []config.MonitorRoot{{
			RootID: "test", Path: f.root,
			VideoRegistration: &config.VideoRegistration{OutputSuffixes: []string{"-1", "_压缩", "_1"}},
		}},
		QuietSeconds: 300,
	}
	policy.Defaults()
	f.app.monitor.Close()
	controller, err := monitor.New(policy, f.app.store)
	if err != nil {
		t.Fatal(err)
	}
	f.app.monitor = controller
	f.app.config.FileMonitoring = policy
	root := f.app.roots["test"]
	spy := &recordingReadFS{FileSystem: root.FS}
	root.FS = spy

	await := func(check func() bool) {
		t.Helper()
		deadline := time.Now().Add(10 * time.Second)
		for time.Now().Before(deadline) {
			if check() {
				return
			}
			time.Sleep(50 * time.Millisecond)
		}
		t.Fatal("timed out waiting for recording observations")
	}
	await(func() bool { state, _ := controller.Status("test"); return state.State == "watching" })
	if err := os.Mkdir(filepath.Join(f.root, "other"), 0700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"lesson.mov", "lesson-1.mov", "lesson-1.MP4", "other/lesson.mov", "private.mov", "private_1.mp4", "lesson.MOV.uploading", "no-extension"} {
		if err := os.WriteFile(filepath.Join(f.root, name), []byte("not a video container"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	writer, err := os.Create(filepath.Join(f.root, "writing.mov"))
	if err != nil {
		t.Fatal(err)
	}
	defer writer.Close()
	if _, err := writer.WriteString("unfinished write"); err != nil {
		t.Fatal(err)
	}

	const endpoint = "/api/v1/file-monitoring/candidates?root=test"
	page := func(query string) map[string]candidateView {
		t.Helper()
		status, body, _ := f.request("GET", endpoint+query, f.key, "", nil)
		if status != 200 {
			t.Fatal(status, string(body))
		}
		var result struct {
			Candidates []candidateView `json:"candidates"`
		}
		if err := json.Unmarshal(body, &result); err != nil {
			t.Fatal(err)
		}
		resultByPath := make(map[string]candidateView, len(result.Candidates))
		for _, item := range result.Candidates {
			resultByPath[item.Path] = item
		}
		return resultByPath
	}

	var entries map[string]candidateView
	await(func() bool {
		entries = page("")
		return entries["writing.mov"].RecordingID != "" && entries["lesson.mov"].RecordingID != "" &&
			entries["lesson-1.mov"].RecordingID != "" && entries["lesson-1.MP4"].RecordingID != "" &&
			entries["private_1.mp4"].RecordingID != "" && entries["lesson.MOV.uploading"].ID != "" && entries["no-extension"].ID != ""
	})
	writing := entries["writing.mov"]
	if writing.State != "writing" || writing.InspectionReady || writing.Inspection != nil || writing.VideoID != "" {
		t.Fatal("discovery was confused with validation or publishing", writing)
	}
	if entries["lesson.MOV.uploading"].RecordingID != "" || entries["no-extension"].RecordingID != "" {
		t.Fatal("temporary and extensionless files must remain unregistered")
	}
	query := "&recording_output_id="
	matches := page(query + entries["lesson-1.MP4"].ID)
	if len(matches) != 2 || matches["lesson.mov"].RecordingID != entries["lesson.mov"].RecordingID ||
		matches["lesson-1.mov"].RecordingID != entries["lesson-1.mov"].RecordingID {
		t.Fatal("expected two possible sources in the output directory", matches)
	}
	if hidden := page(query + entries["private_1.mp4"].ID); len(hidden) != 0 {
		t.Fatal("returned unreadable source", hidden)
	}
	status, body, _ := f.request("GET", endpoint+query+strings.Repeat("0", 64), f.key, "", nil)
	if status != 404 {
		t.Fatal("a stale output must not return source metadata", status, string(body))
	}
	if _, err := writer.WriteString(" more output"); err != nil {
		t.Fatal(err)
	}
	await(func() bool {
		update := page("")["writing.mov"]
		return update.Size > writing.Size && update.RecordingID == writing.RecordingID
	})
	if err := os.Rename(filepath.Join(f.root, "lesson.mov"), filepath.Join(f.root, "renamed.mov")); err != nil {
		t.Fatal(err)
	}
	await(func() bool {
		return page("")["renamed.mov"].RecordingID == entries["lesson.mov"].RecordingID
	})
	matches = page(query + entries["lesson-1.MP4"].ID)
	if len(matches) != 1 || matches["lesson-1.mov"].RecordingID == "" || spy.reads.Load() != 0 {
		t.Fatal("renamed sources must be re-evaluated without reading content", matches, spy.reads.Load())
	}
}
