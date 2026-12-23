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
	"testing/fstest"
	"time"
)

func consoleFixture(t *testing.T) *mediaConsole {
	w := profileWork(t)
	stop := w.startRecorder()
	t.Cleanup(stop)
	ui := newConsole(w, "https://nas.example/nfm-dev", fstest.MapFS{"index.html": &fstest.MapFile{Data: []byte("NFM Media")}})
	ui.encoders = []string{"libx264"}
	return ui
}
func callUI(t *testing.T, c *mediaConsole, method, uri, token, body string, want int) string {
	t.Helper()
	origin := c.origin
	if origin == "" {
		origin = "http://127.0.0.1:4179"
	}
	r := httptest.NewRequest(method, origin+uri, strings.NewReader(body))
	r.Header.Set("Origin", origin)
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("X-NFM-Console", "1")
	if token != "" {
		r.Header.Set("Authorization", "Bearer "+token)
	}
	out := httptest.NewRecorder()
	c.ServeHTTP(out, r)
	if out.Code != want {
		t.Fatalf("%s %s status %d instead of %d", method, uri, out.Code, want)
	}
	if out.Header().Get("Cache-Control") != "no-store" || out.Header().Get("Content-Security-Policy") == "" {
		t.Fatal("response headers")
	}
	return out.Body.String()
}
func loginUI(t *testing.T, c *mediaConsole, key string) string {
	var out struct{ Token string }
	data := callUI(t, c, "POST", "/api/session", key, "", 200)
	if json.Unmarshal([]byte(data), &out) != nil || !hexToken(out.Token, 64) {
		t.Fatal("no session")
	}
	return out.Token
}
func TestConsoleSessionAndLimits(t *testing.T) {
	c := consoleFixture(t)
	if callUI(t, c, "GET", "/", "", "", 200) != "NFM Media" {
		t.Fatal("missing entry")
	}
	callUI(t, c, "GET", "/api/overview", "", "", 401)
	token := loginUI(t, c, "")
	view := callUI(t, c, "GET", "/api/overview?node=1", token, "", 200)
	if !strings.Contains(view, "https://nas.example/nfm-dev/") || strings.Contains(view, c.work.c.Directory) {
		t.Fatal("unexpected view")
	}
	callUI(t, c, "POST", "/api/profiles", token, strings.Repeat("a", 5000), 400)
	callUI(t, c, "POST", "/api/profiles", token, `{"name":"course","settings":{"bogus":12}}`, 400)
	next := `{"name":"new","settings":{"crf":29,"encoder":"libx264","preset":"fast","threads":2}}`
	callUI(t, c, "POST", "/api/profiles", token, next, 200)
	callUI(t, c, "POST", "/api/profiles", token, strings.Replace(next, "29", "28", 1), 409)
	if !strings.Contains(callUI(t, c, "GET", "/api/profiles", token, "", 200), `"name":"new"`) {
		t.Fatal("missing saved profile")
	}
	callUI(t, c, "DELETE", "/api/session", token, "", 204)
	callUI(t, c, "GET", "/api/overview", token, "", 401)
	token = loginUI(t, c, "")
	c.sessions[sha256.Sum256([]byte(token))] = time.Now().Add(-time.Hour)
	callUI(t, c, "POST", "/api/profiles", token, next, 401)
}
func TestConsoleLANRequiresDedicatedKey(t *testing.T) {
	c := consoleFixture(t)
	c.origin = "https://media.example"
	key := strings.Repeat("f", 45)
	c.secret = sha256.Sum256([]byte(key))
	callUI(t, c, "POST", "/api/session", "", "", 401)
	callUI(t, c, "POST", "/api/session", strings.Repeat("x", 32), "", 401)
	token := loginUI(t, c, key)
	callUI(t, c, "GET", "/api/overview", token, "", 200)
	callUI(t, c, "GET", "/api/overview", key, "", 401)
	if !privateEndpoint("192.168.2.120:9443", c.origin) || privateEndpoint("0.0.0.0:8080", c.origin) || privateEndpoint("192.168.1.2:9000", "http://host") {
		t.Fatal("bind constraints")
	}
	for _, host := range []string{"https://other.example", "http://media.example", c.origin} {
		r := httptest.NewRequest("POST", host+"/api/session", nil)
		r.Header.Set("Authorization", "Bearer "+key)
		r.Header.Set("Origin", "https://other.example")
		r.Header.Set("X-NFM-Console", "1")
		w := httptest.NewRecorder()
		c.ServeHTTP(w, r)
		if w.Code != http.StatusForbidden {
			t.Fatal(w.Code)
		}
	}
}
func TestConsolePrivateSocket(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Unix domain socket is not used on Windows")
	}
	dir, err := os.MkdirTemp("/tmp", "nfm-ui-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	dir, err = filepath.EvalSymlinks(dir)
	if err != nil {
		t.Fatal(err)
	}
	sock := filepath.Join(dir, "app.sock")
	if err := os.WriteFile(sock, []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := consoleSocket(sock); err == nil {
		t.Fatal("reused regular file")
	}
	sock = filepath.Join(dir, "admin.sock")
	l, err := consoleSocket(sock)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	if info, err := os.Stat(sock); err != nil || !private(info, 0600) {
		t.Fatal("socket permissions")
	}
	if _, err := consoleSocket(sock); err == nil {
		t.Fatal("replaced live socket")
	}
}
