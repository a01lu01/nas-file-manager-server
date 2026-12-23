package main

import (
	"crypto/sha256"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func fixtureLogin(t *testing.T) *mediaConsole {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("Linux PAM helper fixture requires POSIX /bin/sh")
	}
	c := consoleFixture(t)
	c.origin = "https://worker.example"
	// Test with a private stand-in instead of ever submitting test data to a real account.
	bin := filepath.Join(t.TempDir(), "test-login")
	script := `#!/bin/sh
test "$#" = 4 && test "$1" = nfm-media-worker && test "$2" = worker || exit 2
test "$3" = 'authenticate(PAM_DISALLOW_NULL_AUTHTOK)' && test "$4" = acct_mgmt || exit 2
test -z "$NFM_API_KEY" || exit 2
IFS= read -r password || exit 2
test "$password" = '  test words  ' || exit 1
if IFS= read -r extra; then exit 2; fi
exit 0
`
	if err := os.WriteFile(bin, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("NFM_API_KEY", "not-for-helper")
	c.linux = &consoleLinuxLogin{account: "worker", helper: bin}
	return c
}

func TestConsoleLinuxLoginSession(t *testing.T) {
	c := fixtureLogin(t)
	if info := callUI(t, c, "GET", "/api/info", "", "", 200); !strings.Contains(info, `"linux":true`) || !strings.Contains(info, `"ssh":false`) || strings.Contains(info, "worker") {
		t.Fatal("unexpected login metadata")
	}
	body := `{"username":"worker","password":"  test words  "}`
	key := strings.Repeat("b", 48)
	c.secret = sha256.Sum256([]byte(key))
	callUI(t, c, "POST", "/api/session", key, body, 401)
	callUI(t, c, "POST", "/api/session", key, "", 401)
	reply := callUI(t, c, "POST", "/api/session", "", body, 200)
	var s struct{ Token string }
	if json.Unmarshal([]byte(reply), &s) != nil || !hexToken(s.Token, 64) || strings.Contains(reply, "test words") {
		t.Fatal("expected session token only")
	}
	callUI(t, c, "GET", "/api/overview", s.Token, "", 200)
	callUI(t, c, "DELETE", "/api/session", s.Token, "", 204)
	callUI(t, c, "GET", "/api/overview", s.Token, "", 401)
}

func TestConsoleLinuxRejectsInvalidInputBeforeHelper(t *testing.T) {
	c := fixtureLogin(t)
	c.linux.helper = filepath.Join(t.TempDir(), "missing")
	for _, body := range []string{
		"", `{}`, `{"username":"root","password":"example"}`,
		`{"username":"worker","password":""}`,
		`{"username":"worker","password":"a\nsecond"}`,
		`{"username":"worker","password":"abc\u0000"}`,
		`{"username":"worker","password":"abc","key":"x"}`,
		`{"username":"worker","password":"abc"}{}`,
		`{"username":"worker","password":"` + strings.Repeat("a", 513) + `"}`,
		`{"username":"worker","password":"abc"}` + strings.Repeat(" ", 4096),
	} {
		res := callUI(t, c, "POST", "/api/session", "", body, 401)
		if !strings.Contains(res, "invalid_credentials") {
			t.Fatal("expected generic login failure")
		}
	}
	r := httptest.NewRequest("POST", c.origin+"/api/session", strings.NewReader(`{"username":"worker","password":"example"}`))
	r.Header.Set("X-NFM-Console", "1")
	r.Header.Set("Origin", "https://wrong.example")
	out := httptest.NewRecorder()
	c.ServeHTTP(out, r)
	if out.Code != http.StatusForbidden {
		t.Fatal("wrong origin accepted")
	}
	callUI(t, c, "POST", "/api/session", "", `{"username":"worker","password":"example"}`, 503)
	if len(c.sessions) != 0 {
		t.Fatal("unexpected session on failure")
	}
}

func TestConsoleLinuxFailedAuthenticationAndConcurrentRequests(t *testing.T) {
	c := fixtureLogin(t)
	const bad = `{"username":"worker","password":"invalid"}`
	c.linux.mu.Lock()
	callUI(t, c, "POST", "/api/session", "", bad, 429)
	c.linux.mu.Unlock()
	callUI(t, c, "POST", "/api/session", "", bad, 401)
	callUI(t, c, "POST", "/api/session", "", bad, 429)
	c.linux.retryAfter = time.Time{}
	callUI(t, c, "POST", "/api/session", "", `{"username":"worker","password":"test words"}`, 401)
	if len(c.sessions) != 0 {
		t.Fatal("unexpected session on rejection")
	}
}

func TestConsoleLinuxRejectsMixedAccessModes(t *testing.T) {
	c := consoleFixture(t)
	t.Setenv("NFM_MEDIA_CONSOLE_PAMTESTER", "/nonexistent/helper")
	t.Setenv("NFM_MEDIA_CONSOLE_SOCKET", filepath.Join(t.TempDir(), "worker.sock"))
	t.Setenv("NFM_MEDIA_CONSOLE_ADDR", "")
	if _, err := c.listen(""); err == nil {
		t.Fatal("mixed SSH/PAM login")
	}
	t.Setenv("NFM_MEDIA_CONSOLE_SOCKET", "")
	t.Setenv("NFM_MEDIA_CONSOLE_ADDR", "192.168.2.120:4198")
	t.Setenv("NFM_MEDIA_CONSOLE_ORIGIN", "https://media.example")
	t.Setenv("NFM_MEDIA_CONSOLE_KEY_FILE", "/unused/key")
	if _, err := c.listen(""); err == nil || codeOf(err) != "console_auth_conflict" {
		t.Fatal("mixed key/PAM login")
	}
	t.Setenv("NFM_MEDIA_CONSOLE_KEY_FILE", "")
	if _, err := c.listen(""); err == nil || codeOf(err) != "console_pam_unavailable" {
		t.Fatal("missing login helper")
	}
}
