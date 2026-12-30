package server

import (
	"encoding/json"
	"github.com/a01lu01/nas-file-manager-server/internal/config"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestOATransfers(t *testing.T) {
	f := newFixture(t)
	req := func(m, p, k, b string, status int, headers map[string]string) []byte {
		t.Helper()
		got, v, _ := f.request(m, "/api/v1/"+p, k, b, headers)
		if got != status {
			t.Fatalf("%s %s got %d want %d: %s", m, p, got, status, v)
		}
		return v
	}
	type ticket struct{ ID, Token, Endpoint string }
	issue := func(body string) ticket {
		t.Helper()
		var v ticket
		b := req("POST", "transfer-tickets", f.key, body, 201, nil)
		if json.Unmarshal(b, &v) != nil || v.Token == "" || v.Endpoint != "direct/"+v.ID {
			t.Fatal("invalid ticket")
		}
		return v
	}
	u := f.register("lesson.mp4", 5, "transfer-new-001")
	up := issue(`{"purpose":"upload","upload_id":"` + u.ID + `","origin":"https://oa.example.org"}`)
	req("GET", "roots", up.Token, "", 401, nil)
	req("OPTIONS", up.Endpoint, "", "", 204, map[string]string{"Origin": "https://oa.example.org"})
	req("GET", up.Endpoint, up.Token, "", 403, map[string]string{"Origin": "https://other.example.org"})
	req("PUT", up.Endpoint+"?offset=0", up.Token, "abc", 200, nil)
	req("GET", up.Endpoint, up.Token, "", 200, nil)
	req("PUT", up.Endpoint+"?offset=3", up.Token, "de", 200, nil)
	req("POST", up.Endpoint, up.Token, "", 200, nil)
	req("POST", up.Endpoint, up.Token, "", 200, nil)
	f.app.config.Volumes = []config.Volume{{Label: "disk", Locations: []config.VolumeLocation{{RootID: "test", Path: "team"}}}}
	req("POST", "files/resolve", f.key, `{"path":"/disk/team/lesson.mp4"}`, 200, nil)
	req("POST", "files/resolve", f.key, `{"path":"/team/../secret"}`, 400, nil)
	req("POST", "files/resolve", f.key, `{"path":"/other/lesson.mp4"}`, 404, nil)
	body := `{"purpose":"play","root_id":"test","path":"lesson.mp4"}`
	play := issue(body)
	req("GET", play.Endpoint, up.Token, "", 401, nil)
	if string(req("GET", play.Endpoint, play.Token, "", 206, map[string]string{"Range": "bytes=1-3"})) != "bcd" {
		t.Fatal("range")
	}
	req("PUT", play.Endpoint, play.Token, "test", 403, nil)
	req("DELETE", "transfer-tickets/"+play.ID, f.key, "", 200, nil)
	req("GET", play.Endpoint, play.Token, "", 401, nil)
	play = issue(body)
	if err := os.WriteFile(filepath.Join(f.root, "lesson.mp4"), []byte("changed"), 0600); err != nil {
		t.Fatal(err)
	}
	req("GET", play.Endpoint, play.Token, "", 412, nil)
	f.app.transfers.add("expired", transferGrant{until: time.Now().Add(-time.Second)})
	req("GET", "direct/expired", play.Token, "", 401, nil)
	req("POST", "transfer-tickets", f.key, `{"purpose":"preview","root_id":"test","path":"lesson.mp4"}`, 422, nil)
	play = issue(body)
	f.cfg.Principals[0].KeySHA256 = config.KeyHash("rotated-key")
	f.app.setCredentials(f.cfg.Principals)
	req("GET", play.Endpoint, play.Token, "", 403, nil)
}
