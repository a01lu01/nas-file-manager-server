package server

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/a01lu01/nas-file-manager-server/internal/config"
	"github.com/a01lu01/nas-file-manager-server/internal/nas"
)

func TestAPIApplicationSharing(t *testing.T) {
	f := newFixture(t)
	f.http.Close()
	if err := f.app.Close(); err != nil {
		t.Fatal(err)
	}
	const prefix = "/nfm-dev"
	const folder = "OA 交付"
	const file = folder + "/示例.mp4"
	cfg := f.cfg.Snapshot()
	cfg.PublicURL = "https://share.example.test" + prefix + "/"
	cfg.Roots[0].ReadOnly = true
	cfg.Principals[1].Grants = []config.Grant{{RootID: "test",
		Permissions: []string{"list", "read", config.VideoShare, config.VideoManage}}}
	cfg.VideoSharing = &config.VideoSharing{RootIDs: []string{"test"}}
	cfg.FileMonitoring = &config.FileMonitoring{Roots: []config.MonitorRoot{{RootID: "test", OnDemand: true}}}
	cfg.FileMonitoring.Defaults()
	if err := os.Mkdir(filepath.Join(f.root, folder), 0700); err != nil {
		t.Fatal(err)
	}
	sample := bytes.Repeat([]byte{37}, 80)
	binary.BigEndian.PutUint32(sample, 20)
	copy(sample[4:], "ftypisom\x00\x00\x00\x00isom")
	for name, content := range map[string][]byte{file: sample, folder + "/图.png": []byte("sample image")} {
		if err := os.WriteFile(filepath.Join(f.root, name), content, 0600); err != nil {
			t.Fatal(err)
		}
	}
	app, err := New(cfg, f.configPath)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { app.Close() })
	f.app = app
	f.http = httptest.NewServer(app)
	t.Cleanup(f.http.Close)

	call := func(method, route, key string, input any, want int, headers map[string]string) ([]byte, http.Header) {
		t.Helper()
		var raw []byte
		if input != nil {
			var err error
			raw, err = json.Marshal(input)
			if err != nil {
				t.Fatal(err)
			}
		}
		status, body, head := f.request(method, prefix+route, key, string(raw), headers)
		if status != want {
			t.Fatalf("%s %s got %d, want %d: %s", method, route, status, want, body)
		}
		return body, head
	}
	registryRoute := "/api/v1/admin/applications"
	type applicationRegistryView struct {
		Revision string
		Roots    []struct {
			ID             string
			SharingEnabled bool `json:"sharing_enabled"`
		}
	}
	registry := func() applicationRegistryView {
		t.Helper()
		body, _ := call(http.MethodGet, registryRoute, f.adminKey, nil, 200, nil)
		var result applicationRegistryView
		if err := json.Unmarshal(body, &result); err != nil || result.Revision == "" {
			t.Fatal(err, string(body))
		}
		return result
	}
	current := registry()
	if len(current.Roots) != 1 || current.Roots[0].ID != "test" || !current.Roots[0].SharingEnabled {
		t.Fatal("API Center did not report the configured share root", current.Roots)
	}
	save := func(existing, enabled bool, permissions []string, want int) string {
		t.Helper()
		body, _ := call(http.MethodPost, registryRoute, f.adminKey, map[string]any{
			"id": "oa-sharing", "label": "OA tests", "revision": registry().Revision,
			"existing": existing, "enabled": enabled, "grants": []config.Grant{{RootID: "test", Permissions: permissions}},
		}, want, nil)
		var response struct{ Key string }
		if err := json.Unmarshal(body, &response); err != nil {
			t.Fatal(err)
		}
		return response.Key
	}
	permissions := []string{"list", "read", config.VideoShare}
	save(false, true, []string{"list", "read", config.VideoShare, config.VideoManage}, 400)
	save(false, true, []string{config.VideoShare}, 400)
	save(false, true, []string{"upload"}, 400)
	key := save(false, true, permissions, 201)
	if key == "" {
		t.Fatal("missing application key")
	}

	version := func(path string) string {
		t.Helper()
		body, _ := call(http.MethodGet, "/api/v1/files/stat?root=test&path="+url.QueryEscape(path), key, nil, 200, nil)
		var info struct{ Version string }
		if err := json.Unmarshal(body, &info); err != nil || info.Version == "" {
			t.Fatal(err, string(body))
		}
		return info.Version
	}
	const endpoint = "/api/v1/files/share"
	share := func(who string, input fileShareInput, want int) fileShareResult {
		t.Helper()
		body, _ := call(http.MethodPost, endpoint, who, input, want, nil)
		var result fileShareResult
		if err := json.Unmarshal(body, &result); err != nil || result.ID == "" || result.URL == "" {
			t.Fatal(err, string(body))
		}
		return result
	}
	urlPath := func(a string) string {
		t.Helper()
		target, err := url.Parse(a)
		if err != nil || target.Scheme != "https" || target.Host != "share.example.test" || !strings.HasPrefix(target.Path, prefix+"/") {
			t.Fatal("incorrect share URL", a, err)
		}
		return target.RequestURI()[len(prefix):]
	}
	input := fileShareInput{Root: "test", Kind: "video", Path: file, Version: version(file)}
	call(http.MethodPost, endpoint, f.key, input, 403, nil)
	ungranted := input
	ungranted.Root = "outside"
	call(http.MethodPost, endpoint, key, ungranted, 403, nil)
	video := share(key, input, 201)
	if duplicate := share(key, input, 200); !duplicate.Reused || duplicate.videoShareView != video.videoShareView || duplicate.VideoID != video.VideoID || duplicate.Revision != video.Revision {
		t.Fatal("same app and version should reuse the existing link", duplicate, video)
	}
	admin := share(f.adminKey, input, 201)
	if admin.ID == video.ID || admin.VideoID != video.VideoID || admin.Revision != video.Revision {
		t.Fatal("shares must have separate link IDs and the same video", admin, video)
	}
	replacement := input
	replacement.VideoID, replacement.Revision = admin.VideoID, admin.Revision
	call(http.MethodPost, endpoint, key, replacement, 403, nil)

	_, page := call(http.MethodGet, urlPath(video.URL), "", nil, 200, nil)
	playback := page.Get("X-NFM-Playback")
	if !strings.HasPrefix(playback, prefix+"/play/") {
		t.Fatal("share did not provide a playback URL")
	}
	content, _ := call(http.MethodGet, strings.TrimPrefix(playback, prefix), "", nil,
		206, map[string]string{"Range": "bytes=0-5"})
	if !bytes.Equal(content, sample[:6]) {
		t.Fatal("application link returned the wrong bytes")
	}
	image := share(key, fileShareInput{Root: "test", Kind: "image", Path: folder + "/图.png", Version: version(folder + "/图.png")}, 201)
	directory := share(key, fileShareInput{Root: "test", Kind: "folder", Path: folder}, 201)
	entries, _ := call(http.MethodGet, "/api/v1/shares", key, nil, 200, nil)
	var listing managedSharePage
	if err := json.Unmarshal(entries, &listing); err != nil || len(listing.Items) != 3 {
		t.Fatal(err, string(entries))
	}
	if bytes.Contains(entries, []byte(admin.ID)) {
		t.Fatal("application listing exposed another owner's link")
	}

	mode := map[string]string{"kind": "video", "mode": "registered"}
	call(http.MethodPost, "/api/v1/shares/"+admin.ID+"/access", key, mode, 403, nil)
	call(http.MethodPost, "/api/v1/shares/"+video.ID+"/access", key, mode, 200, nil)
	call(http.MethodPost, "/api/v1/videos/"+admin.VideoID+"/share/revoke", key,
		map[string]string{"root_id": "test", "share_id": admin.ID}, 404, nil)
	for _, item := range []fileShareResult{image, directory} {
		call(http.MethodPost, "/api/v1/"+item.Kind+"-shares/revoke", key,
			map[string]string{"root_id": "test", "share_id": item.ID}, 200, nil)
		call(http.MethodGet, urlPath(item.URL), "", nil, 404, nil)
	}
	save(true, false, permissions, 200)
	call(http.MethodGet, "/api/v1/shares", key, nil, 401, nil)
	call(http.MethodGet, urlPath(video.URL), "", nil, 404, nil)
	save(true, true, permissions, 200)
	call(http.MethodPost, "/api/v1/videos/"+video.VideoID+"/share/revoke", key,
		map[string]string{"root_id": "test", "share_id": video.ID}, 200, nil)
	call(http.MethodGet, urlPath(video.URL), "", nil, 404, nil)
	call(http.MethodGet, urlPath(admin.URL), "", nil, 200, nil)

	// Exercise the unified endpoints with the same app, without reading a
	// customer's spreadsheet or assuming that a file is renderable.
	for _, name := range []string{"行事历 12月+#%&.xlsx", "notes.txt"} {
		if err := os.WriteFile(filepath.Join(f.root, name), []byte("fixture"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	for kind, name := range map[string]string{"video": file, "folder": folder, "image": folder + "/图.png", "office": "行事历 12月+#%&.xlsx", "file": "notes.txt"} {
		t.Run(kind, func(t *testing.T) {
			expires := time.Now().Add(time.Hour).UnixMilli()
			create := fileShareInput{Root: "test", Path: name, Kind: kind, Version: version(name), NewLink: new(bool),
				Rules: &fileShareRules{Mode: "registered", Passcode: "example-only", ExpiresMS: expires}}
			headers := map[string]string{"Idempotency-Key": "confirmed-new-" + kind}
			body, _ := call("POST", endpoint, key, create, 201, headers)
			var result fileShareResult
			if err := json.Unmarshal(body, &result); err != nil || result.Kind != kind || result.Reused || !result.PasscodeRequired || result.ExpiresMS != expires {
				t.Fatal(kind, err)
			}
			query := url.Values{"root": {"test"}, "kind": {kind}, "version": {create.Version}, "path": {name}}
			call("GET", endpoint+"?"+query.Encode(), key, nil, 200, nil)
			headers["Idempotency-Key"] = "repeat-same-" + kind
			call("POST", endpoint, key, create, 200, headers)
			create.Rules.Passcode = "another-code"
			headers["Idempotency-Key"] = "refuse-changes-" + kind
			body, _ = call("POST", endpoint, key, create, 409, headers)
			if !bytes.Contains(body, []byte("share_rules_conflict")) || bytes.Contains(body, []byte(result.URL)) {
				t.Fatal(kind)
			}
			create.Rules.Passcode = "example-only"
			call("POST", endpoint, key, create, 200, headers)
			path := "/api/v1/shares/" + result.ID + "/revoke"
			revoke := map[string]string{"kind": kind}
			call("POST", path, f.key, revoke, 403, nil)
			call("POST", path, key, revoke, 200, nil)
			call("GET", urlPath(result.URL), "", nil, 404, nil)
		})
	}
}

func TestApplicationSharingPolicyDistinguishesNASAuthentication(t *testing.T) {
	principal := nas.Principal(nas.Identity{Name: "fixture-user", UID: "1450"}, nil)
	tests := []struct {
		name string
		auth requestAuth
		want bool
	}{
		{"application key", requestAuth{principal: config.Principal{Kind: "application"}}, true},
		{"NAS browser session", requestAuth{principal: principal, token: "browser-session"}, false},
		{"NAS App session", requestAuth{principal: principal, token: "native-session", clientID: "test-client"}, false},
		{"administrator key", requestAuth{principal: config.Principal{Kind: "administrator"}}, false},
		{"worker key", requestAuth{principal: config.Principal{Kind: "worker"}}, false},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := test.auth.usesApplicationKey(); got != test.want {
				t.Fatalf("application share policy selected = %v, want %v", got, test.want)
			}
		})
	}
}
