package server

import (
	"encoding/json"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/a01lu01/nas-file-manager-server/internal/store"
)

func (f *fixture) submit(kind, source, target, key string) store.Job {
	f.t.Helper()
	info, err := f.app.roots["test"].Stat(source)
	if err != nil {
		f.t.Fatal(err)
	}
	request := jobRequest{RootID: "test", Source: source, SourceVersion: info.Version}
	endpoint := "/api/v1/file-deletions"
	if kind == "copy" {
		request.TargetParent = "."
		request.TargetName = target
		endpoint = "/api/v1/file-copies"
	}
	body, _ := json.Marshal(request)
	status, response, _ := f.request("POST", endpoint, f.key, string(body), map[string]string{"Idempotency-Key": key})
	if status != 202 && status != 200 {
		f.t.Fatal(status, string(response))
	}
	var job store.Job
	if err := json.Unmarshal(response, &job); err != nil {
		f.t.Fatal(err)
	}
	return job
}

func (f *fixture) waitJob(id string) store.Job {
	f.t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		status, body, _ := f.request("GET", "/api/v1/jobs/"+id, f.key, "", nil)
		if status != 200 {
			f.t.Fatal(status, string(body))
		}
		var job store.Job
		if err := json.Unmarshal(body, &job); err != nil {
			f.t.Fatal(err)
		}
		if job.State != "queued" && job.State != "running" && job.State != "stopping" {
			return job
		}
		time.Sleep(10 * time.Millisecond)
	}
	f.t.Fatal("job did not reach a bounded result")
	return store.Job{}
}

func TestRecursiveCopyNoOverwriteAndDelete(t *testing.T) {
	f := newFixture(t)
	if err := os.MkdirAll(filepath.Join(f.root, "book", "empty"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(f.root, "book", "1.jpg"), []byte("picture"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(f.root, "copy"), 0700); err != nil {
		t.Fatal(err)
	}
	copy := f.submit("copy", "book", "copy", "copy-once-123")
	again := f.submit("copy", "book", "copy", "copy-once-123")
	if copy.ID != again.ID {
		t.Fatal("duplicate execution")
	}
	completed := f.waitJob(copy.ID)
	if completed.State != "succeeded" || completed.ConfirmedBytes != 7 {
		t.Fatal(completed, string(completed.Result))
	}
	var result jobResult
	if err := json.Unmarshal(completed.Result, &result); err != nil {
		t.Fatal(err)
	}
	if result.TargetPath != "copy (1)" {
		t.Fatal(result)
	}
	body, err := os.ReadFile(filepath.Join(f.root, "copy (1)", "1.jpg"))
	if err != nil || string(body) != "picture" {
		t.Fatal(string(body), err)
	}
	if info, err := os.Stat(filepath.Join(f.root, "copy (1)", "empty")); err != nil || !info.IsDir() {
		t.Fatal(info, err)
	}
	deleted := f.waitJob(f.submit("delete", "book", "", "delete-once-123").ID)
	if deleted.State != "succeeded" || deleted.ConfirmedBytes != 7 {
		t.Fatal(deleted, string(deleted.Result))
	}
	if _, err := os.Stat(filepath.Join(f.root, "book")); !os.IsNotExist(err) {
		t.Fatal("source still exists", err)
	}
	if _, err := os.Stat(filepath.Join(f.root, "copy (1)")); err != nil {
		t.Fatal(err)
	}
}

func TestCancellationWhileWaitingForRootReleasesWork(t *testing.T) {
	f := newFixture(t)
	if err := os.WriteFile(filepath.Join(f.root, "video.mp4"), []byte("source"), 0600); err != nil {
		t.Fatal(err)
	}
	f.app.rootSlots["test"] <- struct{}{}
	job := f.submit("delete", "video.mp4", "", "cancel-queued-123")
	status, body, _ := f.request("POST", "/api/v1/jobs/"+job.ID+"/cancel", f.key, "", nil)
	if status != 200 {
		t.Fatal(status, string(body))
	}
	<-f.app.rootSlots["test"]
	completed := f.waitJob(job.ID)
	if completed.State != "stopped" || completed.ConfirmedItems != 0 {
		t.Fatal(completed)
	}
	if _, err := os.Stat(filepath.Join(f.root, "video.mp4")); err != nil {
		t.Fatal(err)
	}
	completed = f.waitJob(f.submit("copy", "video.mp4", "second.mp4", "after-cancel-123").ID)
	if completed.State != "succeeded" {
		t.Fatal(completed)
	}
}

func TestStaleSourceVersionAndJobOwnership(t *testing.T) {
	f := newFixture(t)
	if err := os.WriteFile(filepath.Join(f.root, "file"), []byte("original"), 0600); err != nil {
		t.Fatal(err)
	}
	info, err := f.app.roots["test"].Stat("file")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(f.root, "file"), []byte("new value"), 0600); err != nil {
		t.Fatal(err)
	}
	body, _ := json.Marshal(jobRequest{RootID: "test", Source: "file", SourceVersion: info.Version})
	status, response, _ := f.request("POST", "/api/v1/file-deletions", f.key, string(body), map[string]string{"Idempotency-Key": "stale-source-123"})
	if status != 202 {
		t.Fatal(status, string(response))
	}
	var job store.Job
	if err := json.Unmarshal(response, &job); err != nil {
		t.Fatal(err)
	}
	completed := f.waitJob(job.ID)
	if completed.State != "failed" || completed.ErrorCode != "source_changed" {
		t.Fatal(completed)
	}
	status, _, _ = f.request("GET", "/api/v1/jobs/"+job.ID, f.adminKey, "", nil)
	if status != 404 {
		t.Fatal("cross-owner job access", status)
	}
	actual, err := os.ReadFile(filepath.Join(f.root, "file"))
	if err != nil || string(actual) != "new value" {
		t.Fatal(string(actual), err)
	}
}

func TestFailedDeleteRestoresRemainingObjects(t *testing.T) {
	f := newFixture(t)
	if err := os.Mkdir(filepath.Join(f.root, "folder"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(f.root, "folder", "normal"), []byte("data"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Mkfifo(filepath.Join(f.root, "folder", "fifo"), 0600); err != nil {
		t.Fatal(err)
	}
	completed := f.waitJob(f.submit("delete", "folder", "", "partial-delete-123").ID)
	if completed.State != "partial" && completed.State != "failed" {
		t.Fatal(completed)
	}
	var result jobResult
	if err := json.Unmarshal(completed.Result, &result); err != nil {
		t.Fatal(err)
	}
	if completed.ErrorCode != "unsupported_file_type" || !result.RemainingRestored || result.StagedPath != "" {
		t.Fatal(completed, result)
	}
	if _, err := os.Lstat(filepath.Join(f.root, "folder", "fifo")); err != nil {
		t.Fatal(err)
	}
}
