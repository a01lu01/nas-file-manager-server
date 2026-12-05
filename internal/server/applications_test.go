package server

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

func TestAPIApplicationLifecycle(t *testing.T) {
	f := newFixture(t)
	route := "/api/v1/admin/applications"
	read := func(who string, want int) string {
		t.Helper()
		status, body, _ := f.request(http.MethodGet, route, who, "", nil)
		if status != want {
			t.Fatal(status, string(body))
		}
		return string(body)
	}
	read(f.key, 403)
	revision := func() string {
		t.Helper()
		var response struct{ Revision string }
		if err := json.Unmarshal([]byte(read(f.adminKey, 200)), &response); err != nil || response.Revision == "" {
			t.Fatal(err)
		}
		return response.Revision
	}
	change := func(existing, rotate, enabled bool, want int) string {
		t.Helper()
		body, _ := json.Marshal(map[string]any{"id": "qa-application", "label": "QA", "revision": revision(),
			"existing": existing, "rotate": rotate, "enabled": enabled,
			"grants": []map[string]any{{"root_id": "test", "permissions": []string{"list"}}},
		})
		status, result, _ := f.request(http.MethodPost, route, f.adminKey, string(body), nil)
		if status != want {
			t.Fatal(status, string(result))
		}
		var response struct{ Key string }
		if err := json.Unmarshal(result, &response); err != nil {
			t.Fatal(err)
		}
		return response.Key
	}
	authorize := func(key string, want int) {
		t.Helper()
		status, body, _ := f.request(http.MethodGet, "/api/v1/files?root=test", key, "", nil)
		if status != want {
			t.Fatal(status, string(body))
		}
	}
	first := change(false, false, true, 201)
	if first == "" || strings.Contains(read(f.adminKey, 200), first) {
		t.Fatal("application key should be visible only on creation")
	}
	authorize(first, 200)
	status, _, _ := f.request(http.MethodGet, "/api/v1/files/content?root=test&path=x.mp4", first, "", nil)
	if status != 403 {
		t.Fatal("list grant also gave read access", status)
	}
	change(false, false, true, 409)
	second := change(true, true, true, 200)
	if second == "" || first == second {
		t.Fatal("key was not rotated")
	}
	authorize(first, 401)
	authorize(second, 200)
	change(true, false, false, 200)
	authorize(second, 401)
}
