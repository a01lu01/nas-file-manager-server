package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/a01lu01/nas-file-manager-server/internal/config"
	"github.com/a01lu01/nas-file-manager-server/internal/store"
)

func TestTaskActivityUploadOwnershipAndAdministratorScope(t *testing.T) {
	f := newFixture(t)
	cfg := f.cfg.Snapshot()
	cfg.DataDirectory = filepath.Join(f.directory, "task-activity-db")
	cfg.Roots[0].Label = "Test root"
	cfg.Principals[1].Grants = []config.Grant{{RootID: "test", Permissions: []string{"list", "read"}}}
	s, err := New(cfg, f.configPath)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })

	ctx := context.Background()
	for _, input := range []struct {
		owner, root, protocol, file, state string
		deferred                           bool
	}{
		{"oa", "test", "webdav", "own-takeover.png", "completed", true},
		{"oa", "test", "smb", "own-session.jpg", "registered", false},
		{"other", "test", "smb", "other-private.png", "failed", true},
		{"other", "restricted", "webdav", "restricted-private.png", "completed", true},
	} {
		record, created, err := s.store.RegisterProtocolUpload(ctx, store.ProtocolUpload{
			ID: store.ID(), Owner: input.owner, RootID: input.root, Protocol: input.protocol, Path: input.file,
			Deferred: input.deferred, ExpectedSize: 256, UID: 1000, Namespace: "hidden-private-namespace",
		}, input.file, input.file, 100)
		if err != nil || !created {
			t.Fatal(created, err)
		}
		record.State = input.state
		if record.State == "failed" {
			record.ErrorCode = "permission_denied"
			record.CleanupError = "upload_cleanup_failed"
		}
		if err := s.store.SaveProtocolUpload(ctx, record); err != nil {
			t.Fatal(err)
		}
	}

	personal := readTaskActivity(t, s, f.key, http.StatusOK)
	if len(personal) != 2 {
		t.Fatalf("unexpected personal task scope: %#v", personal)
	}
	for _, task := range personal {
		if !strings.HasPrefix(task.TaskNumber, "U") || task.OtherAccount || task.ExpectedSize == nil || *task.ExpectedSize != 256 {
			t.Fatalf("unexpected personal row: %#v", task)
		}
		if task.Protocol == "webdav" && (task.Kind != "upload_finalize" || task.State != "completed" || task.Path != "own-takeover.png") {
			t.Fatalf("invalid takeover row: %#v", task)
		}
		if task.Protocol == "smb" && (task.Kind != "protocol_upload" || task.State != "registered" || task.Path != "own-session.jpg") {
			t.Fatalf("invalid protocol row: %#v", task)
		}
	}
	admin := readTaskActivity(t, s, f.adminKey, http.StatusOK)
	if len(admin) != 3 {
		t.Fatalf("administrator should see only authorized summaries: %#v", admin)
	}
	failed := 0
	for _, task := range admin {
		if !strings.HasPrefix(task.TaskNumber, "U") || !task.OtherAccount || task.Label != "Test root" || task.Path != "" || task.ExpectedSize != nil {
			t.Fatalf("unexpected administrative summary: %#v", task)
		}
		if task.State == "failed" {
			failed++
			if task.ErrorCode != "permission_denied" || task.CleanupError != "upload_cleanup_failed" {
				t.Fatalf("missing separate failure reasons: %#v", task)
			}
		}
	}
	if failed != 1 {
		t.Fatalf("expected one failed task, got %d", failed)
	}
	readTaskActivity(t, s, f.workerKey, http.StatusForbidden)
	readTaskActivity(t, s, "", http.StatusUnauthorized)
}

func TestTaskActivityGalleryReadsExistingState(t *testing.T) {
	f := newFixture(t)
	cfg := f.cfg.Snapshot()
	cfg.DataDirectory = filepath.Join(f.directory, "task-gallery-db")
	cfg.Galleries = []config.Gallery{{ID: "books", Label: "Books", RootID: "test", Directory: "books"}}
	s, err := New(cfg, f.configPath)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })

	if rows := readTaskActivity(t, s, f.key, http.StatusOK); len(rows) != 0 {
		t.Fatalf("unscanned gallery created a phantom task: %#v", rows)
	}
	s.galleryQueue.mu.Lock()
	count := len(s.galleryQueue.status)
	s.galleryQueue.mu.Unlock()
	if count != 0 {
		t.Fatal("reading the activity started a gallery scan")
	}

	r := httptest.NewRequest(http.MethodGet, "/api/v1/task-activity", nil)
	r.Header.Set("Authorization", "Bearer "+f.key)
	auth, ok := s.authenticate(httptest.NewRecorder(), r)
	if !ok {
		t.Fatal("fixture authentication failed")
	}
	g := s.indexedGalleries(auth, "books")[0]
	key := galleryQueueKey{owner: "oa", scope: g.Scope}
	now := time.Now()
	s.galleryQueue.mu.Lock()
	s.galleryQueue.status[key] = galleryQueueState{number: "I1224001-2026", pending: true, queuedAt: now}
	s.galleryQueue.mu.Unlock()
	rows := readTaskActivity(t, s, f.key, http.StatusOK)
	if len(rows) != 1 || rows[0].Kind != "gallery_scan" || rows[0].State != "queued" || rows[0].Label != "Books" {
		t.Fatalf("unexpected queued scan: %#v", rows)
	}
	if err := s.store.CompleteGalleryIndex(context.Background(), key.owner, key.scope, store.GalleryCheckpoint{UpdatedMS: now.UnixMilli(), Number: "I1224001-2026"}); err != nil {
		t.Fatal(err)
	}
	s.galleryQueue.mu.Lock()
	delete(s.galleryQueue.status, key)
	s.galleryQueue.mu.Unlock()
	rows = readTaskActivity(t, s, f.key, http.StatusOK)
	if len(rows) != 1 || rows[0].TaskNumber != "I1224001-2026" || rows[0].State != "completed" || rows[0].UpdatedMS != now.UnixMilli() {
		t.Fatalf("unexpected completed scan: %#v", rows)
	}
}

func readTaskActivity(t *testing.T, server *Server, key string, status int) []taskActivityView {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, "/api/v1/task-activity", nil)
	if key != "" {
		req.Header.Set("Authorization", "Bearer "+key)
	}
	response := httptest.NewRecorder()
	server.ServeHTTP(response, req)
	if response.Code != status {
		t.Fatalf("status=%d want=%d: %s", response.Code, status, response.Body)
	}
	if status != http.StatusOK {
		return nil
	}
	if strings.Contains(response.Body.String(), "hidden-private-namespace") || strings.Contains(response.Body.String(), "restricted-private.png") {
		t.Fatal("activity exposed private protocol metadata")
	}
	var result struct{ Items []taskActivityView }
	if err := json.Unmarshal(response.Body.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	return result.Items
}
