package server

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/a01lu01/nas-file-manager-server/internal/config"
)

func TestApplicationCallLogUploadChunkServiceAccountFS403(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root ignores chmod 0400 read-only permissions")
	}
	f := newFixture(t)
	if err := os.MkdirAll(filepath.Join(f.root, "oa"), 0700); err != nil {
		t.Fatal(err)
	}
	status, body, regHeaders := f.request(http.MethodPost, "/api/v1/uploads", f.key,
		`{"root_id":"test","path":"oa/secret-report.txt","size_bytes":5}`,
		map[string]string{
			"Content-Type":    "application/json",
			"Idempotency-Key": "idem-upload-acl-001",
		})
	if status != http.StatusCreated {
		t.Fatalf("expected 201 on registerUpload, got %d: %s", status, string(body))
	}
	regReqID := regHeaders.Get("X-Request-ID")
	var uploadResp struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(body, &uploadResp); err != nil || uploadResp.ID == "" {
		t.Fatalf("invalid upload response: %v %s", err, string(body))
	}

	matches, err := filepath.Glob(filepath.Join(f.root, "oa", "*.uploading"))
	if err != nil || len(matches) != 1 {
		t.Fatalf("expected one temp file under oa, got %v err=%v", matches, err)
	}
	tempFile := matches[0]
	if err := os.Chmod(tempFile, 0400); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(tempFile, 0600) })

	chunkStatus, chunkBody, chunkHeaders := f.request(http.MethodPut,
		"/api/v1/uploads/"+uploadResp.ID+"/content?offset=0", f.key, "hello", nil)
	if chunkStatus != http.StatusForbidden {
		t.Fatalf("expected 403 on chunk write to 0400 temp file, got %d: %s", chunkStatus, string(chunkBody))
	}
	chunkReqID := chunkHeaders.Get("X-Request-ID")

	queryStatus, queryBody, _ := f.request(http.MethodGet,
		"/api/v1/admin/application-calls?request_id="+chunkReqID, f.adminKey, "", nil)
	if queryStatus != http.StatusOK {
		t.Fatalf("expected 200 on application-calls query, got %d: %s", queryStatus, string(queryBody))
	}
	rawJSON := string(queryBody)
	for _, forbidden := range []string{f.key, "secret-report.txt", "offset=0", ".uploading", "idem-upload-acl"} {
		if strings.Contains(rawJSON, forbidden) {
			t.Fatalf("sensitive string %q leaked into call log JSON: %s", forbidden, rawJSON)
		}
	}

	var result struct {
		Calls      []appCallRecord `json:"calls"`
		Capacity   int             `json:"capacity"`
		Returned   int             `json:"returned"`
		TotalCount int             `json:"total_count"`
	}
	if err := json.Unmarshal(queryBody, &result); err != nil {
		t.Fatal(err)
	}
	if result.Capacity != appCallLogCapacity || result.Returned != 1 || len(result.Calls) != 1 {
		t.Fatalf("unexpected call log query envelope: %+v", result)
	}
	rec := result.Calls[0]
	if rec.RequestID != chunkReqID || rec.ApplicationID != "oa" || rec.Operation != "upload_chunk" ||
		rec.RootID != "test" || rec.Stage != "open_temp" || rec.Status != 403 || rec.Outcome != "error" ||
		rec.ErrorCode != "permission_denied" || rec.PermissionCause != "service_account_fs" ||
		rec.Hint != "check_temp_file_acl" || rec.Path != "/api/v1/uploads/{id}/content" {
		t.Fatalf("unexpected chunk 403 diagnostic record: %+v", rec)
	}

	regStatus, regBody, _ := f.request(http.MethodGet,
		"/api/v1/admin/application-calls?request_id="+regReqID, f.adminKey, "", nil)
	if regStatus != http.StatusOK {
		t.Fatalf("expected 200 querying register call, got %d", regStatus)
	}
	var regResult struct {
		Calls []appCallRecord `json:"calls"`
	}
	if err := json.Unmarshal(regBody, &regResult); err != nil || len(regResult.Calls) != 1 {
		t.Fatalf("expected 1 register call record, got %v %s", err, string(regBody))
	}
	if regResult.Calls[0].Outcome != "ok" || regResult.Calls[0].Stage != "readback" {
		t.Fatalf("unexpected register call record: %+v", regResult.Calls[0])
	}
}

func TestApplicationCallLogPermissionCausesFiltersAndRingBuffer(t *testing.T) {
	dir := t.TempDir()
	rwDir := filepath.Join(dir, "files")
	roDir := filepath.Join(dir, "ro")
	for _, p := range []string{rwDir, roDir} {
		if err := os.Mkdir(p, 0700); err != nil {
			t.Fatal(err)
		}
	}
	appKey := "nfm.oa." + strings.Repeat("a", 43)
	adminKey := "nfm.admin." + strings.Repeat("b", 43)
	cfg := config.Config{
		ListenAddress:    "127.0.0.1:8787",
		DataDirectory:    filepath.Join(dir, "db"),
		ConcurrentJobs:   1,
		MaxQueuedJobs:    100,
		MaxUploadBytes:   1 << 30,
		MaxActiveUploads: 128,
		Roots: []config.Root{
			{ID: "test", Backend: "delegated_local", Path: rwDir},
			{ID: "ro-root", Backend: "delegated_local", Path: roDir, ReadOnly: true},
		},
		Principals: []config.Principal{
			{
				ID: "oa", Kind: "application", Enabled: true, KeySHA256: config.KeyHash(appKey),
				Grants: []config.Grant{
					{RootID: "test", Permissions: []string{"list", "read", "upload"}},
					{RootID: "ro-root", Permissions: []string{"list", "read", "upload"}},
				},
			},
			{ID: "admin", Kind: "administrator", Enabled: true, KeySHA256: config.KeyHash(adminKey)},
		},
	}
	cfgPath := filepath.Join(dir, "config.json")
	rawCfg, err := json.Marshal(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cfgPath, rawCfg, 0600); err != nil {
		t.Fatal(err)
	}
	srv, err := New(cfg, cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	srv.applicationMounts = append(srv.applicationMounts, applicationMount{id: "offline-mount", available: false})
	t.Cleanup(func() { srv.Close() })
	httpSrv := httptest.NewServer(srv)
	t.Cleanup(httpSrv.Close)

	f := &fixture{t: t, app: srv, http: httpSrv, key: appKey, adminKey: adminKey}

	// 1. application_grant on ungranted root
	st, _, h1 := f.request(http.MethodGet, "/api/v1/files?root=ungranted", f.key, "", nil)
	if st != http.StatusForbidden {
		t.Fatalf("expected 403 for ungranted root, got %d", st)
	}
	reqGrant := h1.Get("X-Request-ID")

	// 2. read_only_root on read-only root directory creation
	st, _, h2 := f.request(http.MethodPost, "/api/v1/directories", f.key, `{"root_id":"ro-root","path":"sub"}`,
		map[string]string{"Content-Type": "application/json"})
	if st != http.StatusForbidden {
		t.Fatalf("expected 403 for read-only mkdir, got %d", st)
	}
	reqRO := h2.Get("X-Request-ID")

	// 3. mount_unavailable via unavailable applicationMount
	st, _, h3 := f.request(http.MethodGet, "/api/v1/files?root=offline-mount", f.key, "", nil)
	if st != http.StatusForbidden {
		t.Fatalf("expected 403 for unavailable mount, got %d", st)
	}
	reqMount := h3.Get("X-Request-ID")

	// 4. invalid app secret must be logged with stage=auth without exposing secret
	badSecret := strings.Repeat("z", 43)
	st, _, h4 := f.request(http.MethodGet, "/api/v1/roots", "nfm.oa."+badSecret, "", nil)
	if st != http.StatusUnauthorized {
		t.Fatalf("expected 401 for wrong app secret, got %d", st)
	}
	reqAuth := h4.Get("X-Request-ID")

	// 5. verify diagnostics records
	assertCause := func(reqID, expectedApp, expectedCause, expectedHint, expectedStage string) {
		t.Helper()
		qSt, qBody, _ := f.request(http.MethodGet, "/api/v1/admin/application-calls?request_id="+reqID, f.adminKey, "", nil)
		if qSt != http.StatusOK {
			t.Fatalf("query failed: %d %s", qSt, string(qBody))
		}
		if strings.Contains(string(qBody), badSecret) {
			t.Fatalf("secret leaked in call log: %s", string(qBody))
		}
		var out struct {
			Calls []appCallRecord `json:"calls"`
		}
		if err := json.Unmarshal(qBody, &out); err != nil || len(out.Calls) != 1 {
			t.Fatalf("expected 1 record for %s, got %s", reqID, string(qBody))
		}
		rec := out.Calls[0]
		if rec.ApplicationID != expectedApp || rec.PermissionCause != expectedCause || rec.Hint != expectedHint || rec.Stage != expectedStage {
			t.Fatalf("mismatch for %s: got %+v", reqID, rec)
		}
	}
	assertCause(reqGrant, "oa", "application_grant", "check_app_grant", "authorize")
	assertCause(reqRO, "oa", "read_only_root", "check_read_only_root", "authorize")
	assertCause(reqMount, "oa", "mount_unavailable", "check_mount_sync", "authorize")
	assertCause(reqAuth, "oa", "", "", "auth")

	// 6. admin access guard & query validation
	if st, _, _ := f.request(http.MethodGet, "/api/v1/admin/application-calls", f.key, "", nil); st != http.StatusForbidden {
		t.Fatalf("expected 403 for non-admin application key, got %d", st)
	}
	if st, _, _ := f.request(http.MethodGet, "/api/v1/admin/application-calls", "", "", nil); st != http.StatusUnauthorized {
		t.Fatalf("expected 401 without auth, got %d", st)
	}
	if st, _, _ := f.request(http.MethodGet, "/api/v1/admin/application-calls?outcome=bogus", f.adminKey, "", nil); st != http.StatusBadRequest {
		t.Fatalf("expected 400 for invalid outcome, got %d", st)
	}
	if st, _, _ := f.request(http.MethodGet, "/api/v1/admin/application-calls?limit=201", f.adminKey, "", nil); st != http.StatusBadRequest {
		t.Fatalf("expected 400 for limit=201, got %d", st)
	}
	if st, _, _ := f.request(http.MethodGet, "/api/v1/admin/application-calls?from_ms=200&through_ms=100", f.adminKey, "", nil); st != http.StatusBadRequest {
		t.Fatalf("expected 400 for inverted time range, got %d", st)
	}

	// 7. bounded ring buffer eviction & filter combinations
	ring := newAppCallLog(appCallLogCapacity)
	base := time.Now().UnixMilli()
	for i := 0; i < appCallLogCapacity+5; i++ {
		outcome := "ok"
		status := 200
		if i%2 == 1 {
			outcome = "error"
			status = 403
		}
		ring.append(appCallRecord{
			RequestID:     fmt.Sprintf("req-%04d", i),
			TimestampMS:   base + int64(i),
			ApplicationID: "oa",
			Method:        http.MethodGet,
			Path:          "/api/v1/files",
			Operation:     "files_list",
			Status:        status,
			Outcome:       outcome,
		})
	}
	if ring.countSnapshot() != appCallLogCapacity {
		t.Fatalf("expected count=%d, got %d", appCallLogCapacity, ring.countSnapshot())
	}
	all := ring.query(appCallFilter{Limit: maxAppCallsLimit})
	if len(all) != maxAppCallsLimit || all[0].RequestID != fmt.Sprintf("req-%04d", appCallLogCapacity+4) {
		t.Fatalf("expected newest entry first, got len=%d first=%+v", len(all), all[0])
	}
	filtered := ring.query(appCallFilter{
		ApplicationID: "oa",
		Operation:     "files_list",
		Outcome:       "error",
		FromMS:        base + 10,
		ThroughMS:     base + 15,
		Limit:         10,
	})
	if len(filtered) != 3 || filtered[0].RequestID != "req-0015" || filtered[2].RequestID != "req-0011" {
		t.Fatalf("unexpected filtered records: %+v", filtered)
	}
	evicted := ring.query(appCallFilter{RequestID: "req-0000"})
	if len(evicted) != 0 {
		t.Fatalf("expected oldest entry req-0000 to be evicted, got %+v", evicted)
	}
}
