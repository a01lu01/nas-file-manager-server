package server

import (
	"strings"
	"testing"
)

func TestMonitoringCursorAndDisabledAuthorization(t *testing.T) {
	for _, value := range []string{"broken", "0:" + strings.Repeat("a", 64), "1:private", "-1:" + strings.Repeat("b", 64)} {
		if _, _, ok := parseMonitorCursor(value); ok {
			t.Fatal("invalid cursor accepted", value)
		}
	}
	if stamp, id, ok := parseMonitorCursor("123:" + strings.Repeat("a", 64)); !ok || stamp != 123 || id != strings.Repeat("a", 64) {
		t.Fatal(stamp, id, ok)
	}
	f := newFixture(t)
	for _, value := range []struct {
		endpoint, key string
		status        int
	}{
		{"file-monitoring?root=test", f.key, 422},
		{"file-monitoring/candidates?root=test", f.key, 422},
		{"file-monitoring/changes?root=test", f.key, 422},
		{"file-monitoring?root=test", f.workerKey, 403},
		{"file-monitoring?root=unknown", f.key, 403},
	} {
		status, body, _ := f.request("GET", "/api/v1/"+value.endpoint, value.key, "", nil)
		if status != value.status {
			t.Fatal(status, string(body))
		}
	}
}
