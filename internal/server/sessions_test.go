package server

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/a01lu01/nas-file-manager-server/internal/store"
)

func TestSessionOriginAndCookieAttributes(t *testing.T) {
	f := newFixture(t)
	f.app.config.PublicURL = "https://nfm.example.test"
	cookie := f.app.cookie("example", time.Now().Add(time.Minute))
	if !cookie.HttpOnly || !cookie.Secure || cookie.Path != "/" || cookie.SameSite != 3 {
		t.Fatal(cookie)
	}
	cleared := f.app.cookie("", time.Unix(1, 0))
	if cleared.MaxAge != -1 {
		t.Fatal("cookie was not revoked")
	}
	for _, origin := range []string{"https://other.example.test", "null", "https://nfm.example.test.evil"} {
		r := httptest.NewRequest("POST", "https://nfm.example.test/api/v1/session/logout", nil)
		r.Header.Set("Origin", origin)
		if f.app.sameOrigin(r) {
			t.Fatal("accepted cross-origin", origin)
		}
	}
	r := httptest.NewRequest("POST", "https://nfm.example.test/api/v1/session/logout", nil)
	r.Header.Set("Origin", "https://nfm.example.test")
	if !f.app.sameOrigin(r) {
		t.Fatal("rejected own origin")
	}
	status, _, _ := f.request("POST", "/api/v1/session/logout", "", "{}", map[string]string{"Origin": "https://other.example.test", "X-NFM-Request": "1"})
	if status != 403 {
		t.Fatal(status)
	}
}

func TestCreateDirectoryPreservesExistingContent(t *testing.T) {
	f := newFixture(t)
	os.WriteFile(filepath.Join(f.root, "kept"), []byte("keep"), 0600)
	status, _, _ := f.request("POST", "/api/v1/directories", f.key, `{"root_id":"test","path":"new"}`, nil)
	if status != 201 {
		t.Fatal(status)
	}
	for _, name := range []string{"kept", "new", "../outside"} {
		body, _ := json.Marshal(map[string]string{"root_id": "test", "path": name})
		status, _, _ = f.request("POST", "/api/v1/directories", f.key, string(body), nil)
		if status != 409 && status != 400 {
			t.Fatal(name, status)
		}
	}
	body, _ := os.ReadFile(filepath.Join(f.root, "kept"))
	if string(body) != "keep" {
		t.Fatal("existing file changed")
	}
	status, _, _ = f.request("POST", "/api/v1/directories", f.workerKey, `{"root_id":"test","path":"worker"}`, nil)
	if status != 403 {
		t.Fatal("worker gained directory access", status)
	}
}

func TestUploadListIsOwnerScoped(t *testing.T) {
	f := newFixture(t)
	status, _, _ := f.request("POST", "/api/v1/uploads", f.key, `{"root_id":"test","path":"owned.txt","size_bytes":0}`, map[string]string{"Idempotency-Key": "owner-scope-upload"})
	if status != 201 {
		t.Fatal(status)
	}
	status, body, _ := f.request("GET", "/api/v1/uploads", f.key, "", nil)
	if status != 200 || !strings.Contains(string(body), "owned.txt") {
		t.Fatal(status, string(body))
	}
	status, body, _ = f.request("GET", "/api/v1/uploads", f.adminKey, "", nil)
	if status != 200 || strings.Contains(string(body), "owned.txt") {
		t.Fatal("upload leaked across owners", status, string(body))
	}
}

func TestMissingNASCredentialLeavesQueuedJobUnclaimed(t *testing.T) {
	db, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	job, _, err := db.Submit(context.Background(), store.Job{Owner: "nas-1470-identity", Kind: "copy", Request: json.RawMessage(`{}`)}, "missing-login", "fingerprint", 10)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.ClaimWithNASOwners(context.Background(), []string{"oa"}); err == nil {
		t.Fatal("claimed another owner's intent")
	}
	queued, _ := db.GetJob(context.Background(), job.ID, job.Owner)
	if queued.State != "queued" {
		t.Fatal(queued.State)
	}
	claimed, err := db.ClaimWithNASOwners(context.Background(), []string{job.Owner})
	if err != nil || claimed.ID != job.ID || claimed.State != "running" {
		t.Fatal(claimed, err)
	}
}

func TestPublicPrefixScopesRoutesAndCookie(t *testing.T) {
	f := newFixture(t)
	f.http.Close()
	f.app.Close()
	c := f.cfg
	c.PublicURL = "https://nfm.example.test/nfm-dev/"
	app, err := New(c, f.configPath)
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	for _, value := range []struct {
		path   string
		status int
	}{{"/nfm-dev/", 200}, {"/", 404}, {"/readyz", 200}, {"/nfm-dev/api/v1/roots", 401}} {
		response := httptest.NewRecorder()
		app.ServeHTTP(response, httptest.NewRequest("GET", value.path, nil))
		if response.Code != value.status {
			t.Fatal(value.path, response.Code)
		}
	}
	if cookie := app.cookie("token", time.Now().Add(time.Minute)); cookie.Path != "/nfm-dev/" {
		t.Fatal(cookie)
	}
}

func TestTrustedOriginsAndDynamicCookieSecure(t *testing.T) {
	origin := func(scheme, host string) string { return scheme + "://" + host }
	publicOrigin := origin("https", "nfm.example.test")
	lanOrigin := origin("http", "127.0.0.1:8787")
	otherOrigin := origin("https", "other.example.test")

	f := newFixture(t)
	f.app.config.PublicURL = publicOrigin
	f.app.config.TrustedOrigins = []string{lanOrigin}

	lanReq := httptest.NewRequest("POST", lanOrigin+"/api/v1/session/logout", nil)
	lanReq.Header.Set("Origin", lanOrigin)
	if !f.app.sameOrigin(lanReq) {
		t.Fatal("rejected configured trusted_origin")
	}
	if cookie := f.app.cookieForRequest(lanReq, "tok", time.Now().Add(time.Minute)); cookie.Secure {
		t.Fatal("expected Secure=false for LAN HTTP request")
	}

	proxyHTTPS := httptest.NewRequest("POST", lanOrigin+"/api/v1/session", nil)
	proxyHTTPS.Header.Set("X-Forwarded-Proto", "https")
	proxyHTTPS.Header.Set("Origin", publicOrigin)
	if cookie := f.app.cookieForRequest(proxyHTTPS, "tok", time.Now().Add(time.Minute)); !cookie.Secure {
		t.Fatal("expected Secure=true for X-Forwarded-Proto: https")
	}

	status, body, _ := f.request("POST", "/api/v1/session/logout", "", "{}", map[string]string{"Origin": otherOrigin, "X-NFM-Request": "1"})
	if status != 403 || !strings.Contains(string(body), `"origin_not_allowed"`) {
		t.Fatalf("expected 403 origin_not_allowed, got %d %s", status, string(body))
	}
}
