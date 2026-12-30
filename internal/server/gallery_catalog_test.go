package server

import (
	"bytes"
	"encoding/json"
	"fmt"
	"image"
	"image/jpeg"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/a01lu01/nas-file-manager-server/internal/config"
	"github.com/a01lu01/nas-file-manager-server/internal/store"
)

func TestGalleryIndexFeedsScopedPageOrderAndReadingState(t *testing.T) {
	f := newFixture(t)
	c := f.cfg.Snapshot()
	c.DataDirectory = filepath.Join(f.directory, "catalog-db")
	c.Principals[1].Grants = []config.Grant{{RootID: "test", Permissions: []string{"list", "read"}}}
	c.Principals[2].Grants = nil
	c.FileMonitoring = &config.FileMonitoring{Roots: []config.MonitorRoot{{RootID: "test", OnDemand: true}}}
	c.FileMonitoring.Defaults()
	c.MediaVerification = &config.MediaVerification{Workers: []config.MediaVerificationWorker{
		{PrincipalID: "worker", RootIDs: []string{"test"}},
	}}
	c.Galleries = []config.Gallery{
		{ID: "books", Label: "Books", RootID: "test", Directory: "books"},
		{ID: "photos", Label: "Photos", RootID: "test", Directory: "photos"},
	}
	for _, directory := range []string{"books/Album 10", "books/Album 2", "photos/Trip", "outside/Private"} {
		dir := filepath.Join(f.root, directory)
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
		for _, name := range []string{"10.png", "2.png", "note.txt"} {
			if err := os.WriteFile(filepath.Join(dir, name), []byte("catalog fixture"), 0600); err != nil {
				t.Fatal(err)
			}
		}
	}
	app, err := New(c, f.configPath)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { app.Close() })
	call := func(method, endpoint, key, body string, status int, result any) {
		t.Helper()
		r := httptest.NewRequest(method, endpoint, strings.NewReader(body))
		r.Header.Set("Authorization", "Bearer "+key)
		w := httptest.NewRecorder()
		app.ServeHTTP(w, r)
		if w.Code != status {
			t.Fatalf("%s %s: status=%d want=%d (%s)", method, endpoint, w.Code, status, w.Body)
		}
		if result != nil {
			if err := json.Unmarshal(w.Body.Bytes(), result); err != nil {
				t.Fatal(err, w.Body.String())
			}
		}
	}
	type catalog struct {
		Items    []store.GalleryAlbum
		Statuses map[string]string
	}
	const endpoint = "/api/v1/gallery-albums"
	waitCatalog := func(key string) catalog {
		t.Helper()
		var result catalog
		for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); {
			call("GET", endpoint, key, "", 200, &result)
			if result.Statuses["books"] == "ready" && result.Statuses["photos"] == "ready" {
				return result
			}
			time.Sleep(10 * time.Millisecond)
		}
		t.Fatal(result)
		return catalog{}
	}
	first := waitCatalog(f.key)
	if len(first.Items) != 3 || first.Items[0].Name != "Album 2" || first.Items[1].Name != "Album 10" ||
		first.Items[0].Gallery != "books" || first.Items[0].Cover != "2.png" || first.Items[0].Pages != 2 {
		t.Fatal(first)
	}
	albumID := first.Items[0].ID
	reading := "/api/v1/galleries/books/albums/" + albumID + "/reading"
	call("POST", reading, f.key, "{\"page\":2,\"image\":\"10.png\",\"favorite\":true}", 200, nil)
	var favorites catalog
	call("GET", endpoint+"?favorite=1&sort=progress&direction=desc", f.key, "", 200, &favorites)
	if len(favorites.Items) != 1 || favorites.Items[0].ID != albumID || favorites.Items[0].Image != "10.png" || favorites.Items[0].Page != 2 {
		t.Fatal(favorites)
	}
	if favorites.Items[0].ReadMS == 0 {
		t.Fatal("reading revision was not returned")
	}
	var stale struct{ Reading store.GalleryReading }
	call("POST", reading, f.key, `{"page":1,"image":"2.png","base_read_ms":0}`, 409, &stale)
	if stale.Reading.Page != 2 || stale.Reading.ReadMS != favorites.Items[0].ReadMS {
		t.Fatal("stale reading update lost the current version", stale)
	}
	var reopened struct{ Reading store.GalleryReading }
	call("POST", reading, f.key, fmt.Sprintf(`{"page":1,"image":"2.png","base_read_ms":%d}`, stale.Reading.ReadMS), 200, &reopened)
	if reopened.Reading.Page != 1 || reopened.Reading.ReadMS <= stale.Reading.ReadMS || !reopened.Reading.Favorite {
		t.Fatal("a current device could not move backward", reopened)
	}
	waitCatalog(f.adminKey)
	call("GET", endpoint+"?favorite=1", f.adminKey, "", 200, &favorites)
	if len(favorites.Items) != 0 {
		t.Fatal(favorites)
	}
	var entries struct{ Items []struct{ Name string } }
	call("GET", "/api/v1/galleries/books/entries?path=Album%202", f.key, "", 200, &entries)
	if len(entries.Items) != 2 || entries.Items[0].Name != "2.png" || entries.Items[1].Name != "10.png" {
		t.Fatal(entries)
	}
	derived := "/api/v1/galleries/books/albums/" + albumID + "/derived-image?variant=cover"
	call("GET", derived, f.key, "", 202, nil)
	const workerRoute = "/api/v1/media-worker/gallery-images/"
	var lease struct {
		ID      string `json:"id"`
		Attempt string `json:"attempt_id"`
	}
	call("POST", workerRoute+"claim", f.key, "", 403, nil)
	call("POST", workerRoute+"claim", f.workerKey, "", 200, &lease)
	serve := func(method, target, key, attempt string, body []byte) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(method, target, bytes.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+key)
		req.Header.Set("X-NFM-Media-Attempt", attempt)
		recorder := httptest.NewRecorder()
		app.ServeHTTP(recorder, req)
		return recorder
	}
	source := workerRoute + lease.ID + "/source"
	if got := serve("GET", source, f.workerKey, lease.Attempt, nil); got.Code != 200 || got.Body.String() != "catalog fixture" {
		t.Fatal(got.Code, got.Body)
	}
	var resultJPEG bytes.Buffer
	if err := jpeg.Encode(&resultJPEG, image.NewRGBA(image.Rect(0, 0, 48, 96)), nil); err != nil {
		t.Fatal(err)
	}
	result := workerRoute + lease.ID + "/result"
	if got := serve("PUT", result, f.workerKey, lease.Attempt, resultJPEG.Bytes()); got.Code != 204 {
		t.Fatal(got.Code, got.Body)
	}
	preview := serve("GET", derived, f.key, "", nil)
	if preview.Code != 200 || preview.Header().Get("X-NFM-Image-Height") != "96" ||
		preview.Header().Get("Content-Type") != "image/jpeg" || !bytes.Equal(preview.Body.Bytes(), resultJPEG.Bytes()) {
		t.Fatal(preview.Code, preview.Header())
	}
	// An idle worker's existing long poll should wake for a different
	// derivative immediately and the first GET can receive its JPEG.
	claimed := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		claimed <- serve("POST", workerRoute+"claim?wait=4", f.workerKey, "", nil)
	}()
	deadline := time.Now().Add(2 * time.Second)
	for !app.imageTaskNotice.isWaiting("worker") && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	if !app.imageTaskNotice.isWaiting("worker") {
		t.Fatal("idle image worker did not enter its bounded wait")
	}
	readPage := strings.Replace(derived, "variant=cover", "variant=reading&name=2.png", 1)
	view := make(chan *httptest.ResponseRecorder, 1)
	start := time.Now()
	go func() { view <- serve("GET", readPage, f.key, "", nil) }()
	select {
	case got := <-claimed:
		if got.Code != 200 || json.Unmarshal(got.Body.Bytes(), &lease) != nil {
			t.Fatal(got.Code, got.Body)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("queued image did not wake the idle worker")
	}
	result = workerRoute + lease.ID + "/result"
	if got := serve("PUT", result, f.workerKey, lease.Attempt, resultJPEG.Bytes()); got.Code != 204 {
		t.Fatal(got.Code, got.Body)
	}
	if got := <-view; got.Code != 200 || !bytes.Equal(got.Body.Bytes(), resultJPEG.Bytes()) {
		t.Fatalf("first GET fell back at %s: %d %s", time.Since(start), got.Code, got.Body)
	}
	t.Logf("cold derivative from simulated idle worker: %s", time.Since(start))
	call("POST", workerRoute+"claim", f.workerKey, "", 204, nil)

	if err := os.Rename(filepath.Join(f.root, "books/Album 2"), filepath.Join(f.root, "books/Album 3")); err != nil {
		t.Fatal(err)
	}
	call("POST", "/api/v1/galleries/books/scan", f.key, "", 202, nil)
	reindexed := waitCatalog(f.key)
	if len(reindexed.Items) != 3 || reindexed.Items[0].Name != "Album 3" || reindexed.Items[0].ID != albumID || !reindexed.Items[0].Favorite {
		t.Fatal(reindexed)
	}
	call("GET", endpoint, f.workerKey, "", 200, &favorites)
	if len(favorites.Items) != 0 {
		t.Fatal(favorites)
	}
}
