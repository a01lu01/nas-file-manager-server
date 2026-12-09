package server

import (
	"context"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/a01lu01/nas-file-manager-server/internal/config"
)

func TestNASAccountOpeningChecksScopeAndDeduplicatesMail(t *testing.T) {
	f := newFixture(t)
	const initial = "fake-initial-credential"
	const key = "opening-test-key"
	var mu sync.Mutex
	users, groups := filepath.Join(f.directory, "passwd"), filepath.Join(f.directory, "group")
	baseUsers := []byte("unmanaged:x:1200:100:Other account:/home/unmanaged:/bin/false\n")
	for filename, value := range map[string][]byte{
		users:  baseUsers,
		groups: []byte("users:x:100:\nclassroom:x:1400:\n"),
	} {
		if err := os.WriteFile(filename, value, 0600); err != nil {
			t.Fatal(err)
		}
	}
	var createCalls, mailCalls, stateCalls int
	expiry := "normal"
	created := false
	backend := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		r.ParseForm()
		target := r.Form.Get("api") + ":" + r.Form.Get("method")
		var data any = map[string]any{}
		switch target {
		case "SYNO.API.Auth:login":
			data = map[string]string{"sid": "test-session"}
		case "SYNO.API.Auth:logout":
		case "SYNO.Core.User:list":
			names := []map[string]string{{"name": "unmanaged"}}
			if created {
				names = append(names, map[string]string{"name": "nfm-student"})
			}
			data = map[string]any{"users": names, "total": len(names)}
		case "SYNO.Core.User:get":
			data = map[string]any{"users": []map[string]string{{"name": "nfm-student", "expired": expiry}}}
		case "SYNO.Core.User:set":
			stateCalls++
			if r.Form.Get("name") != `"nfm-student"` || json.Unmarshal([]byte(r.Form.Get("expired")), &expiry) != nil {
				t.Error("invalid DSM account state change")
			}
		case "SYNO.Core.User:create":
			createCalls++
			if r.Form.Get("name") != `"nfm-student"` || strings.Contains(r.URL.RawQuery, initial) {
				t.Error("unexpected DSM payload")
			}
			created = true
			if err := os.WriteFile(users, append(baseUsers, []byte("nfm-student:x:1310:100:Test:/home/student:/bin/false\n")...), 0600); err != nil {
				t.Error(err)
			}
		case "SYNO.Core.Group.Member:add":
			if err := os.WriteFile(groups, []byte("users:x:100:\nclassroom:x:1400:nfm-student\n"), 0600); err != nil {
				t.Error(err)
			}
		default:
			t.Errorf("unexpected backend call %s", target)
			w.WriteHeader(400)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"success": true, "data": data})
	}))
	t.Cleanup(backend.Close)
	cert := filepath.Join(f.directory, "fixture.pem")
	certPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: backend.Certificate().Raw})
	if err := os.WriteFile(cert, certPEM, 0600); err != nil {
		t.Fatal(err)
	}
	secret := filepath.Join(f.directory, "dsm-secret")
	if err := os.WriteFile(secret, []byte("fake-dsm-credential"), 0600); err != nil {
		t.Fatal(err)
	}
	c := f.cfg.Snapshot()
	c.DataDirectory = filepath.Join(f.directory, "account-db")
	c.PublicURL = "http://127.0.0.1:8787/"
	c.NAS = &config.NAS{Server: "192.0.2.6:445", IdentityDirectory: f.directory, SessionMinutes: 60, MaxSessions: 8, MaxConnections: 2}
	c.Administration = &config.Administration{Accounts: &config.AccountManagement{
		DSMURL: backend.URL, Username: "fixture-manager", PasswordFile: secret, CAFile: cert, UsersPrefix: "nfm-", Groups: []string{"classroom"},
		Applications: map[string][]string{"oa": {"read"}},
		WelcomeMail:  &config.WelcomeMail{Address: "mail.example.test:465", From: "welcome@example.test", Website: "https://nfm.example.test/"},
	}}
	s, err := New(c, f.configPath)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	s.sendWelcome = func(_ context.Context, cfg config.WelcomeMail, recipient, user, _ string, assigned []string) error {
		mu.Lock()
		defer mu.Unlock()
		mailCalls++
		if recipient != "student@example.test" || user != "nfm-student" || cfg.ShowPassword || !strings.Contains(strings.Join(assigned, ","), "classroom") {
			t.Error("incorrect welcome message context")
		}
		return nil
	}
	call := func(method, endpoint, token, body string, want int) string {
		t.Helper()
		w := httptest.NewRecorder()
		req := httptest.NewRequest(method, endpoint, strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("Idempotency-Key", key)
		s.ServeHTTP(w, req)
		if w.Code != want {
			t.Fatalf("%s %s: %d != %d %s", method, endpoint, w.Code, want, w.Body)
		}
		return w.Body.String()
	}
	input := `{"username":"nfm-student","password":"` + initial + `","email":"student@example.test","groups":["classroom"]}`
	call("POST", "/api/v1/nas/accounts", f.key, input, 403)
	first := call("POST", "/api/v1/nas/accounts", f.adminKey, input, 201)
	second := call("POST", "/api/v1/nas/accounts", f.adminKey, input, 200)
	if first != second || !strings.Contains(first, `"mail":"sent"`) {
		t.Fatal(first, second)
	}
	call("GET", "/api/v1/nas/account-openings", f.adminKey, "", 200)
	call("GET", "/api/v1/nas/account-openings", f.key, "", 403)
	rows := call("GET", "/api/v1/nas/accounts", f.key, "", 200)
	if !strings.Contains(rows, "nfm-student") || strings.Contains(rows, "unmanaged") {
		t.Fatal(rows)
	}
	var account nasAccount
	if err := json.Unmarshal([]byte(call("GET", "/api/v1/nas/accounts/nfm-student", f.adminKey, "", 200)), &account); err != nil {
		t.Fatal(err)
	}
	change := fmt.Sprintf(`{"account_id":%q,"enabled":false}`, account.ID)
	call("POST", "/api/v1/nas/accounts/nfm-student/state", f.key, change, 403)
	for range 2 {
		result := call("POST", "/api/v1/nas/accounts/nfm-student/state", f.adminKey, change, 200)
		if !strings.Contains(result, `"state":"disabled"`) {
			t.Fatal(result)
		}
	}
	raw, err := s.store.ReadMetadata(t.Context(), openingKey("admin", key))
	mu.Lock()
	defer mu.Unlock()
	if err != nil || strings.Contains(first+raw, initial) || createCalls != 1 || mailCalls != 1 || stateCalls != 1 {
		t.Fatal(err, createCalls, mailCalls)
	}
}

func TestACLChangeKeepsOtherPrincipalsAndOpaqueBackendFields(t *testing.T) {
	raw := []json.RawMessage{
		json.RawMessage(`{"name":"classroom","type":"group","permission":"ro","dsm_field":[3,4]}`),
		json.RawMessage(`{"name":"other","type":"group","permission":"rw"}`),
	}
	next, changed, err := changeShareACL(raw, shareAccessEntry{Name: "classroom", Type: "group", Permission: "rw"})
	if err != nil || !changed || string(next[1]) != string(raw[1]) || !strings.Contains(string(next[0]), `"dsm_field":[3,4]`) {
		t.Fatal(changed, err, next)
	}
	_, revision, err := aclRevision(next)
	_, reversed, second := aclRevision([]json.RawMessage{next[1], next[0]})
	if err != nil || second != nil || revision != reversed {
		t.Fatal(err, second, revision, reversed)
	}
}
