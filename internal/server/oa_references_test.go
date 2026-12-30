package server

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/a01lu01/nas-file-manager-server/internal/store"
)

func TestOAReferenceFollowsOnlyProvenObjects(t *testing.T) {
	f := withDirect(t)
	file := func(n string) string { return filepath.Join(f.root, n) }
	if err := os.Mkdir(file("甲"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file("甲/旧.txt"), []byte("one"), 0600); err != nil {
		t.Fatal(err)
	}
	root := f.app.roots["test"]
	start, e := root.Stat("甲/旧.txt")
	if e != nil {
		t.Fatal(e)
	}
	var ref store.OAReference
	for attempt := 0; attempt < 2; attempt++ {
		st, b, _ := f.request("POST", "/api/v1/oa/files", f.key, `{"root_id":"test","path":"甲/旧.txt","version":"`+start.Version+`"}`, nil)
		prev := ref.ID
		if st != 200 || json.Unmarshal(b, &ref) != nil || ref.ID == "" || prev != "" && prev != ref.ID {
			t.Fatal(st, string(b))
		}
	}
	route := "/api/v1/oa/files/" + ref.ID
	move := func(old, new string) {
		t.Helper()
		if err := os.Rename(file(old), file(new)); err != nil {
			t.Fatal(err)
		}
		info, err := root.Stat(new)
		if err != nil {
			t.Fatal(err)
		}
		if e := f.app.store.MoveReferences(context.Background(), store.MonitorChange{Kind: "moved", RootID: "test", Revision: root.Revision, OldPath: old, NewPath: new, DestinationIdentity: info.Identity, DestinationVersion: info.Version, Directory: info.Directory, ObservedMS: time.Now().UnixMilli()}); e != nil {
			t.Fatal(e)
		}
	}
	move("甲/旧.txt", "甲/新.txt")
	move("甲", "乙")
	move("乙/新.txt", "另.txt")
	if err := os.WriteFile(file("乙/新.txt"), []byte("two"), 0600); err != nil {
		t.Fatal(err)
	}
	f.http.Close()
	f.app.Close()
	app, e := New(f.cfg, f.configPath)
	if e != nil {
		t.Fatal(e)
	}
	defer app.Close()
	f.http = httptest.NewServer(app)
	defer f.http.Close()
	if st, b, _ := f.request("GET", route+"/content", f.key, "", nil); st != 200 || string(b) != "one" {
		t.Fatal(st, string(b))
	}
	if e = os.Rename(file("另.txt"), file("out.txt")); e != nil {
		t.Fatal(e)
	}
	if e = os.WriteFile(file("另.txt"), []byte("two"), 0600); e != nil {
		t.Fatal(e)
	}
	if st, b, _ := f.request("GET", route, f.key, "", nil); st != 200 || !strings.Contains(string(b), "needs_verification") || strings.Contains(string(b), "另.txt") {
		t.Fatal(st, string(b))
	}
	if st, b, _ := f.request("GET", route+"/content", f.key, "", nil); st != 412 && st != 409 {
		t.Fatal(st, string(b))
	}
	app.setCredentials(newFixture(t).cfg.Principals)
	if st, b, _ := f.request("GET", route, f.key, "", nil); st != 403 {
		t.Fatal(st, string(b))
	}
}
