package server

import (
	"crypto/sha256"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/a01lu01/nas-file-manager-server/internal/config"
)

type fixture struct {
	t          *testing.T
	app        *Server
	http       *httptest.Server
	directory  string
	root       string
	configPath string
	cfg        config.Config
	key        string
	adminKey   string
	workerKey  string
}

func newFixture(t *testing.T, events ...config.UploadEvents) *fixture {
	t.Helper()
	directory := t.TempDir()
	root := filepath.Join(directory, "files")
	if err := os.Mkdir(root, 0700); err != nil {
		t.Fatal(err)
	}
	f := &fixture{t: t, directory: directory, root: root, configPath: filepath.Join(directory, "config.json"),
		key: "nfm.oa." + strings.Repeat("a", 43), adminKey: "nfm.admin." + strings.Repeat("b", 43), workerKey: "nfm.worker." + strings.Repeat("c", 43)}
	f.cfg = config.Config{ListenAddress: "127.0.0.1:8787", DataDirectory: filepath.Join(directory, "db"), ConcurrentJobs: 1,
		MaxQueuedJobs: 100, MaxUploadBytes: 1 << 30, MaxActiveUploads: 128, Roots: []config.Root{{ID: "test", Backend: "delegated_local", Path: root}},
		Principals: []config.Principal{
			{ID: "oa", Kind: "application", Enabled: true, KeySHA256: config.KeyHash(f.key), Grants: []config.Grant{{RootID: "test", Permissions: []string{"list", "read", "upload", "delete", "copy", "jobs"}}}},
			{ID: "admin", Kind: "administrator", Enabled: true, KeySHA256: config.KeyHash(f.adminKey)},
			{ID: "worker", Kind: "worker", Enabled: true, KeySHA256: config.KeyHash(f.workerKey), Grants: []config.Grant{{RootID: "test", Permissions: []string{"read", "upload"}}}},
		}}
	if len(events) > 0 {
		f.cfg.UploadEvents = &events[0]
	}
	f.writeConfig()
	app, err := New(f.cfg, f.configPath)
	if err != nil {
		t.Fatal(err)
	}
	f.app = app
	t.Cleanup(func() { app.Close() })
	f.http = httptest.NewServer(app)
	t.Cleanup(f.http.Close)
	return f
}

func (f *fixture) writeConfig() {
	f.t.Helper()
	body, err := json.Marshal(f.cfg)
	if err != nil {
		f.t.Fatal(err)
	}
	if err := os.WriteFile(f.configPath, body, 0600); err != nil {
		f.t.Fatal(err)
	}
}

func (f *fixture) request(method, path, key, body string, headers map[string]string) (int, []byte, http.Header) {
	f.t.Helper()
	r, err := http.NewRequest(method, f.http.URL+path, strings.NewReader(body))
	if err != nil {
		f.t.Fatal(err)
	}
	if key != "" {
		r.Header.Set("Authorization", "Bearer "+key)
	}
	for name, value := range headers {
		r.Header.Set(name, value)
	}
	response, err := f.http.Client().Do(r)
	if err != nil {
		f.t.Fatal(err)
	}
	defer response.Body.Close()
	data, err := io.ReadAll(response.Body)
	if err != nil {
		f.t.Fatal(err)
	}
	return response.StatusCode, data, response.Header
}

func TestAuthenticationAndScope(t *testing.T) {
	f := newFixture(t)
	for _, key := range []string{"", "nfm.oa.wrong", f.key + "wrong"} {
		status, body, _ := f.request("GET", "/api/v1/roots", key, "", nil)
		if status != 401 || strings.Contains(string(body), f.root) || strings.Contains(string(body), key) && key != "" {
			t.Fatal(status, string(body))
		}
	}
	status, body, _ := f.request("GET", "/api/v1/roots", f.key, "", nil)
	if status != 200 || strings.Contains(string(body), f.root) {
		t.Fatal(status, string(body))
	}
	status, body, _ = f.request("GET", "/api/v1/files?root=test", f.workerKey, "", nil)
	if status != 403 {
		t.Fatal("worker gained unrestricted root access", status, string(body))
	}
	status, _, _ = f.request("POST", "/api/v1/admin/reload", f.key, "", nil)
	if status != 403 {
		t.Fatal(status)
	}
	f.app.store.Close()
	status, _, _ = f.request("GET", "/api/v1/capabilities", f.key, "", nil)
	if status != 200 {
		t.Fatal("authentication consulted unavailable database", status)
	}
}

func TestRangeAndPathBoundaries(t *testing.T) {
	f := newFixture(t)
	if err := os.WriteFile(filepath.Join(f.root, "中文 %.mp4"), []byte("0123456789"), 0600); err != nil {
		t.Fatal(err)
	}
	endpoint := "/api/v1/files/content?root=test&path=" + url.QueryEscape("中文 %.mp4")
	status, body, header := f.request("GET", endpoint, f.key, "", map[string]string{"Range": "bytes=2-5"})
	if status != 206 || string(body) != "2345" || header.Get("Content-Range") != "bytes 2-5/10" {
		t.Fatal(status, string(body), header)
	}
	status, _, _ = f.request("GET", endpoint, f.key, "", map[string]string{"Range": "bytes=99-"})
	if status != 416 {
		t.Fatal(status)
	}
	status, _, _ = f.request("GET", endpoint+"&version=obsolete", f.key, "", nil)
	if status != 412 {
		t.Fatal(status)
	}
	for _, name := range []string{"../config.json", "/etc/passwd", ".nfm-internal/secret"} {
		status, _, _ = f.request("GET", "/api/v1/files/content?root=test&path="+url.QueryEscape(name), f.key, "", nil)
		if status != 400 {
			t.Fatal(name, status)
		}
	}
}

func TestCredentialReloadRevokesOldKey(t *testing.T) {
	f := newFixture(t)
	newKey := "nfm.oa." + strings.Repeat("d", 43)
	f.cfg.Principals[0].KeySHA256 = config.KeyHash(newKey)
	f.writeConfig()
	status, body, _ := f.request("POST", "/api/v1/admin/reload", f.adminKey, "", nil)
	if status != 200 {
		t.Fatal(status, string(body))
	}
	status, _, _ = f.request("GET", "/api/v1/roots", f.key, "", nil)
	if status != 401 {
		t.Fatal(status)
	}
	status, _, _ = f.request("GET", "/api/v1/roots", newKey, "", nil)
	if status != 200 {
		t.Fatal(status)
	}
	f.cfg.Roots[0].Path = filepath.Join(f.directory, "other")
	f.writeConfig()
	status, body, _ = f.request("POST", "/api/v1/admin/reload", f.adminKey, "", nil)
	if status != 409 || !strings.Contains(string(body), "restart_required") {
		t.Fatal(status, string(body))
	}
}

func TestActiveReadStopsWhenRootGrantIsRevoked(t *testing.T) {
	f := newFixture(t)
	auth := requestAuth{principal: f.cfg.Principals[0], hash: sha256.Sum256([]byte(f.key))}
	if !f.app.active(auth, "test", "read") {
		t.Fatal("valid read rejected")
	}
	f.cfg.Principals[0].Grants = nil
	f.app.setCredentials(f.cfg.Principals)
	if f.app.active(auth, "test", "read") {
		t.Fatal("revoked read remained active")
	}
}
