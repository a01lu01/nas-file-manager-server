package server

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/a01lu01/nas-file-manager-server/internal/store"
)

func checkOACollectAndArchive(t *testing.T, f *fixture, id, dir string) {
	invoke := func(method, route string, v any, code int) []byte {
		t.Helper()
		var body string
		if v != nil {
			b, _ := json.Marshal(v)
			body = string(b)
		}
		st, data, _ := f.request(method, "/api/v1/"+route, f.key, body, nil)
		if st != code {
			t.Fatalf("%s %d: %.200s", route, st, data)
		}
		return data
	}
	mkdir := func(name string, want int) {
		invoke("POST", "directories", map[string]string{"root_id": id, "path": name}, want)
	}
	mkdir("资料", 201)
	mkdir("资料/缺失/子目录", 404)
	mkdir("资料/空目录", 201)
	mkdir("资料/部门", 201)
	mkdir("资料/部门", 409)
	payloadBytes, _ := json.Marshal(uploadRequest{RootID: id, Path: "资料/部门/upload.txt", Size: 6})
	st, data, _ := f.request("POST", "/api/v1/uploads", f.key, string(payloadBytes), map[string]string{"Idempotency-Key": "oa-upload-demo"})
	var up uploadView
	if st != 201 || json.Unmarshal(data, &up) != nil {
		t.Fatal(st, string(data))
	}
	api := "/api/v1/uploads/" + up.ID
	if st, b, _ := f.request("PUT", api+"/content?offset=0", f.key, "review", nil); st != 200 {
		t.Fatal(st, string(b))
	}
	invoke("POST", "uploads/"+up.ID+"/complete", nil, 200)
	r := f.app.roots[id]
	before, err := r.Stat("资料/部门/upload.txt")
	if err != nil {
		t.Fatal(err)
	}
	payload, _ := json.Marshal(jobRequest{RootID: id, Source: "资料/部门/upload.txt", SourceVersion: before.Version, TargetParent: "资料/部门", TargetName: "报告.txt"})
	var submitted store.Job
	for i := 0; i < 2; i++ {
		st, b, _ := f.request("POST", "/api/v1/file-moves", f.key, string(payload), map[string]string{"Idempotency-Key": "oa-rename-same-dir"})
		var j store.Job
		if (st != 200 && st != 202) || json.Unmarshal(b, &j) != nil || j.ID == "" || i > 0 && submitted.ID != j.ID {
			t.Fatal(st, string(b))
		}
		submitted = j
		if done := f.waitJob(j.ID); done.State != "succeeded" {
			t.Fatal(done)
		}
	}
	for _, name := range []string{"报告1.TXT", "报告2.txt", "x.txt", ".nfm-forbidden", "#recycle", ".nfm-upload-temp", "incomplete.uploading"} {
		if e := os.WriteFile(filepath.Join(dir, "资料", name), []byte("sample"), 0600); e != nil {
			t.Fatal(e)
		}
	}
	if e := os.Symlink(f.configPath, filepath.Join(dir, "资料", "link")); e != nil {
		t.Fatal(e)
	}
	first := string(invoke("GET", "files?root="+id+"&path=资料&type=file&q=报告&limit=1", nil, 200))
	if !strings.Contains(first, "报告1.TXT") || strings.Contains(first, "报告2.txt") {
		t.Fatal(first)
	}
	next := string(invoke("GET", "files?root="+id+"&path=资料&type=file&q=.txt&limit=1&after=报告1.TXT", nil, 200))
	if !strings.Contains(next, "报告2.txt") {
		t.Fatal(next)
	}
	if b := string(invoke("GET", "files?root="+id+"&path=资料&type=directory&q=报告", nil, 200)); !strings.Contains(b, `"items":[]`) {
		t.Fatal(b)
	}
	invoke("GET", "files?root="+id+"&type=x", nil, 400)
	invoke("GET", "files/search?root="+id+"&path=..", nil, 400)
	search := "files/search?root=" + id + "&path=资料&q=报告&type=file&limit=1"
	seen := map[string]bool{}
	cursor := ""
	for range 10 {
		var page struct {
			Items []treeItem
			Next  string `json:"next_cursor"`
			More  bool
		}
		b := invoke("GET", search+"&cursor="+cursor, nil, 200)
		if json.Unmarshal(b, &page) != nil || len(page.Items) > 1 {
			t.Fatal(string(b))
		}
		for _, item := range page.Items {
			if seen[item.Path] {
				t.Fatal("repeated")
			}
			seen[item.Path] = true
		}
		if cursor != "" {
			invoke("GET", search+"&cursor="+cursor, nil, 412)
		}
		if !page.More {
			break
		}
		cursor = url.QueryEscape(page.Next)
		invoke("GET", "files/search?root="+id+"&cursor="+cursor, nil, 412)
	}
	if len(seen) != 3 || !seen["资料/部门/报告.txt"] {
		t.Fatal(seen)
	}
	archive := "files/archive?root=" + id + "&path=资料"
	body := invoke("GET", archive, nil, 200)
	z, e := zip.NewReader(bytes.NewReader(body), int64(len(body)))
	if e != nil {
		t.Fatal(e)
	}
	got := map[string]string{}
	for _, entry := range z.File {
		f, e := entry.Open()
		if e != nil {
			t.Fatal(e)
		}
		b, e := io.ReadAll(f)
		f.Close()
		if e != nil {
			t.Fatal(e)
		}
		got[entry.Name] = string(b)
	}
	if _, ok := got["空目录/"]; !ok || got["部门/报告.txt"] != "review" || len(got) != 6 {
		t.Fatal(got)
	}
}
func TestOATreeInterruptions(t *testing.T) {
	f := newFixture(t)
	r := f.app.roots["test"]
	if e := os.WriteFile(filepath.Join(f.root, "a"), bytes.Repeat([]byte("x"), 300000), 0600); e != nil {
		t.Fatal(e)
	}
	st, e := r.Stat("a")
	if e != nil {
		t.Fatal(e)
	}
	item := treeItem{st, "a"}
	for _, mode := range []string{"stop", "revoke", "changed", "large"} {
		w := httptest.NewRecorder()
		req := httptest.NewRequest("GET", "/", nil)
		ctx, cancel := context.WithCancel(req.Context())
		n := 0
		if mode == "large" {
			item.Size = 2<<30 + 1
		}
		if mode == "changed" {
			item.Version = "stale"
		}
		streamTreeZip(w, req.WithContext(ctx), r, []treeItem{item}, ".", func() bool {
			n++
			if mode == "stop" && n == 3 {
				cancel()
			}
			return mode != "revoke" || n <= 3
		})
		cancel()
		if mode == "large" && w.Code != 413 {
			t.Fatal(w.Code)
		}
		if _, e := zip.NewReader(bytes.NewReader(w.Body.Bytes()), int64(w.Body.Len())); e == nil {
			t.Fatal("valid archive after interruption", mode)
		}
	}
}
