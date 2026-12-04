package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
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
