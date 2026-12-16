package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func (f *fixture) register(name string, size int64, key string) uploadView {
	f.t.Helper()
	body, _ := json.Marshal(uploadRequest{RootID: "test", Path: name, Size: size})
	status, response, _ := f.request("POST", "/api/v1/uploads", f.key, string(body), map[string]string{"Idempotency-Key": key})
	if status != 201 && status != 200 {
		f.t.Fatal(status, string(response))
	}
	var upload uploadView
	if err := json.Unmarshal(response, &upload); err != nil {
		f.t.Fatal(err)
	}
	return upload
}

func TestUploadResumePublishAndIdempotency(t *testing.T) {
	f := newFixture(t)
	if err := os.WriteFile(filepath.Join(f.root, "video.mp4"), []byte("old"), 0600); err != nil {
		t.Fatal(err)
	}
	upload := f.register("video.mp4", 6, "upload-once-123")
	if again := f.register("video.mp4", 6, "upload-once-123"); again.ID != upload.ID {
		t.Fatal("duplicate upload")
	}
	endpoint := "/api/v1/uploads/" + upload.ID
	for _, chunk := range []struct{ offset, body string }{{"0", "abc"}, {"3", "def"}} {
		status, body, _ := f.request("PUT", endpoint+"/content?offset="+chunk.offset, f.key, chunk.body, nil)
		if status != 200 {
			t.Fatal(status, string(body))
		}
	}
	status, body, _ := f.request("GET", endpoint, f.key, "", nil)
	if status != 200 || !strings.Contains(string(body), `"received_bytes":6`) {
		t.Fatal(status, string(body))
	}
	status, body, _ = f.request("POST", endpoint+"/complete", f.key, "", nil)
	if status != 200 {
		t.Fatal(status, string(body))
	}
	var completed uploadView
	if err := json.Unmarshal(body, &completed); err != nil {
		t.Fatal(err)
	}
	if completed.State != "completed" || completed.FinalPath != "video (1).mp4" {
		t.Fatal(completed)
	}
	for _, action := range []string{"complete", "cancel"} {
		status, body, _ = f.request("POST", endpoint+"/"+action, f.key, "", nil)
		if status != 200 || !strings.Contains(string(body), `"state":"completed"`) {
			t.Fatal(status, string(body))
		}
	}
	actual, err := os.ReadFile(filepath.Join(f.root, completed.FinalPath))
	if err != nil || string(actual) != "abcdef" {
		t.Fatal(string(actual), err)
	}
	original, err := os.ReadFile(filepath.Join(f.root, "video.mp4"))
	if err != nil || string(original) != "old" {
		t.Fatal(string(original), err)
	}
	if _, err := os.Stat(filepath.Join(f.root, upload.TempPath)); !os.IsNotExist(err) {
		t.Fatal("temporary alias remains", err)
	}
}

func TestConcurrentAppendAndIncompleteCommit(t *testing.T) {
	f := newFixture(t)
	upload := f.register("target", 4, "concurrent-upload-123")
	endpoint := "/api/v1/uploads/" + upload.ID
	status, body, _ := f.request("POST", endpoint+"/complete", f.key, "", nil)
	if status != 409 || !strings.Contains(string(body), "upload_incomplete") {
		t.Fatal(status, string(body))
	}
	results := make(chan int, 2)
	for range 2 {
		go func() {
			request := httptest.NewRequest("PUT", endpoint+"/content?offset=0", strings.NewReader("ab"))
			request.Header.Set("Authorization", "Bearer "+f.key)
			response := httptest.NewRecorder()
			f.app.ServeHTTP(response, request)
			results <- response.Code
		}()
	}
	first, second := <-results, <-results
	if !((first == 200 && second == 409) || (first == 409 && second == 200)) {
		t.Fatal(first, second)
	}
	status, body, _ = f.request("PUT", endpoint+"/content?offset=2", f.key, "cd", nil)
	if status != 200 {
		t.Fatal(status, string(body))
	}
	status, body, _ = f.request("POST", endpoint+"/complete", f.key, "", nil)
	if status != 200 {
		t.Fatal(status, string(body))
	}
}

func TestUploadCleanupProtectsReplacedObject(t *testing.T) {
	f := newFixture(t)
	upload := f.register("target", 4, "cleanup-upload-123")
	temporary := filepath.Join(f.root, upload.TempPath)
	if err := os.Rename(temporary, filepath.Join(f.root, "owned-backup")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(temporary, []byte("foreign"), 0600); err != nil {
		t.Fatal(err)
	}
	status, body, _ := f.request("POST", "/api/v1/uploads/"+upload.ID+"/cancel", f.key, "", nil)
	if status != 409 || !strings.Contains(string(body), "upload_result_uncertain") {
		t.Fatal(status, string(body))
	}
	actual, err := os.ReadFile(temporary)
	if err != nil || string(actual) != "foreign" {
		t.Fatal(string(actual), err)
	}
	if _, err := os.Stat(filepath.Join(f.root, "owned-backup")); err != nil {
		t.Fatal(err)
	}
	status, _, _ = f.request("GET", "/api/v1/uploads/"+upload.ID, f.adminKey, "", nil)
	if status != 404 {
		t.Fatal("cross-owner upload access", status)
	}
}

func TestActiveUploadBlocksDirectoryDeleteAndCancelReleasesIt(t *testing.T) {
	f := newFixture(t)
	if err := os.Mkdir(filepath.Join(f.root, "folder"), 0700); err != nil {
		t.Fatal(err)
	}
	upload := f.register("folder/file", 4, "directory-upload-123")
	blocked := f.waitJob(f.submit("delete", "folder", "", "busy-delete-123").ID)
	if blocked.State != "failed" || blocked.ErrorCode != "active_transfer" {
		t.Fatal(blocked)
	}
	status, body, _ := f.request("POST", "/api/v1/uploads/"+upload.ID+"/cancel", f.key, "", nil)
	if status != http.StatusOK {
		t.Fatal(status, string(body))
	}
	deleted := f.waitJob(f.submit("delete", "folder", "", "after-upload-delete-123").ID)
	if deleted.State != "succeeded" {
		t.Fatal(deleted)
	}
}

func TestUploadRequiresExplicitSize(t *testing.T) {
	f := newFixture(t)
	for _, value := range []string{"", `,"size_bytes":null`, `,"size_bytes":-1`} {
		status, body, _ := f.request("POST", "/api/v1/uploads", f.key, `{"root_id":"test","path":"empty.txt"`+value+"}", map[string]string{"Idempotency-Key": "must-have-size"})
		if status != 400 || !strings.Contains(string(body), `"field":"size_bytes"`) {
			t.Fatal(status, string(body))
		}
	}
	if entries, err := os.ReadDir(f.root); err != nil || len(entries) > 0 {
		t.Fatal(entries, err)
	}
	upload := f.register("empty.txt", 0, "must-have-size")
	if status, body, _ := f.request("POST", "/api/v1/uploads/"+upload.ID+"/complete", f.key, "", nil); status != 200 || !strings.Contains(string(body), `"final_path":"empty.txt"`) {
		t.Fatal(status, string(body))
	}
}
