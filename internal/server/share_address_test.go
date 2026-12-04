package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/a01lu01/nas-file-manager-server/internal/config"
)

func TestShareAddressSettingRetainsPublishedToken(t *testing.T) {
	f := newFixture(t)
	c := f.cfg.Snapshot()
	c.DataDirectory = filepath.Join(f.directory, "share-address-db")
	const oldBase = "https://nas.example.test:5301/nfm-dev/"
	const newBase = "https://share.example.test:8443/nfm-dev/"
	c.PublicURL = oldBase
	c.Principals[1].Grants = []config.Grant{{
		RootID: "test", Permissions: []string{"list", "read", config.VideoShare},
	}}
	c.FileMonitoring = &config.FileMonitoring{Roots: []config.MonitorRoot{{RootID: "test", OnDemand: true}}}
	c.FileMonitoring.Defaults()
	c.VideoSharing = &config.VideoSharing{RootIDs: []string{"test"}}
	if err := os.WriteFile(filepath.Join(f.root, "cover.png"), []byte("test image"), 0600); err != nil {
		t.Fatal(err)
	}
	app, err := New(c, f.configPath)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { app.Close() })
	call := func(server *Server, method, path, key, body, origin, wantType string, want int) *httptest.ResponseRecorder {
		t.Helper()
		request := httptest.NewRequest(method, "/nfm-dev"+path, strings.NewReader(body))
		request.Header.Set("Content-Type", wantType)
		if origin != "" {
			request.Header.Set("Origin", origin)
		}
		if key != "" {
			request.Header.Set("Authorization", "Bearer "+key)
		}
		res := httptest.NewRecorder()
		server.ServeHTTP(res, request)
		if res.Code != want {
			t.Fatalf("%s %s: %d, want %d: %s", method, path, res.Code, want, res.Body)
		}
		return res
	}
	create := func(server *Server, want int) fileShareResult {
		t.Helper()
		var entry struct{ Version string }
		var share fileShareResult
		info := call(server, "GET", "/api/v1/files/stat?root=test&path=cover.png", f.adminKey, "", "", "", 200)
		if err := json.Unmarshal(info.Body.Bytes(), &entry); err != nil || entry.Version == "" {
			t.Fatal(info.Body.String(), err)
		}
		input, _ := json.Marshal(fileShareInput{Root: "test", Kind: "image", Path: "cover.png", Version: entry.Version})
		res := call(server, "POST", "/api/v1/files/share", f.adminKey, string(input), "", "application/json", want)
		if err := json.Unmarshal(res.Body.Bytes(), &share); err != nil || share.ID == "" {
			t.Fatal(res.Body.String(), err)
		}
		return share
	}
	oldShare := create(app, http.StatusCreated)
	if !strings.HasPrefix(oldShare.URL, oldBase) {
		t.Fatal(oldShare)
	}
	const settingsRoute = "/api/v1/admin/settings"
	setup := call(app, "GET", settingsRoute, f.adminKey, "", "", "", 200)
	var settings struct {
		Revision string
		Address  map[string]string `json:"share_address"`
	}
	if err := json.Unmarshal(setup.Body.Bytes(), &settings); err != nil || settings.Address["candidate"] != oldBase {
		t.Fatal(setup.Body.String(), err)
	}
	save := func(address, key string, status int) *httptest.ResponseRecorder {
		t.Helper()
		body, _ := json.Marshal(map[string]any{"revision": settings.Revision, "settings": config.Settings{ShareBaseURL: &address}})
		return call(app, "POST", settingsRoute, key, string(body), "", "application/json", status)
	}
	save(newBase, f.key, 403)
	for _, invalid := range []string{"http://share.example.test/nfm-dev/", "https://share.example.test/other/",
		"https://user@share.example.test/nfm-dev/", "https://share.example.test/nfm-dev/?address=wrong"} {
		if res := save(invalid, f.adminKey, 400); !strings.Contains(res.Body.String(), "invalid_share_address") {
			t.Fatal(res.Body.String())
		}
	}
	if res := save(newBase, f.adminKey, 200); !strings.Contains(res.Body.String(), `"needs_restart":true`) {
		t.Fatal(res.Body.String())
	}
	if err := app.Close(); err != nil {
		t.Fatal(err)
	}
	restarted, err := New(c, f.configPath)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { restarted.Close() })
	newShare := create(restarted, http.StatusOK)
	if oldShare.ID != newShare.ID || !strings.HasPrefix(newShare.URL, newBase) ||
		strings.TrimPrefix(oldShare.URL, oldBase) != strings.TrimPrefix(newShare.URL, newBase) {
		t.Fatal(oldShare, newShare)
	}
	path := "/" + strings.TrimPrefix(oldShare.URL, oldBase)
	call(restarted, "GET", path, "", "", "", "", 200)
	call(restarted, "POST", "/api/v1/shares/"+oldShare.ID+"/access", f.adminKey,
		`{"kind":"image","mode":"registered"}`, "", "application/json", 200)
	for _, origin := range []string{"https://nas.example.test:5301", "https://share.example.test:8443"} {
		response := call(restarted, "POST", path+"/access", "", "name=Viewer", origin, "application/x-www-form-urlencoded", 303)
		if response.Header().Get("Set-Cookie") == "" {
			t.Fatal("visitor cookie missing")
		}
	}
	call(restarted, "POST", path+"/access", "", "name=Viewer", "https://other.example.test", "application/x-www-form-urlencoded", 403)
}
