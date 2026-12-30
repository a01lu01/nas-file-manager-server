package server

import (
	"encoding/json"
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

func TestGalleryManagementStandalone(t *testing.T) {
	f := newFixture(t)
	c := f.cfg.Snapshot()
	c.DataDirectory = filepath.Join(f.directory, "gallery-db")
	c.Principals[1].Grants = []config.Grant{{RootID: "test", Permissions: []string{"list", "read"}}}
	c.Galleries = []config.Gallery{{ID: "books", RootID: "test", Label: "Books", Directory: "books"}}
	c.Volumes = []config.Volume{{ID: "shelf", Label: "Shelf", Locations: []config.VolumeLocation{{RootID: "test", Directory: "books", Path: "Books"}}}}
	folder := filepath.Join(f.root, "books", "Series")
	if err := os.MkdirAll(folder, 0700); err != nil {
		t.Fatal(err)
	}
	add := func(name string) {
		file, err := os.Create(filepath.Join(folder, name))
		if err != nil {
			t.Fatal(err)
		}
		if err := jpeg.Encode(file, image.NewGray(image.Rect(0, 0, 32, 32)), nil); err != nil {
			t.Fatal(err)
		}
		if err := file.Close(); err != nil {
			t.Fatal(err)
		}
	}
	add("10.jpg")
	app, err := New(c, f.configPath)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { app.Close() })
	call := func(key, url, body string, code int, out any) *httptest.ResponseRecorder {
		t.Helper()
		method := "GET"
		if body != "" {
			method = "POST"
		}
		r := httptest.NewRequest(method, "/api/v1/"+url, strings.NewReader(body))
		r.Header.Set("Authorization", "Bearer "+key)
		w := httptest.NewRecorder()
		app.ServeHTTP(w, r)
		if w.Code != code {
			t.Fatalf("%s status %d: %.250s", url, w.Code, w.Body)
		}
		if out != nil {
			if err := json.Unmarshal(w.Body.Bytes(), out); err != nil {
				t.Fatal(err)
			}
		}
		return w
	}
	var cfg struct {
		Locations []galleryLocation `json:"gallery_locations"`
	}
	call(f.adminKey, "admin/settings", "", 200, &cfg)
	if len(cfg.Locations) != 1 || cfg.Locations[0].Base != "books" {
		t.Fatal(cfg)
	}
	const status = "admin/galleries/status"
	const clearCovers = "admin/galleries/clear-covers"
	call(f.key, status, "", 403, nil)
	call(f.key, clearCovers, `{"confirm":true}`, 403, nil)
	var info struct {
		Items []galleryStatusView
		Cache coverCacheUsage
	}
	call(f.adminKey, status, "", 200, &info)
	if len(info.Items) != 1 || info.Items[0].State != "idle" || info.Items[0].TaskNumber != "" {
		t.Fatal(info)
	}
	scan := func() galleryStatusView {
		call(f.adminKey, "galleries/books/scan", "{}", 202, nil)
		for deadline := time.Now().Add(4 * time.Second); time.Now().Before(deadline); {
			call(f.adminKey, status, "", 200, &info)
			if info.Items[0].State == "ready" {
				return info.Items[0]
			}
			time.Sleep(10 * time.Millisecond)
		}
		t.Fatal(info)
		return galleryStatusView{}
	}
	first := scan()
	if first.Albums != 1 || first.Images != 1 || !strings.HasPrefix(first.TaskNumber, "I") {
		t.Fatal(first)
	}
	var data struct{ Items []store.GalleryAlbum }
	call(f.adminKey, "gallery-albums", "", 200, &data)
	if len(data.Items) != 1 || data.Items[0].Cover != "10.jpg" || data.Items[0].CoverRevision == "" {
		t.Fatal(data)
	}
	old := data.Items[0]
	url := "galleries/books/albums/" + old.ID + "/cover"
	call(f.key, url, "", 404, nil)
	img := call(f.adminKey, url, "", 200, nil)
	if _, err := jpeg.Decode(img.Body); err != nil {
		t.Fatal(err)
	}
	call(f.adminKey, status, "", 200, &info)
	if info.Cache.Count != 1 || info.Cache.Bytes <= 0 || info.Items[0].TaskNumber != first.TaskNumber {
		t.Fatal(info)
	}
	call(f.adminKey, clearCovers, "{}", 400, nil)
	generation := app.coverCache.epoch()
	call(f.adminKey, clearCovers, `{"confirm":true}`, 200, nil)
	app.coverCache.remember("late", []byte("invalid"), generation)
	call(f.adminKey, status, "", 200, &info)
	if info.Cache.Count != 0 || info.Cache.Bytes != 0 {
		t.Fatal(info)
	}
	add("2.jpg")
	if err := os.WriteFile(filepath.Join(folder, "1.heic"), []byte("format handled by the reader"), 0600); err != nil {
		t.Fatal(err)
	}
	second := scan()
	if second.TaskNumber == first.TaskNumber || second.Images != 3 {
		t.Fatal(second)
	}
	call(f.adminKey, "gallery-albums", "", 200, &data)
	if len(data.Items) != 1 || data.Items[0].ID != old.ID || data.Items[0].Cover != "2.jpg" || data.Items[0].CoverRevision == old.CoverRevision {
		t.Fatal(data)
	}
}

func TestGalleryReconcileEventsAndAudit(t *testing.T) {
	f := newFixture(t)
	ctx := t.Context()
	now := time.Now()
	index := store.GalleryCheckpoint{UpdatedMS: now.UnixMilli(), FullMS: now.UnixMilli()}
	gallery := indexedGallery{Gallery: config.Gallery{RootID: "test", Directory: "books/series"}}
	plan := func(after time.Duration) galleryScan {
		task, err := f.app.planGalleryScan(ctx, gallery, index, false, now.Add(after))
		if err != nil {
			t.Fatal(err)
		}
		return task
	}
	if len(plan(9*time.Minute).dirs) != 0 || !plan(10 * time.Minute).dirs["."] {
		t.Fatal("unwatched audit")
	}
	gallery.MonitorRevision = "v1"
	if !plan(0).dirs["."] {
		t.Fatal("watch revision changed")
	}
	index.MonitorRevision = "v1"
	if len(plan(time.Hour).dirs) != 0 || !plan(6 * time.Hour).dirs["."] {
		t.Fatal("watch audit")
	}
	add := func(change store.MonitorChange) {
		change.RootID = "test"
		change.ID = store.ID()
		change.Revision = "v1"
		change.RunID = "scan"
		change.ObservedMS = now.UnixMilli()
		policy := config.FileMonitoring{}
		policy.Defaults()
		if _, err := f.app.store.SaveMonitorBatch(ctx, store.MonitorState{RootID: "test", Revision: "v1", RunID: "scan"}, nil, []store.MonitorChange{change}, policy); err != nil {
			t.Fatal(err)
		}
	}
	add(store.MonitorChange{Kind: "created", NewPath: "other/2.jpg"})
	if len(plan(0).dirs) != 0 {
		t.Fatal("unrelated sibling caused scan")
	}
	add(store.MonitorChange{Kind: "moved", OldPath: "books/series/a/2.jpg", NewPath: "books/series/b/1.jpg"})
	p := plan(0)
	if _, ok := p.dirs["a"]; !ok || p.dirs["a"] || len(p.dirs) != 2 || p.sequence == 0 {
		t.Fatal(p.dirs)
	}
	index.Sequence = p.sequence
	add(store.MonitorChange{Kind: "gap"})
	p = plan(0)
	if !p.dirs["."] {
		t.Fatal("pathless gap ignored")
	}
	index.Sequence = p.sequence
	add(store.MonitorChange{Kind: "moved", Directory: true, OldPath: "books", NewPath: "other"})
	if !plan(0).dirs["."] {
		t.Fatal("ancestor move ignored")
	}
}

func TestGallerySaveChecksScopedFolderAndSurvivesRestart(t *testing.T) {
	f := newFixture(t)
	c := f.cfg.Snapshot()
	c.DataDirectory = filepath.Join(f.directory, "admin-db")
	c.Principals[1].Grants = []config.Grant{{RootID: "test", Permissions: []string{"list", "read"}}}
	c.Volumes = []config.Volume{{ID: "vol", Label: "Volume", Locations: []config.VolumeLocation{{RootID: "test", Directory: "books", Path: "Library"}}}}
	for _, dir := range []string{"books/sub", "books2/sub"} {
		if err := os.MkdirAll(filepath.Join(f.root, dir), 0700); err != nil {
			t.Fatal(err)
		}
	}
	app, err := New(c, f.configPath)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if app != nil {
			app.Close()
		}
	})
	save := func(folder string) int {
		payload, err := json.Marshal(map[string]any{"revision": config.KeyHash(""), "settings": map[string]any{"galleries": []config.Gallery{{ID: "g-123456", Label: "History", RootID: "test", Directory: folder}}}})
		if err != nil {
			t.Fatal(err)
		}
		r := httptest.NewRequest("POST", "/api/v1/admin/settings", strings.NewReader(string(payload)))
		r.Header.Set("Authorization", "Bearer "+f.adminKey)
		w := httptest.NewRecorder()
		app.ServeHTTP(w, r)
		return w.Code
	}
	for _, invalid := range []string{"", "books2/sub", "books/not-existing", "books/.nfm-internal", "books/../books2"} {
		if status := save(invalid); status < 400 || status >= 500 {
			t.Fatal("unsafe or unavailable folder", invalid, status)
		}
	}
	if code := save("books/sub"); code != 200 {
		t.Fatal("save", code)
	}
	app.Close()
	app = nil
	next, err := New(c, f.configPath)
	if err != nil {
		t.Fatal(err)
	}
	defer next.Close()
	if len(next.config.Galleries) != 1 || next.config.Galleries[0].Directory != "books/sub" || next.config.Galleries[0].ID != "g-123456" {
		t.Fatal(next.config.Galleries)
	}
}
