package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/a01lu01/nas-file-manager-server/internal/config"
)

func TestDiscoveryRouteAndNativeUploadCapabilityScope(t *testing.T) {
	f := newFixture(t)
	status, _, _ := f.request(http.MethodGet, "/api/v1/deployment-binding", "", "", nil)
	if status != http.StatusNotFound {
		t.Fatal(status)
	}

	c := f.cfg.Snapshot()
	c.DataDirectory = filepath.Join(f.directory, "discovery-db")
	c.PublicURL = "https://nas.example.test:5301/nfm-dev/"
	c.NAS = &config.NAS{Server: "192.0.2.8:445", IdentityDirectory: f.directory,
		SessionMinutes: 60, MaxSessions: 8, MaxConnections: 2}
	c.Roots = append(c.Roots,
		config.Root{ID: "write", Backend: "nas_smb", SMB: &config.SMBRoot{Share: "Data", Prefix: "project"}},
		config.Root{ID: "archive", Backend: "nas_smb", ReadOnly: true, SMB: &config.SMBRoot{Share: "Data", Prefix: "archive"}})
	delegate := filepath.Join(f.directory, "private-upload-mount")
	if err := os.Mkdir(delegate, 0700); err != nil {
		t.Fatal(err)
	}
	c.UploadDelegations = []config.UploadDelegation{{RootID: "write", Path: delegate}}
	c.ClientDiscovery = &config.ClientDiscovery{
		SMB: []string{"smb://nas.example.test/"},
		WebDAV: []config.ClientWebDAV{{BaseURL: "https://nas.example.test:5300/",
			Roots: []config.ClientWebDAVRoot{{RootID: "archive", Path: "private-archive"}}}},
	}
	s, err := New(c, f.configPath)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })

	recorder := httptest.NewRecorder()
	s.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/nfm-dev/api/v1/deployment-binding", nil))
	if recorder.Code != http.StatusOK || recorder.Header().Get("Cache-Control") != "no-store" {
		t.Fatal(recorder.Code, recorder.Header())
	}
	var info struct {
		InstanceID string                  `json:"instance_id"`
		BaseURL    string                  `json:"base_url"`
		Endpoints  []config.ClientEndpoint `json:"nas_endpoints"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &info); err != nil || info.InstanceID != s.store.InstanceID ||
		info.BaseURL != c.PublicURL || len(info.Endpoints) != 2 || strings.Contains(recorder.Body.String(), "private-archive") ||
		strings.Contains(recorder.Body.String(), delegate) {
		t.Fatal(recorder.Body.String(), err)
	}

	auth := requestAuth{token: "synthetic-session", clientID: "test-native", uid: 1470,
		principal: config.Principal{Enabled: true, Kind: "nas_user", Grants: []config.Grant{
			{RootID: "write", Permissions: []string{"list", "read", "upload", "upload_finalize", "upload_cleanup", "jobs", "copy"}},
			{RootID: "archive", Permissions: []string{"list", "read", "upload", "upload_finalize", "jobs", "delete"}},
		}}}
	write, archive := c.Roots[1], c.Roots[2]
	caps := s.rootCapabilities(auth, write)
	for _, name := range []string{"jobs.copy", "uploads.http", "uploads.smb_finalize", "uploads.protocol_cleanup"} {
		if !slices.Contains(caps, name) {
			t.Fatalf("missing %s in %v", name, caps)
		}
	}
	if slices.Contains(caps, "uploads.webdav_finalize") || slices.Contains(caps, "jobs.delete") ||
		!s.protocolMapped(auth, "write", "smb") || s.protocolMapped(auth, "write", "webdav") {
		t.Fatal(caps)
	}
	if caps := s.rootCapabilities(auth, archive); !slices.Equal(caps, []string{"files.list", "files.range", "files.stat"}) {
		t.Fatal(caps)
	}
	auth.uid = 500
	if caps := s.rootCapabilities(auth, write); slices.Contains(caps, "uploads.smb_finalize") ||
		slices.Contains(caps, "uploads.protocol_cleanup") {
		t.Fatal(caps)
	}
}

func TestRootResponseContainsCapabilitiesForCurrentGrant(t *testing.T) {
	f := newFixture(t)
	status, body, _ := f.request(http.MethodGet, "/api/v1/roots", f.key, "", nil)
	var result struct {
		Roots []struct {
			ID           string   `json:"id"`
			Capabilities []string `json:"capabilities"`
		} `json:"roots"`
	}
	if status != 200 || json.Unmarshal(body, &result) != nil || len(result.Roots) != 1 ||
		result.Roots[0].ID != "test" || !slices.Contains(result.Roots[0].Capabilities, "jobs.copy") ||
		strings.Contains(string(body), "protocol_mappings") {
		t.Fatal(status, string(body))
	}
}
