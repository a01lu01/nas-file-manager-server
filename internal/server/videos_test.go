package server

import (
	"testing"
)

func TestVideoCatalogRequiresMonitoringAndExcludesWorkers(t *testing.T) {
	f := newFixture(t)
	for _, value := range []struct {
		method, path, key, body string
		status                  int
	}{
		{"GET", "videos?root=test", f.key, "", 422},
		{"GET", "videos?root=test", f.workerKey, "", 403},
		{"GET", "videos?root=unknown", f.key, "", 403},
		{"POST", "videos", f.key, `{"root_id":"test","candidate_id":"candidate","version":"version"}`, 422},
		{"POST", "videos", f.workerKey, `{"root_id":"test","candidate_id":"candidate","version":"version"}`, 403},
	} {
		status, body, _ := f.request(value.method, "/api/v1/"+value.path, value.key, value.body, nil)
		if status != value.status {
			t.Fatal(status, string(body))
		}
	}
}
