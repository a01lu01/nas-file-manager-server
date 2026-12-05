package server

import (
	"encoding/json"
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
