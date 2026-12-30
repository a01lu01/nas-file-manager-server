package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/a01lu01/nas-file-manager-server/internal/config"
)

func TestVolumeSettingsRequireAdminAndRespectOldGrants(t *testing.T) {
	f := newFixture(t)
	uri := "/api/v1/admin/settings"
	status, body, _ := f.request(http.MethodGet, uri, f.key, "", nil)
	if status != http.StatusForbidden {
		t.Fatal(status, string(body))
	}
	status, body, _ = f.request(http.MethodGet, uri, f.adminKey, "", nil)
	var current struct{ Revision string }
	if status != http.StatusOK || json.Unmarshal(body, &current) != nil || current.Revision == "" {
		t.Fatal(status, string(body))
	}
	volumes := []config.Volume{{ID: "volume1", Label: "/volume1", Locations: []config.VolumeLocation{{RootID: "test", Path: "lessons/2026"}}}}
	input, err := json.Marshal(map[string]any{"revision": current.Revision, "settings": config.Settings{Volumes: &volumes}})
	if err != nil {
		t.Fatal(err)
	}
	headers := map[string]string{"Content-Type": "application/json"}
	status, body, _ = f.request(http.MethodPost, uri, f.adminKey, string(input), headers)
	if status != http.StatusOK || !strings.Contains(string(body), `"needs_restart":true`) {
		t.Fatal(status, string(body))
	}
	status, body, _ = f.request(http.MethodPost, uri, f.adminKey, string(input), headers)
	if status != http.StatusPreconditionFailed {
		t.Fatal(status, string(body))
	}

	// Restart the fixture to release the store's process lock.
	f.http.Close()
	if err := f.app.Close(); err != nil {
		t.Fatal(err)
	}
	refreshed, err := New(f.cfg, f.configPath)
	if err != nil {
		t.Fatal(err)
	}
	defer refreshed.Close()
	rootRequest := func(token string) string {
		request := httptest.NewRequest(http.MethodGet, "/api/v1/roots", nil)
		request.Header.Set("Authorization", "Bearer "+token)
		response := httptest.NewRecorder()
		refreshed.ServeHTTP(response, request)
		if response.Code != 200 {
			t.Fatal(response.Code, response.Body.String())
		}
		return response.Body.String()
	}
	permitted := rootRequest(f.key)
	if !strings.Contains(permitted, `"label":"/volume1"`) || !strings.Contains(permitted, `"path":"lessons/2026"`) ||
		!strings.Contains(permitted, `"roots":`) {
		t.Fatal(permitted)
	}
	if omitted := rootRequest(f.workerKey); !strings.Contains(omitted, `"volumes":[]`) {
		t.Fatal(omitted)
	}
}

func TestRecordingSuffixesClearSurvivesSettingsRoundTrip(t *testing.T) {
	f := newFixture(t)
	const uri = "/api/v1/admin/settings"
	read := func() (string, config.Settings) {
		t.Helper()
		status, body, _ := f.request(http.MethodGet, uri, f.adminKey, "", nil)
		var current struct {
			Revision string
			Settings config.Settings
		}
		if status != http.StatusOK || json.Unmarshal(body, &current) != nil || current.Revision == "" {
			t.Fatal(status, string(body))
		}
		return current.Revision, current.Settings
	}
	revision, _ := read()
	for _, values := range [][]string{{"_done"}, {}, nil} {
		var settings config.Settings
		if values != nil {
			settings.RecordingSuffixes = &values
		}
		input, err := json.Marshal(map[string]any{"revision": revision, "settings": settings})
		if err != nil {
			t.Fatal(err)
		}
		status, body, _ := f.request(http.MethodPost, uri, f.adminKey, string(input), map[string]string{"Content-Type": "application/json"})
		if status != http.StatusOK {
			t.Fatal(status, string(body))
		}
		revision, settings = read()
		if settings.RecordingSuffixes == nil || !slices.Equal(*settings.RecordingSuffixes, values) {
			t.Fatal("clearing or omitting suffixes must not restore the default list", settings.RecordingSuffixes)
		}
	}
}

func TestShellReflectsRunningServerBuild(t *testing.T) {
	f := newFixture(t)
	response := func(url string) string {
		t.Helper()
		r := httptest.NewRecorder()
		f.app.ServeHTTP(r, httptest.NewRequest(http.MethodGet, url, nil))
		if r.Code != http.StatusOK || r.Header().Get("Cache-Control") != "no-store" {
			t.Fatal(url, r.Code, r.Header().Get("Cache-Control"))
		}
		return r.Body.String()
	}
	var active struct{ Version, Build string }
	if err := json.Unmarshal([]byte(response("/healthz")), &active); err != nil || active.Version != Version || active.Build != BuildNumber {
		t.Fatal(err, active)
	}
	if !strings.Contains(response("/"), `name="nfm-server-version" content="`+active.Version+"+build."+active.Build+".") {
		t.Fatal("embedded web shell and public health check disagree on the server build")
	}
}
