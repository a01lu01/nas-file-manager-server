package server

import (
	"encoding/json"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/a01lu01/nas-file-manager-server/internal/config"
)

func TestCenterGrantBoundaries(t *testing.T) {
	f := newFixture(t)
	cfg := f.cfg.Snapshot()
	cfg.DataDirectory = filepath.Join(f.directory, "scope")
	cfg.Roots[0].Label = "Shared"
	cfg.Roots = append(cfg.Roots, config.Root{ID: "other", Label: "Shared", Path: t.TempDir(), ReadOnly: true, Backend: "delegated_local"})
	cfg.Volumes = []config.Volume{{ID: "demo", Label: "Storage", Locations: []config.VolumeLocation{{RootID: "other", Path: "private"}, {RootID: "test", Path: "Calendar"}}}}
	app, err := New(cfg, f.configPath)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { app.Close() })
	f.http = httptest.NewServer(app)
	t.Cleanup(f.http.Close)
	_, list, _ := f.request("GET", "/api/v1/roots", f.key, "", nil)
	if strings.Contains(string(list), "private") || strings.Contains(string(list), f.root) || !strings.Contains(string(list), "Calendar") {
		t.Fatal(string(list))
	}
	route := "/api/v1/admin/applications"
	_, body, _ := f.request("GET", route, f.adminKey, "", nil)
	var reg struct{ Revision string }
	if json.Unmarshal(body, &reg) != nil || reg.Revision == "" || !strings.Contains(string(body), `"read_only":true`) || strings.Contains(string(body), f.root) {
		t.Fatal(string(body))
	}
	for _, tc := range []struct {
		root, permissions, reason string
		want                      int
	}{
		{"other", "upload", "read_only", 400}, {"test", "copy", "requires_jobs", 400}, {"test", "delete", "requires_jobs", 400}, {"test", "move jobs", "unsupported_permission", 400}, {"test", "video_share", "sharing_disabled", 400},
		{"test", "upload", "", 201}, {"test", "list read", "precondition_failed", 412},
	} {
		data, _ := json.Marshal(map[string]any{"id": "test-scope", "label": "QA", "enabled": true, "revision": reg.Revision, "grants": []config.Grant{{RootID: tc.root, Permissions: strings.Fields(tc.permissions)}}})
		status, reply, _ := f.request("POST", route, f.adminKey, string(data), nil)
		if status != tc.want || !strings.Contains(string(reply), tc.reason) {
			t.Fatal(tc, status)
		}
	}
}

func TestCenterCalendarUpload(t *testing.T) {
	f := newFixture(t)
	const parent = "行事历与会议/行事历"
	for _, dir := range []string{"行事历与会议", parent} {
		status, body, _ := f.request("POST", "/api/v1/directories", f.key, `{"root_id":"test","path":"`+dir+`"}`, nil)
		if status != 201 {
			t.Fatal(status, string(body))
		}
	}
	const name = parent + "/行事历 12月+#%&.xlsx"
	if err := os.WriteFile(filepath.Join(f.root, name), []byte("old"), 0600); err != nil {
		t.Fatal(err)
	}
	u := f.register(name, 3, "calendar-request-1")
	route := "/api/v1/uploads/" + u.ID
	for _, step := range []struct {
		method, tail, data, check string
		want                      int
	}{
		{"PUT", "/content?offset=0", "ne", "", 200}, {"PUT", "/content?offset=0", "ne", "offset_mismatch", 409},
		{"GET", "", "", `"received_bytes":2`, 200}, {"PUT", "/content?offset=2", "w", "", 200},
		{"POST", "/complete", "", "行事历 12月+#%& (1).xlsx", 200},
	} {
		status, body, _ := f.request(step.method, route+step.tail, f.key, step.data, nil)
		if status != step.want || !strings.Contains(strings.ReplaceAll(string(body), `\u0026`, "&"), step.check) {
			t.Fatal(status, string(body))
		}
	}
	for path, expect := range map[string]string{name: "old", strings.TrimSuffix(name, ".xlsx") + " (1).xlsx": "new"} {
		status, body, _ := f.request("GET", "/api/v1/files/content?root=test&path="+url.QueryEscape(path), f.key, "", nil)
		if status != 200 || string(body) != expect {
			t.Fatal(status, string(body))
		}
	}
}

func TestOpenAPICoversRegisteredMethods(t *testing.T) {
	source, err := os.ReadFile("server.go")
	if err != nil {
		t.Fatal(err)
	}
	var spec struct {
		Paths map[string]map[string]json.RawMessage
	}
	if err = json.Unmarshal(openAPI, &spec); err != nil {
		t.Fatal(err)
	}
	live := map[string]bool{}
	for _, m := range regexp.MustCompile(`s\.mux\.HandleFunc\("(GET|POST|PUT|DELETE|OPTIONS) (/api/v1/[^"]+)"`).FindAllStringSubmatch(string(source), -1) {
		if len(spec.Paths[m[2]][strings.ToLower(m[1])]) == 0 {
			t.Errorf("missing contract %s %s", m[1], m[2])
		}
		live[m[1]+" "+m[2]] = true
	}
	for path, methods := range spec.Paths {
		for method := range methods {
			if strings.HasPrefix(path, "/api/v1/") && method != "parameters" && !live[strings.ToUpper(method)+" "+path] {
				t.Errorf("unregistered method %s %s", method, path)
			}
		}
	}
}

// Compare successful handler responses to the required fields of the same
// OpenAPI components used by the UI. Test values stay in an isolated fixture.
func TestCenterLiveResponseShapes(t *testing.T) {
	f := newFixture(t)
	upload := f.register("example.txt", 0, "shape-test-1")
	spec := map[string]any{}
	if err := json.Unmarshal(openAPI, &spec); err != nil {
		t.Fatal(err)
	}
	at := func(value any, keys ...string) any {
		for _, key := range keys {
			v, _ := value.(map[string]any)
			value = v[key]
		}
		return value
	}
	var validate func(string, any, any)
	validate = func(path string, schema, value any) {
		if ref, ok := at(schema, "$ref").(string); ok {
			schema = at(spec, strings.Split(strings.TrimPrefix(ref, "#/"), "/")...)
		}
		if schema == nil {
			t.Fatalf("%s missing schema", path)
		}
		required, _ := at(schema, "required").([]any)
		for _, key := range required {
			name := key.(string)
			if at(value, name) == nil {
				t.Errorf("%s missing %s", path, name)
				continue
			}
			validate(path+"."+name, at(schema, "properties", name), at(value, name))
		}
		if items, ok := value.([]any); ok {
			for _, item := range items {
				validate(path+"[]", at(schema, "items"), item)
			}
		}
	}
	for _, route := range []string{"roots", "capabilities", "admin/applications", "uploads", "uploads/{id}", "files", "jobs"} {
		who := f.key
		if route == "admin/applications" {
			who = f.adminKey
		}
		path := "/api/v1/" + route
		query := strings.ReplaceAll(path, "{id}", upload.ID)
		if route == "files" {
			query += "?root=test&path=."
		}
		status, body, _ := f.request("GET", query, who, "", nil)
		var response any
		if status != 200 || json.Unmarshal(body, &response) != nil {
			t.Fatal(route, status)
		}
		validate(route, at(spec, "paths", path, "get", "responses", "200", "content", "application/json", "schema"), response)
	}
}
