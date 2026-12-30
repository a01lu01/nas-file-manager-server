package server

import (
	"context"
	"encoding/json"
	"encoding/pem"
	"github.com/a01lu01/nas-file-manager-server/internal/config"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

type oaLab struct {
	acl     []nasACLRule
	offline bool

	*fixture
	mu                  sync.Mutex
	expiry, desc, email string
	mails               int
	account             nasAccount
}

func lifecycleLab(t *testing.T) *oaLab {
	t.Helper()
	f := newFixture(t)
	lab := &oaLab{fixture: f, expiry: "normal", email: "test1@example.test"}
	write := func(file, body string) string {
		p := filepath.Join(f.directory, file)
		if err := os.WriteFile(p, []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	write("passwd", "student:x:1201:100::/nonexistent:/bin/false\nother:x:1202:100::/nonexistent:/bin/false\n")
	write("group", "users:x:100:\nteam:x:1400:student,other\n")
	backend := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		lab.mu.Lock()
		defer lab.mu.Unlock()
		_ = r.ParseForm()
		field := func(key string) string { var s string; _ = json.Unmarshal([]byte(r.Form.Get(key)), &s); return s }
		var data any = map[string]any{}
		name := field("name")
		switch op := r.Form.Get("api") + ":" + r.Form.Get("method"); op {
		case "SYNO.API.Info:query":
			data = dsmV6Info
		case "SYNO.API.Auth:login":
			data = map[string]string{"sid": "simulated"}
		case "SYNO.API.Auth:logout":
		case "SYNO.Core.Group.Member:list":
			users := []map[string]string{}
			if field("group") == "team" {
				users = []map[string]string{{"name": "student"}, {"name": "other"}}
			}
			data = map[string]any{"users": users}
		case "SYNO.Core.ACL:get":
			if lab.offline {
				w.WriteHeader(503)
				return
			}
			data = map[string]any{"acl": lab.acl, "is_inherited": true, "change_permission": true}
		case "SYNO.Core.ACL:set":
			lab.acl = nil
			if field("file_path") != "/volume1/demo/collect" || r.Form.Get("acl_recur") != "false" || json.Unmarshal([]byte(r.Form.Get("rules")), &lab.acl) != nil {
				t.Error("unexpected grant scope")
			}
		case "SYNO.Core.User:get":
			expiry := lab.expiry
			if name == "other" {
				expiry = "now"
			}
			data = map[string]any{"users": []map[string]string{{"name": name, "expired": expiry, "email": lab.email}}}
		case "SYNO.Core.User:set":
			lab.expiry = field("expired")
		case "SYNO.Core.Group:admin_check":
			data = map[string]any{"groups": []map[string]any{{"name": name, "is_admin": false}}}
		case "SYNO.Core.Group:get":
			data = map[string]any{"groups": []map[string]any{{"name": name, "gid": 1401, "description": lab.desc}}}
		case "SYNO.Core.Group:create", "SYNO.Core.Group:set":
			lab.desc = field("description")
		case "SYNO.Core.SyslogClient.Log:list":
			data = map[string]any{"items": []dsmConnection{
				{Who: "student", Time: "2026/12/29 12:22:33", Descr: "User [student] from [example] via [SMB] logged out."},
				{Who: "other", Time: "2026/12/28 12:22:33", Descr: "User [other] from [example] via [SMB] logged in successfully."},
				{Who: "student", Time: "2026/12/21 12:22:33", Descr: "User [student] from [example] via [SMB] logged in successfully."}}}
		default:
			t.Errorf("unexpected mock operation %s", op)
			w.WriteHeader(400)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"success": true, "data": data})
	}))
	t.Cleanup(backend.Close)
	c := f.cfg.Snapshot()
	c.PublicURL = "http://127.0.0.1:8787/"
	c.DataDirectory = filepath.Join(f.directory, "oa-db")
	c.NAS = &config.NAS{Server: "192.0.2.6:445", IdentityDirectory: f.directory, SessionMinutes: 60, MaxSessions: 8, MaxConnections: 2}
	cfg := &config.AccountManagement{DSMURL: backend.URL, Username: "fixture-manager", PasswordFile: write("secret", "fake-secret"), CAFile: write("fixture.pem", string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: backend.Certificate().Raw}))), Groups: []string{"team", "newteam"}, Applications: map[string][]string{"oa": config.AccountOperations}, WelcomeMail: &config.WelcomeMail{Address: "mail.example.test:465", From: "fixture@example.test", Website: "https://nfm.example.test/"}}
	c.Administration = &config.Administration{Accounts: cfg}
	app, e := New(c, f.configPath)
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { app.Close() })
	app.sendWelcome = func(_ context.Context, _ config.WelcomeMail, recipient, user, pass string, _ []string) error {
		lab.mu.Lock()
		defer lab.mu.Unlock()
		if recipient != lab.email || user != "student" || pass != "" {
			t.Error("recipient mismatch")
		}
		lab.mails++
		return nil
	}
	f.app = app
	f.http = httptest.NewServer(app)
	t.Cleanup(f.http.Close)
	lab.account, e = app.accountIdentity(cfg, "student")
	if e != nil {
		t.Fatal(e)
	}
	return lab
}
func (l *oaLab) do(t *testing.T, method, path string, v any, want int) map[string]any {
	t.Helper()
	raw, _ := json.Marshal(v)
	status, b, _ := l.request(method, "/api/v1/nas/"+path, l.key, string(raw), map[string]string{"X-NFM-Actor": "staff", "X-NFM-Ticket": "ticket-1", "Idempotency-Key": "oa-test-unique"})
	if status != want {
		t.Fatalf("%s status %d want %d: %.200s", path, status, want, b)
	}
	var result map[string]any
	if err := json.Unmarshal(b, &result); err != nil {
		t.Fatal(err)
	}
	return result
}
func TestOALifecycle(t *testing.T) {
	l := lifecycleLab(t)
	const route = "accounts/student/expiration"
	v := l.do(t, "GET", route, nil, 200)
	date := time.Now().UTC().Add(5 * 24 * time.Hour).Format(time.DateOnly)
	input := map[string]any{"account_id": l.account.ID, "revision": v["revision"], "date": date}
	got := l.do(t, "POST", route, input, 200)
	if got["date"] != date {
		t.Fatal(got)
	}
	l.do(t, "POST", route, input, 412)
	input["revision"] = got["revision"]
	input["date"] = ""
	l.do(t, "POST", route, input, 200)
	l.mu.Lock()
	l.expiry = "now"
	l.mu.Unlock()
	input["revision"] = l.do(t, "GET", route, nil, 200)["revision"]
	l.do(t, "POST", route, input, 412)
	if view := l.do(t, "GET", "accounts/student/last-login", nil, 200); view["last_login_local"] != "2026-12-21 12:22:33" {
		t.Fatal(view)
	}
	g := l.do(t, "POST", "groups", map[string]string{"name": "newteam", "description": "Team"}, 201)
	change := map[string]any{"revision": g["revision"], "description": "Team two"}
	l.do(t, "POST", "groups/newteam", change, 200)
	l.do(t, "POST", "groups/newteam", change, 412)
	l.do(t, "POST", "groups/administrators", change, 403)
	l.do(t, "GET", "groups/unknown", nil, 403)
	q := l.do(t, "GET", "permission-history?actor=staff&ticket=ticket-1", nil, 200)
	if len(q["items"].([]any)) != 4 {
		t.Fatal(q)
	}
	if len(l.do(t, "GET", "permission-history?actor=other", nil, 200)["items"].([]any)) != 0 {
		t.Fatal("operator filter")
	}
}
func TestOAExpirationAndLoginParsing(t *testing.T) {
	now := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	for d, expected := range map[string]string{"now": "disabled", "normal": "unlimited", "2026/12/5": "scheduled", "2026/2/2": "due_or_elapsed", "invalid": "unavailable"} {
		if expirationFor("x", d, now).Status != expected {
			t.Fatal(d)
		}
	}
	if latestSuccessfulLogin([]dsmConnection{{Who: "e", Time: "2026/12/01 12:20:30", Descr: "User [e] from [example] failed."}}, "e") != "" {
		t.Fatal("failed login matched")
	}
	if strings.Contains(expirationFor("test", "now", now).Date, "now") {
		t.Fatal("raw leaked")
	}
}
