package server

import (
	"bytes"
	"encoding/json"
	"fmt"
	"image"
	"image/jpeg"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/a01lu01/nas-file-manager-server/internal/config"
)

// Exercise the same HTTP preflight and queue as the file browser. The node
// has no static root, and the owner has no general upload or jobs permission.
func TestHEIFFourOnFollowedDirectory(t *testing.T) {
	f, h, _ := nodeFixture(t)
	cfg := f.cfg.Snapshot()
	cfg.Principals[1].Grants = []config.Grant{{RootID: "test", Permissions: []string{"read", "list", config.VideoManage}}}
	cfg.Principals[2].Grants = nil
	f.app.setCredentials(cfg.Principals)
	f.app.config.MediaVerification.Workers[0].RootIDs = nil
	f.app.config.MediaVerification.Workers[0].FollowMediaWatches = true
	f.app.config.FileMonitoring = &config.FileMonitoring{Roots: []config.MonitorRoot{{RootID: "test", ManagedWatch: true, OnDemand: true}}}
	f.app.storageWatches = []watchStatus{{StorageWatch: config.StorageWatch{Media: true, MediaDirectory: "photos", DisableMonitoring: true, DisableEncoding: true}, MediaReadable: true, ResolvedID: "test", ActiveMedia: true}}
	h.HEIF = true
	var reply nodeReply
	if err := json.Unmarshal(nodeCall(t, f, nodeURL, f.workerKey, h, 200, nil), &reply); err != nil {
		t.Fatal(err)
	}
	call := func(m, p, k string, b []byte, headers map[string]string, want int) []byte {
		t.Helper()
		code, body, _ := f.request(m, "/api/v1/"+p, k, string(b), headers)
		if code != want {
			t.Fatalf("%s %s got %d, want %d: %.230s", m, p, code, want, body)
		}
		return body
	}
	for dir, allowed := range map[string]bool{"photos": true, "private": false} {
		b := call("GET", "files/media-encode/options?root=test&directory="+dir, f.adminKey, nil, nil, 200)
		var view struct {
			HEIF  bool `json:"heif_allowed"`
			Video bool `json:"video_allowed"`
		}
		if json.Unmarshal(b, &view) != nil || view.HEIF != allowed || view.Video {
			t.Fatal(string(b))
		}
	}
	if err := os.Mkdir(filepath.Join(f.root, "photos"), 0700); err != nil {
		t.Fatal(err)
	}
	type pair struct {
		src, out []byte
		path     string
	}
	cases := map[string]pair{}
	for i := 1; i <= 4; i++ {
		name := fmt.Sprintf("photos/case%d.heic", i)
		src := []byte("synthetic-source-" + name)
		var buf bytes.Buffer
		if err := jpeg.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 10+i, 8)), nil); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(f.root, name), src, 0600); err != nil {
			t.Fatal(err)
		}
		st, err := f.app.roots["test"].Stat(name)
		if err != nil {
			t.Fatal(err)
		}
		payload, _ := json.Marshal(map[string]any{"root_id": "test", "path": name, "version": st.Version})
		headers := map[string]string{"Idempotency-Key": "check-" + name}
		var d struct{ ID string }
		body := call("POST", "files/heif-export", f.adminKey, payload, headers, 202)
		if json.Unmarshal(body, &d) != nil || d.ID == "" {
			t.Fatal(string(body))
		}
		cases[d.ID] = pair{src, buf.Bytes(), name}
	}
	if len(cases) != 4 {
		t.Fatal("tasks coalesced")
	}
	prefix := "media-worker/gallery-images/"
	numbers := map[string]bool{}
	for range 4 {
		headers := map[string]string{"X-NFM-Node-ID": reply.NodeID, "X-NFM-Work-Bytes": "1048576", "X-NFM-Task-Kinds": "heif"}
		b := call("POST", prefix+"claim?heif=1", f.workerKey, nil, headers, 200)
		var d struct {
			ID      string
			Attempt string `json:"attempt_id"`
			Number  string `json:"task_number"`
		}
		if json.Unmarshal(b, &d) != nil || d.Attempt == "" || d.Number == "" || numbers[d.Number] {
			t.Fatal(string(b))
		}
		numbers[d.Number] = true
		item := cases[d.ID]
		headers["X-NFM-Media-Attempt"] = d.Attempt
		if actual := call("GET", prefix+d.ID+"/source", f.workerKey, nil, headers, 200); !bytes.Equal(actual, item.src) {
			t.Fatal("wrong image")
		}
		call("PUT", prefix+d.ID+"/result", f.workerKey, item.out, headers, 204)
	}
	for _, item := range cases {
		target := filepath.Join(f.root, strings.TrimSuffix(item.path, ".heic")+".jpg")
		end := time.Now().Add(4 * time.Second)
		for {
			if b, err := os.ReadFile(target); err == nil && bytes.Equal(b, item.out) {
				break
			}
			if time.Now().After(end) {
				t.Fatalf("missing JPEG %s", item.path)
			}
			time.Sleep(10 * time.Millisecond)
		}
		if b, err := os.ReadFile(filepath.Join(f.root, item.path)); err != nil || !bytes.Equal(b, item.src) {
			t.Fatal("source changed")
		}
	}
}
