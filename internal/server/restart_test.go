package server

import (
	"bufio"
	"encoding/json"
	"fmt"
	"net"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/a01lu01/nas-file-manager-server/internal/config"
)

func TestRestartRejectsAPIAndInvalidRequests(t *testing.T) {
	f := newFixture(t)
	for _, tc := range []struct {
		key    string
		status int
	}{{"", 401}, {f.key, 403}, {f.adminKey, 403}, {f.workerKey, 403}} {
		status, _, _ := f.request("POST", "/api/v1/admin/settings/restart", tc.key, "{}", nil)
		if status != tc.status {
			t.Fatal(status)
		}
	}
	token := strings.Repeat("a", 32)
	for _, tc := range []struct {
		body   string
		status int
	}{
		{`{"receipt":"x"}`, 400},
		{fmt.Sprintf(`{"receipt":%q,"command":"ls"}`, token), 400},
		{fmt.Sprintf(`{"receipt":%q,"revision":"old"}`, token), 412},
		{fmt.Sprintf(`{"receipt":%q,"revision":%q}`, token, config.KeyHash("")), 503},
	} {
		f.app.restartDir = t.TempDir()
		rec := httptest.NewRecorder()
		f.app.submitRestart(rec, httptest.NewRequest("POST", "/", strings.NewReader(tc.body)))
		if rec.Code != tc.status {
			t.Fatal(rec.Code)
		}
	}
}

func TestRestartControlOnlySendsFixedHashes(t *testing.T) {
	f := newFixture(t)
	// Darwin limits Unix-domain socket names to 104 bytes.
	dir, err := os.MkdirTemp("/tmp", "nfm-r-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Remove(dir) })
	f.app.restartDir = dir
	sock, err := net.Listen("unix", filepath.Join(dir, "control.sock"))
	if err != nil {
		t.Fatal(err)
	}
	defer sock.Close()
	token := strings.Repeat("b", 32)
	revision := config.KeyHash("")
	for _, tc := range []struct {
		reply  string
		status int
	}{{"accepted", 202}, {"busy", 409}, {"unexpected", 503}} {
		received := make(chan string, 1)
		go func() {
			conn, e := sock.Accept()
			if e != nil {
				received <- ""
				return
			}
			defer conn.Close()
			conn.SetDeadline(time.Now().Add(3 * time.Second))
			line, _ := bufio.NewReader(conn).ReadString('\n')
			fmt.Fprintln(conn, tc.reply)
			received <- line
		}()
		rec := httptest.NewRecorder()
		payload := fmt.Sprintf(`{"receipt":%q,"revision":%q}`, token, revision)
		f.app.submitRestart(rec, httptest.NewRequest("POST", "/", strings.NewReader(payload)))
		if rec.Code != tc.status {
			t.Fatal(rec.Code)
		}
		if line := <-received; line != "restart "+config.KeyHash(token)+" "+revision+"\n" {
			t.Fatal("invalid request")
		}
	}
}

func TestRestartReceiptSurvivesSessionLossAndFailsClosed(t *testing.T) {
	f := newFixture(t)
	f.app.restartDir = t.TempDir()
	token := strings.Repeat("a", 32)
	write := func(state, revision string, age time.Duration) {
		data, _ := json.Marshal(map[string]any{"state": state, "ticket": config.KeyHash(token), "revision": revision, "updated": time.Now().Add(-age).Unix()})
		if err := os.WriteFile(filepath.Join(f.app.restartDir, "receipt.json"), data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	check := func(ticket, want string) {
		code, body, _ := f.request("GET", "/readyz", "", "", map[string]string{"X-NFM-Restart": ticket})
		var response map[string]string
		if code != 200 || json.Unmarshal(body, &response) != nil || response["restart"] != want || len(response) != 2 {
			t.Fatal(code, string(body))
		}
	}
	write("checking", f.app.settingsRevision, 0)
	check(token, "checking")
	check(strings.Repeat("b", 32), "unknown")
	write("ready", "outdated", 0)
	check(token, "revision_changed")
	write("ready", f.app.settingsRevision, 0)
	check(token, "ready")
	f.app.storageWatches = []watchStatus{{}}
	check(token, "partial")
	write("ready", f.app.settingsRevision, 11*time.Minute)
	check(token, "unknown")
	write("unexpected error data", "", 0)
	check(token, "unknown")
	code, _, _ := f.request("GET", "/readyz", "", "", map[string]string{"X-NFM-Restart": token, "Origin": "https://other.test"})
	if code != 400 {
		t.Fatal(code)
	}
}

func TestWatchActionRequiresMediaHostOptInAndLowerLimit(t *testing.T) {
	f := newFixture(t)
	dir, err := os.MkdirTemp("/tmp", "nfm-q-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	f.app.restartDir = dir
	sock, err := net.Listen("unix", filepath.Join(dir, "control.sock"))
	if err != nil {
		t.Fatal(err)
	}
	defer sock.Close()
	if f.app.canRaiseWatchLimit(8192) {
		t.Fatal("missing opt-in")
	}
	if err := os.WriteFile(filepath.Join(dir, "watch-limit-v1"), []byte("available\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if f.app.canRaiseWatchLimit(8192) {
		t.Fatal("no active media")
	}
	f.app.storageWatches = []watchStatus{{StorageWatch: config.StorageWatch{Media: true}}}
	if !f.app.canRaiseWatchLimit(8192) || f.app.canRaiseWatchLimit(0) || f.app.canRaiseWatchLimit(131072) || f.app.canRaiseWatchLimit(500000) {
		t.Fatal("invalid adjustment availability")
	}
}
