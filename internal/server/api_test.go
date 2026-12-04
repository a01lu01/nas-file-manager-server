package server

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSpecificationAndServiceVersion(t *testing.T) {
	f := newFixture(t)
	status, body, _ := f.request("GET", "/api/v1/openapi.json", f.key, "", nil)
	if status != 200 {
		t.Fatal(status, string(body))
	}
	var specification struct {
		OpenAPI string `json:"openapi"`
		Info    struct {
			Version string `json:"version"`
		} `json:"info"`
		Paths map[string]json.RawMessage `json:"paths"`
	}
	if err := json.Unmarshal(body, &specification); err != nil {
		t.Fatal(err)
	}
	if specification.OpenAPI != "3.1.0" || specification.Info.Version != Version || len(specification.Paths) != 70 {
		t.Fatal(specification.Info, len(specification.Paths))
	}
	if _, ok := specification.Paths["/api/v1/uploads/{id}/complete"]; !ok {
		t.Fatal("missing upload contract")
	}
	if _, ok := specification.Paths["/api/v1/videos/{id}/replacement/keep"]; !ok {
		t.Fatal("missing video replacement contract")
	}
	if _, ok := specification.Paths["/api/v1/videos/{id}/replacement/reopen"]; !ok {
		t.Fatal("missing video replacement reopen contract")
	}
	if _, ok := specification.Paths["/api/v1/media-checks/{id}/inputs/{input}"]; !ok {
		t.Fatal("missing scoped media input contract")
	}
	for _, route := range []string{"/api/v1/videos/{id}/publication", "/api/v1/videos/{id}/share",
		"/api/v1/videos/{id}/share/revoke", "/s/{token}", "/play/{token}",
		"/api/v1/shares", "/api/v1/files/share", "/api/v1/folder-shares/revoke", "/folder-content/{token}",
		"/api/v1/image-shares/revoke", "/api/v1/shares/{id}/access", "/api/v1/admin/settings",
		"/api/v1/deployment-binding", "/api/v1/admin/applications", "/api/v1/galleries/{id}/entries", "/api/v1/media-tasks/{id}/review"} {
		if _, ok := specification.Paths[route]; !ok {
			t.Fatalf("missing publication contract: %s", route)
		}
	}
}

func TestReadOnlyRootDeniesWrites(t *testing.T) {
	f := newFixture(t)
	f.app.roots["test"].Config.ReadOnly = true
	status, body, _ := f.request("POST", "/api/v1/uploads", f.key, `{"root_id":"test","path":"file","size_bytes":0}`, map[string]string{"Idempotency-Key": "readonly-test-123"})
	if status != 403 {
		t.Fatal(status, string(body))
	}
}

func TestWideTreeDeleteCrossesDirectoryBatches(t *testing.T) {
	f := newFixture(t)
	directory := filepath.Join(f.root, "wide")
	if err := os.Mkdir(directory, 0700); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 300; i++ {
		name := strings.Repeat("a", i/26+1) + string(rune('a'+i%26))
		if err := os.WriteFile(filepath.Join(directory, name), []byte("x"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	job := f.waitJob(f.submit("delete", "wide", "", "wide-delete-123").ID)
	if job.State != "succeeded" || job.ConfirmedItems != 301 || job.ConfirmedBytes != 300 {
		t.Fatal(job, string(job.Result))
	}
}
