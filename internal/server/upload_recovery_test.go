package server

import (
	"context"
	"encoding/json"
	"os"
	"path"
	"path/filepath"
	"testing"

	"github.com/a01lu01/nas-file-manager-server/internal/files"
	"github.com/a01lu01/nas-file-manager-server/internal/store"
)

func TestUploadRecoveryBeforeStagingRename(t *testing.T) {
	f := newFixture(t)
	upload := f.register("movie.mp4", 4, "recover-stage-123")
	endpoint := "/api/v1/uploads/" + upload.ID
	status, body, _ := f.request("PUT", endpoint+"/content?offset=0", f.key, "data", nil)
	if status != 200 {
		t.Fatal(status, string(body))
	}
	u, err := f.app.store.GetUpload(context.Background(), upload.ID, "oa")
	if err != nil {
		t.Fatal(err)
	}
	root := f.app.roots["test"]
	directory, err := root.PrepareInternal("commits", store.ID())
	if err != nil {
		t.Fatal(err)
	}
	u.TempPath = path.Join(directory, "content")
	u.State = "committing"
	if err = f.app.persistUpload(&u); err != nil {
		t.Fatal(err)
	}
	status, body, _ = f.request("POST", endpoint+"/complete", f.key, "", nil)
	if status != 200 {
		t.Fatal(status, string(body))
	}
	actual, err := os.ReadFile(filepath.Join(f.root, "movie.mp4"))
	if err != nil || string(actual) != "data" {
		t.Fatal(string(actual), err)
	}
}

func TestUploadRecoveryAfterPublicationAndCancellation(t *testing.T) {
	f := newFixture(t)
	upload := f.register("movie.mp4", 4, "recover-publish-123")
	endpoint := "/api/v1/uploads/" + upload.ID
	status, body, _ := f.request("PUT", endpoint+"/content?offset=0", f.key, "data", nil)
	if status != 200 {
		t.Fatal(status, string(body))
	}
	u, err := f.app.store.GetUpload(context.Background(), upload.ID, "oa")
	if err != nil {
		t.Fatal(err)
	}
	u.State = "committing"
	u.FinalPath = "movie.mp4"
	if err = f.app.persistUpload(&u); err != nil {
		t.Fatal(err)
	}
	if err = f.app.roots["test"].RenameExclusive(u.TempPath, u.FinalPath); err != nil {
		t.Fatal(err)
	}
	status, body, _ = f.request("POST", endpoint+"/cancel", f.key, "", nil)
	if status != 200 {
		t.Fatal(status, string(body))
	}
	var view uploadView
	if err = json.Unmarshal(body, &view); err != nil {
		t.Fatal(err)
	}
	if view.State != "completed" {
		t.Fatal(view)
	}
	actual, err := os.ReadFile(filepath.Join(f.root, "movie.mp4"))
	if err != nil || string(actual) != "data" {
		t.Fatal(string(actual), err)
	}
}

func TestCancelRecoveryBeforeAnyPublication(t *testing.T) {
	f := newFixture(t)
	upload := f.register("movie.mp4", 4, "cancel-commit-123")
	endpoint := "/api/v1/uploads/" + upload.ID
	status, body, _ := f.request("PUT", endpoint+"/content?offset=0", f.key, "data", nil)
	if status != 200 {
		t.Fatal(status, string(body))
	}
	u, err := f.app.store.GetUpload(context.Background(), upload.ID, "oa")
	if err != nil {
		t.Fatal(err)
	}
	directory, err := f.app.roots["test"].PrepareInternal("commits", store.ID())
	if err != nil {
		t.Fatal(err)
	}
	u.TempPath = path.Join(directory, "content")
	u.State = "committing"
	if err = f.app.persistUpload(&u); err != nil {
		t.Fatal(err)
	}
	status, body, _ = f.request("POST", endpoint+"/cancel", f.key, "", nil)
	if status != 200 {
		t.Fatal(status, string(body))
	}
	if _, err := os.Stat(filepath.Join(f.root, "movie.mp4")); !os.IsNotExist(err) {
		t.Fatal("cancel published a new file", err)
	}
	if _, err := os.Stat(filepath.Join(f.root, path.Dir(upload.Path), files.UploadPrefix+upload.ID+".uploading")); !os.IsNotExist(err) {
		t.Fatal("cancel left original upload", err)
	}
}
