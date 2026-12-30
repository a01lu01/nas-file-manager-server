package server

import (
	"context"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/a01lu01/nas-file-manager-server/internal/config"
	"github.com/a01lu01/nas-file-manager-server/internal/nas"
)

func TestNASAccountOpeningChecksScopeAndDeduplicatesMail(t *testing.T) {
	t.Run("legacy", func(t *testing.T) { exerciseOpening(t, false) })
	t.Run("custom", func(t *testing.T) { exerciseOpening(t, true) })
}

func exerciseOpening(t *testing.T, custom bool) {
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
	var createCalls, mailCalls, stateCalls, versionChecks int
	description := ""
	expiry := "normal"
	email := "student@example.test"
	created := false
	backend := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		r.ParseForm()
		target := r.Form.Get("api") + ":" + r.Form.Get("method")
		var data any = map[string]any{}
		switch target {
		case "SYNO.API.Info:query":
			versionChecks++
			data = dsmV6Info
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
			data = map[string]any{"users": []map[string]string{{"name": "nfm-student", "expired": expiry, "email": email, "description": description}}}
		case "SYNO.Core.User:set":
			if r.Form.Has("description") {
				if err := json.Unmarshal([]byte(r.Form.Get("description")), &description); err != nil {
					t.Error(err)
				}
				break
			}
			stateCalls++
			if r.Form.Get("name") != `"nfm-student"` || json.Unmarshal([]byte(r.Form.Get("expired")), &expiry) != nil {
				t.Error("invalid DSM account state change")
			}
		case "SYNO.Core.User:create":
			createCalls++
			if r.Form.Get("name") != `"nfm-student"` || strings.Contains(r.URL.RawQuery, initial) ||
				r.Form.Get("notify_by_email") != "false" || r.Form.Has("send_password") ||
				r.Form.Get("expired") != `"normal"` || r.Form.Has("passwd_never_expire") {
				t.Error("unexpected DSM payload")
			}
			created = true
			if err := os.WriteFile(users, append(baseUsers, []byte("nfm-student:x:1310:100:Test:/home/student:/bin/false\n")...), 0600); err != nil {
				t.Error(err)
			}
		case "SYNO.Core.Group.Member:list":
			data = map[string]any{"users": []map[string]string{{"name": "admin"}}}
		case "SYNO.Core.Group.Member:change":
			var group string
			var addMembers, removeMembers []string
			if json.Unmarshal([]byte(r.Form.Get("group")), &group) != nil ||
				json.Unmarshal([]byte(r.Form.Get("add_member")), &addMembers) != nil ||
				json.Unmarshal([]byte(r.Form.Get("remove_member")), &removeMembers) != nil {
				t.Errorf("invalid group change payload: %v", r.Form)
			}
			if group != "classroom" || len(addMembers) != 1 || addMembers[0] != "nfm-student" || len(removeMembers) != 0 {
				t.Errorf("unexpected group change payload: group=%q add=%v remove=%v", group, addMembers, removeMembers)
			}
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
		WelcomeMail:  &config.WelcomeMail{ShowPassword: custom, Address: "mail.example.test:465", From: "welcome@example.test", Website: "https://nfm.example.test/"},
	}}
	s, err := New(c, f.configPath)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	s.sendWelcome = func(_ context.Context, cfg config.WelcomeMail, recipient, user, password string, assigned []string) error {
		mu.Lock()
		defer mu.Unlock()
		mailCalls++
		wantPassword := custom && mailCalls == 1
		if custom && (cfg.Title != "OA onboarding" || cfg.Body != "Personal introduction") {
			t.Error("missing OA text")
		}
		if recipient != "student@example.test" || user != "nfm-student" || cfg.ShowPassword != wantPassword || (password == initial) != wantPassword || !wantPassword && password != "" || !strings.Contains(strings.Join(assigned, ","), "classroom") {
			t.Error("incorrect welcome message context")
		}
		if mailCalls == 1 {
			return errors.New("fixture lost final reply")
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
	if custom {
		input = strings.TrimSuffix(input, "}") + `,"notification":{"send":true,"subject":"OA onboarding","body":"Personal introduction","include_initial_password":true}}`
		call("POST", "/api/v1/nas/accounts", f.adminKey, strings.Replace(input, "Personal introduction", initial, 1), 400)
	}
	if !strings.Contains(call("GET", "/api/v1/admin/settings", f.adminKey, "", 200), `"media_mail":true`) {
		t.Fatal("legacy SMTP missed")
	}
	call("POST", "/api/v1/nas/accounts", f.key, input, 403)
	first := call("POST", "/api/v1/nas/accounts", f.adminKey, input, 201)
	second := call("POST", "/api/v1/nas/accounts", f.adminKey, input, 200)
	var opening accountOpening
	if first != second || json.Unmarshal([]byte(first), &opening) != nil || opening.State != "completed" || opening.Mail != "needs_verification" || opening.MailStamp == 0 {
		t.Fatal(first, second)
	}
	call("GET", "/api/v1/nas/account-openings", f.adminKey, "", 200)
	call("GET", "/api/v1/nas/account-openings", f.key, "", 403)
	retry := fmt.Sprintf(`{"confirm":true,"mail_stamp":%d}`, opening.MailStamp)
	route := "/api/v1/nas/account-openings/retry-mail"
	if custom {
		call("POST", route, f.adminKey, retry, 412)
		retry = strings.TrimSuffix(retry, "}") + `,"notification":{"send":true,"subject":"OA onboarding","body":"Personal introduction"}}`
		call("POST", route, f.adminKey, strings.Replace(retry, "Personal introduction", "altered", 1), 412)
		call("POST", "/api/v1/nas/accounts", f.adminKey, strings.Replace(input, "Personal introduction", "altered", 1), 409)
	}
	call("POST", route, f.key, retry, 403)
	call("POST", route, f.adminKey, `{"confirm":false,"mail_stamp":1}`, 400)
	call("POST", route, f.adminKey, fmt.Sprintf(`{"confirm":true,"mail_stamp":%d}`, opening.MailStamp-1), 412)
	mu.Lock()
	email = "replacement@example.test"
	mu.Unlock()
	call("POST", route, f.adminKey, retry, 412)
	mu.Lock()
	email = "student@example.test"
	mu.Unlock()
	sent := call("POST", route, f.adminKey, retry, 200)
	if !strings.Contains(sent, `"mail":"sent"`) || strings.Contains(sent, "mail_stamp") || strings.Contains(sent, "student@example.test") {
		t.Fatal(sent)
	}
	call("POST", route, f.adminKey, retry, 412)
	if call("POST", "/api/v1/nas/accounts", f.adminKey, input, 200) != sent {
		t.Fatal("creation replay did not retain mail outcome")
	}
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
	if versionChecks != 3 {
		t.Errorf("expected opening negotiation only on account writes (1 create + 2 state), got %d", versionChecks)
	}
	if err != nil || strings.Contains(first+raw, initial) || strings.Contains(first+raw, "Personal introduction") || createCalls != 1 || mailCalls != 2 || stateCalls != 1 {
		t.Errorf("opening summary: %v creates=%d sends=%d", err, createCalls, mailCalls)
	}
	mu.Unlock()
	if !custom {
		return
	}
	const base = "/api/v1/nas/accounts/nfm-student/"
	const notice = `"notification":{"send":true,"subject":"Team change","body":"OA private body"}`
	inputChange := fmt.Sprintf(`{"account_id":%q,"enabled":true,%s}`, account.ID, notice)
	sends := 0
	s.sendWelcome = func(_ context.Context, mail config.WelcomeMail, recipient, user, password string, groups []string) error {
		sends++
		if recipient != email || mail.Title != "Team change" || mail.Body != "OA private body" || password != "" || mail.ShowPassword {
			t.Error("change notice mismatch")
		}
		if sends == 1 {
			return nas.ErrManagementRejected
		}
		return nil
	}
	output := call("POST", base+"state", f.adminKey, inputChange, 200)
	var result struct {
		Mail  string
		Stamp int64  `json:"mail_stamp"`
		ID    string `json:"notification_id"`
	}
	if json.Unmarshal([]byte(output), &result) != nil || result.ID == "" || result.Mail != "failed" || result.Stamp <= 0 || !strings.Contains(output, `"state":"enabled"`) {
		t.Fatal(output)
	}
	if output != call("POST", base+"state", f.adminKey, inputChange, 200) {
		t.Fatal("replay changed result")
	}
	call("POST", base+"state", f.adminKey, strings.Replace(inputChange, "private", "new", 1), 409)
	retryBody := fmt.Sprintf(`{"account_id":%q,"confirm":true,"mail_stamp":%d,%s}`, account.ID, result.Stamp, notice)
	call("POST", base+"state/retry-mail", f.key, retryBody, 403)
	call("POST", base+"state/retry-mail", f.adminKey, strings.Replace(retryBody, "Team", "Spam", 1), 412)
	call("POST", base+"profile/retry-mail", f.adminKey, retryBody, 412)
	if !strings.Contains(call("POST", base+"state/retry-mail", f.adminKey, retryBody, 200), `"mail":"sent"`) {
		t.Fatal("retry not sent")
	}
	call("POST", base+"state/retry-mail", f.adminKey, retryBody, 412)
	raw, err = s.store.ReadMetadata(t.Context(), changeKey("admin", key))
	if err != nil || strings.Contains(raw, "OA private body") || !strings.Contains(raw, "notification_digest") || sends != 2 {
		t.Fatal("unsafe change record")
	}
	changeRequest := func(op, body string) {
		t.Helper()
		payload := fmt.Sprintf(`{"account_id":%q,%s,%s}`, account.ID, body, notice)
		if op == "notice" {
			payload = fmt.Sprintf(`{"account_id":%q,%s}`, account.ID, notice)
		}
		r := httptest.NewRequest("POST", base+op, strings.NewReader(payload))
		r.Header.Set("Authorization", "Bearer "+f.adminKey)
		r.Header.Set("Idempotency-Key", "new-change-"+op)
		w := httptest.NewRecorder()
		s.ServeHTTP(w, r)
		if w.Code != 200 || !strings.Contains(w.Body.String(), `"mail":"sent"`) {
			t.Fatal(w.Code, w.Body)
		}
	}
	changeRequest("profile", `"description":"Operations"`)
	changeRequest("group", `"group":"classroom","member":true`)
	changeRequest("notice", "")
	changeRequest("notice", "")
	history := call("GET", "/api/v1/nas/mail-records?mail=sent", f.adminKey, "", 200)
	if !strings.Contains(history, `"operation":"state"`) || strings.Contains(history, email) || strings.Contains(history, "private body") {
		t.Fatal(history)
	}
	changeRequest("state", `"enabled":false`)
	mu.Lock()
	defer mu.Unlock()
	if sends != 6 || description != "Operations" || stateCalls != 3 || expiry != "now" {
		t.Fatal("change was replayed or not delivered", sends, stateCalls)
	}
}

var dsmV6Info = map[string]any{
	"SYNO.API.Auth": map[string]any{"minVersion": 1, "maxVersion": 6, "path": "entry.cgi"},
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

func TestNASAccountGuardrailsPaginationAndAccountOnlyApp(t *testing.T) {
	f := newFixture(t)
	var passwdLines []string
	passwdLines = append(passwdLines, "admin:x:1024:100:Admin:/home/admin:/bin/false")
	passwdLines = append(passwdLines, "dsm-boss:x:1025:100:DSM Admin:/home/dsm-boss:/bin/false")
	passwdLines = append(passwdLines, "nfm-admin-user:x:1026:100:NFM Admin:/home/nfm-admin-user:/bin/false")
	passwdLines = append(passwdLines, "ceo-protected:x:1027:100:CEO:/home/ceo-protected:/bin/false")
	allDSMUsers := []string{"admin", "dsm-boss", "nfm-admin-user", "ceo-protected"}
	// 构造前 50 个全部为受保护账号、第 51–65 个为可管理正式员工账号，验证分页不会返回空页。
	protectedList := []string{"ceo-protected"}
	for i := 0; i < 48; i++ {
		name := fmt.Sprintf("svc-blocked-%02d", i)
		protectedList = append(protectedList, name)
		allDSMUsers = append(allDSMUsers, name)
		passwdLines = append(passwdLines, fmt.Sprintf("%s:x:%d:100:Blocked:/home/%s:/bin/false", name, 1100+i, name))
	}
	for i := 0; i < 15; i++ {
		name := fmt.Sprintf("zhang.san%02d", i)
		allDSMUsers = append(allDSMUsers, name)
		passwdLines = append(passwdLines, fmt.Sprintf("%s:x:%d:100:Staff:/home/%s:/bin/false", name, 1200+i, name))
	}
	if err := os.WriteFile(filepath.Join(f.directory, "passwd"), []byte(strings.Join(passwdLines, "\n")+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(f.directory, "group"), []byte("users:x:100:\ndev:x:1400:admin,dsm-boss,nfm-admin-user,ceo-protected,zhang.san00,zhang.san01,zhang.san02\ndevops:x:1401:zhang.san04\n"), 0600); err != nil {
		t.Fatal(err)
	}

	var changeMu sync.Mutex
	var changes []string
	backend := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		target := r.Form.Get("api") + ":" + r.Form.Get("method")
		var data any = map[string]any{}
		switch target {
		case "SYNO.API.Info:query":
			data = dsmV6Info
		case "SYNO.API.Auth:login":
			data = map[string]string{"sid": "guardrail-sid"}
		case "SYNO.API.Auth:logout":
		case "SYNO.Core.User:list":
			offset := 0
			_, _ = fmt.Sscanf(r.Form.Get("offset"), "%d", &offset)
			limit := 50
			_, _ = fmt.Sscanf(r.Form.Get("limit"), "%d", &limit)
			users := []map[string]string{}
			for i := offset; i < len(allDSMUsers) && i < offset+limit; i++ {
				expiry := "normal"
				if i%2 == 0 {
					expiry = "now"
				}
				users = append(users, map[string]string{"name": allDSMUsers[i], "expired": expiry, "email": "team@example.org", "description": "department"})
			}
			data = map[string]any{"users": users, "total": len(allDSMUsers)}
		case "SYNO.Core.User:get":
			var name string
			_ = json.Unmarshal([]byte(r.Form.Get("name")), &name)
			data = map[string]any{"users": []map[string]string{{"name": name, "expired": "normal", "email": "team@example.org", "description": "department"}}}
		case "SYNO.Core.User:set":
		case "SYNO.Core.Group.Member:change":
			changeMu.Lock()
			defer changeMu.Unlock()
			var name string
			var added, removed []string
			if json.Unmarshal([]byte(r.Form.Get("group")), &name) != nil || json.Unmarshal([]byte(r.Form.Get("add_member")), &added) != nil || json.Unmarshal([]byte(r.Form.Get("remove_member")), &removed) != nil {
				t.Error("invalid group request")
				w.WriteHeader(400)
				return
			}
			changes = append(changes, name)
			const staff = "zhang.san00"
			switch {
			case name == "dev" && slices.Equal(removed, []string{staff}) && len(added) == 0:
				if err := os.WriteFile(filepath.Join(f.directory, "group"), []byte("users:x:100:\ndev:x:1400:zhang.san01,zhang.san02\ndevops:x:1401:zhang.san04\nrotation:x:1402:\n"), 0600); err != nil {
					t.Error(err)
				}
			case name == "rotation" && slices.Equal(added, []string{staff}) && len(removed) == 0:
				if len(changes) == 2 {
					w.WriteHeader(503)
					return
				}
				file := filepath.Join(f.directory, "group")
				contents, err := os.ReadFile(file)
				if err != nil {
					t.Error(err)
				}
				if err = os.WriteFile(file, []byte(strings.Replace(string(contents), "rotation:x:1402:", "rotation:x:1402:"+staff, 1)), 0600); err != nil {
					t.Error(err)
				}
			default:
				t.Error("unexpected change")
				w.WriteHeader(400)
				return
			}
		case "SYNO.Core.Group.Member:list":
			data = map[string]any{"users": []map[string]string{{"name": "admin"}, {"name": "dsm-boss"}}}
		default:
			t.Errorf("unexpected DSM call %s", target)
			w.WriteHeader(400)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"success": true, "data": data})
	}))
	t.Cleanup(backend.Close)

	cert := filepath.Join(f.directory, "guardrail.pem")
	if err := os.WriteFile(cert, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: backend.Certificate().Raw}), 0600); err != nil {
		t.Fatal(err)
	}
	secret := filepath.Join(f.directory, "dsm-secret")
	if err := os.WriteFile(secret, []byte("fake-dsm-secret"), 0600); err != nil {
		t.Fatal(err)
	}

	c := f.cfg.Snapshot()
	c.DataDirectory = filepath.Join(f.directory, "guardrail-db")
	c.PublicURL = "http://127.0.0.1:8787/"
	c.NAS = &config.NAS{Server: "192.0.2.6:445", IdentityDirectory: f.directory, SessionMinutes: 60, MaxSessions: 8, MaxConnections: 2}
	c.Administration = &config.Administration{
		Users: []string{"nfm-admin-user"},
		Accounts: &config.AccountManagement{
			DSMURL:         backend.URL,
			Username:       "fixture-manager",
			PasswordFile:   secret,
			CAFile:         cert,
			UsersPrefix:    "",
			ProtectedUsers: protectedList,
			Groups:         []string{"dev", "rotation"},
		},
	}
	s, err := New(c, f.configPath)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })

	req := func(method, endpoint, token, body string, want int) string {
		t.Helper()
		w := httptest.NewRecorder()
		r := httptest.NewRequest(method, endpoint, strings.NewReader(body))
		r.Header.Set("Authorization", "Bearer "+token)
		s.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("%s %s: got %d want %d body=%s", method, endpoint, w.Code, want, w.Body.String())
		}
		return w.Body.String()
	}

	// 1. 验证分页跳过前 50 个受保护账号，直接返回 15 个可管理正式员工账号而非空页。
	var listed struct {
		Items      []nasAccount `json:"items"`
		NextOffset int          `json:"next_offset"`
	}
	if err := json.Unmarshal([]byte(req("GET", "/api/v1/nas/accounts", f.adminKey, "", 200)), &listed); err != nil {
		t.Fatal(err)
	}
	if len(listed.Items) != 15 || listed.Items[0].Name != "zhang.san00" || listed.NextOffset != 0 {
		t.Fatalf("unexpected paginated accounts: count=%d first=%+v next=%d", len(listed.Items), listed.Items, listed.NextOffset)
	}

	// The filtered page and inventory count use the same protected-user boundary.
	var filtered struct {
		Items        []nasAccount `json:"items"`
		ManagedTotal int          `json:"managed_total"`
	}
	if err := json.Unmarshal([]byte(req("GET", "/api/v1/nas/accounts?state=disabled&q=ZHANG.SAN0&include_total=1", f.adminKey, "", 200)), &filtered); err != nil {
		t.Fatal(err)
	}
	if len(filtered.Items) != 5 || filtered.ManagedTotal != 15 {
		t.Fatalf("filtered page with unfiltered manageable count: %+v", filtered)
	}
	for _, user := range filtered.Items {
		if user.State != "disabled" || !strings.HasPrefix(user.Name, "zhang.san0") {
			t.Fatalf("unexpected account in disabled search: %+v", user)
		}
	}
	req("GET", "/api/v1/nas/accounts?state=bogus", f.adminKey, "", 400)
	filtered.Items = nil
	if err := json.Unmarshal([]byte(req("GET", "/api/v1/nas/accounts?group=dev&state=disabled&q=ZHANG.SAN0&include_total=1", f.adminKey, "", 200)), &filtered); err != nil {
		t.Fatal(err)
	}
	if len(filtered.Items) != 2 || filtered.Items[0].Name != "zhang.san00" || filtered.Items[1].Name != "zhang.san02" || filtered.ManagedTotal != 15 {
		t.Fatalf("wrong group match or inventory total: %+v", filtered)
	}
	for _, group := range []string{"DEV", "devops", "administrators", "users", "root", "dev\x01", " dev", "a/b", "nonexistent", "\xff"} {
		body := req("GET", "/api/v1/nas/accounts?group="+url.QueryEscape(group), f.adminKey, "", 400)
		if !strings.Contains(body, `"field":"group"`) {
			t.Fatal(body)
		}
	}
	req("GET", "/api/v1/nas/accounts?group=dev&group=dev", f.adminKey, "", 400)
	req("GET", "/api/v1/nas/accounts?group=%", f.adminKey, "", 400)

	// 2. 验证三层护栏拦截：内置 admin、NFM 管理员、protected_users 以及实时 DSM administrators 组成员均拒绝写操作。
	for _, blocked := range []string{"admin", "nfm-admin-user", "ceo-protected"} {
		req("GET", "/api/v1/nas/accounts/"+blocked, f.adminKey, "", 403)
	}
	var boss nasAccount
	if err := json.Unmarshal([]byte(req("GET", "/api/v1/nas/accounts/dsm-boss", f.adminKey, "", 200)), &boss); err != nil {
		t.Fatal(err)
	}
	req("POST", "/api/v1/nas/accounts/dsm-boss/state", f.adminKey, fmt.Sprintf(`{"account_id":%q,"enabled":false}`, boss.ID), 403)

	// 3. 验证纯账号管理应用独立授权：不授予任何文件目录权限，但可调用已授权的账号接口，且完全隔离文件接口。
	var appList struct {
		Revision                 string   `json:"revision"`
		AccountManagementEnabled bool     `json:"account_management_enabled"`
		AllowedAccountOperations []string `json:"allowed_account_operations"`
	}
	if err := json.Unmarshal([]byte(req("GET", "/api/v1/admin/applications", f.adminKey, "", 200)), &appList); err != nil {
		t.Fatal(err)
	}
	if !appList.AccountManagementEnabled || len(appList.AllowedAccountOperations) == 0 {
		t.Fatalf("expected account management metadata in admin/applications: %+v", appList)
	}
	createAppBody := fmt.Sprintf(`{"revision":%q,"id":"oa-hr","label":"OA HR","enabled":true,"existing":false,"grants":[],"show_mounts":false,"account_operations":["read","state"]}`, appList.Revision)
	var createdApp struct {
		Key string `json:"key"`
	}
	if err := json.Unmarshal([]byte(req("POST", "/api/v1/admin/applications", f.adminKey, createAppBody, 201)), &createdApp); err != nil {
		t.Fatal(err)
	}
	if createdApp.Key == "" {
		t.Fatal("expected issued API key for account-only app")
	}
	if a := listed.Items[0]; a.Email == nil || *a.Email != "team@example.org" || a.HasEmail == nil || !*a.HasEmail || a.Description == nil {
		t.Fatal("missing profile")
	}
	if boss.Email != nil {
		t.Fatal("protected account profile")
	}
	for name, reason := range map[string]string{"admin": "invalid_or_protected", "zhang.san00": "occupied", "staff123": "available"} {
		if got := req("POST", "/api/v1/nas/account-availability", f.adminKey, fmt.Sprintf(`{"name":%q}`, name), 200); !strings.Contains(got, reason) {
			t.Fatal(got)
		}
	}
	lookup := "/api/v1/nas/account-lookup"
	if result := req("POST", lookup, f.adminKey, `{"email":"TEAM@example.org"}`, 200); strings.Count(result, "department") != 15 {
		t.Fatal(result)
	}
	if result := req("POST", lookup, f.adminKey, `{"email":"missing@example.org"}`, 200); strings.Contains(result, "zhang") {
		t.Fatal(result)
	}
	req("POST", lookup, createdApp.Key, `{"email":"team@example.org"}`, 403)
	ids := fmt.Sprintf(`{"account_ids":[%q,"missing"]}`, listed.Items[0].ID)
	if got := req("POST", lookup, createdApp.Key, ids, 200); !strings.Contains(got, "restricted") || strings.Contains(got, "team@example.org") || !strings.Contains(got, "not_found") {
		t.Fatal(got)
	}
	if got := req("POST", lookup, f.adminKey, ids, 200); !strings.Contains(got, "team@example.org") {
		t.Fatal(got)
	}
	uri := "/api/v1/nas/accounts/zhang.san00/groups"
	preview := fmt.Sprintf(`{"account_id":%q,"remove":["dev"]}`, listed.Items[0].ID)
	if result := req("POST", uri, f.adminKey, preview, 200); !strings.Contains(result, `"remove":["dev"]`) {
		t.Fatal(result)
	}
	req("POST", uri, f.adminKey, preview[:len(preview)-1]+`,"apply":true,"revision":"stale"}`, 412)
	req("GET", "/api/v1/nas/accounts/zhang.san00/access", createdApp.Key, "", 403)
	// 纯账号应用可以查询账号列表与修改启停，但不能建号，也不能访问任何文件接口。
	req("GET", "/api/v1/nas/accounts", createdApp.Key, "", 200)
	req("POST", "/api/v1/nas/accounts/zhang.san00/state", createdApp.Key, fmt.Sprintf(`{"account_id":%q,"enabled":true}`, listed.Items[0].ID), 200)
	req("POST", "/api/v1/nas/accounts", createdApp.Key, `{"username":"newuser","password":"Pass123456"}`, 403)
	req("GET", "/api/v1/files?root=test&path=.", createdApp.Key, "", 403)
	req("GET", "/api/v1/nas/mail-records", createdApp.Key, "", 403)
	req("POST", "/api/v1/nas/accounts/zhang.san00/notice", createdApp.Key, "{}", 403)
	req("POST", uri, createdApp.Key, preview, 403)
	// A failed second change must be resumed with a fresh plan, without repeating the first.
	delta := groupDelta{ID: listed.Items[0].ID, Add: []string{"rotation"}, Remove: []string{"dev"}}
	execute := func(input groupDelta, want int) (out struct {
		State     string
		Plan      groupPlan
		Confirmed []string
		Account   nasAccount
	}) { t.Helper(); b, err := json.Marshal(input); if err != nil {
		t.Fatal(err)
	}; resp := req("POST", uri, f.adminKey, string(b), want); if err := json.Unmarshal([]byte(resp), &out); err != nil {
		t.Fatal(err)
	}; return }
	plan := execute(delta, 200).Plan
	if len(plan.Remove) != 1 || len(plan.Add) != 1 || plan.Revision == "" {
		t.Fatal("missing preview", plan)
	}
	delta.Apply, delta.Revision = true, plan.Revision
	part := execute(delta, 200)
	if part.State != "partial" || !slices.Equal(part.Confirmed, []string{"dev"}) || len(part.Plan.Remove) != 0 || len(part.Plan.Add) != 1 {
		t.Fatal("unexpected partial", part)
	}
	execute(delta, 412)
	delta.Apply, delta.Revision = false, ""
	plan = execute(delta, 200).Plan
	if len(plan.Remove) != 0 || !slices.Equal(plan.Add, []string{"rotation"}) {
		t.Fatal(plan)
	}
	delta.Apply, delta.Revision = true, plan.Revision
	result := execute(delta, 200)
	if result.State != "completed" || !slices.Contains(result.Account.Groups, "rotation") || slices.Contains(result.Account.Groups, "dev") {
		t.Fatal(result)
	}
	changeMu.Lock()
	defer changeMu.Unlock()
	if !slices.Equal(changes, []string{"dev", "rotation", "rotation"}) {
		t.Fatal(changes)
	}

}

func TestNASDynamicGroupsSourcePaginationAndValidation(t *testing.T) {
	f := newFixture(t)
	passwdPath := filepath.Join(f.directory, "passwd")
	groupPath := filepath.Join(f.directory, "group")
	passwdLines := []string{"existing.staff:x:1200:100:Existing:/home/existing.staff:/bin/false"}
	groupMembers := map[string][]string{"dept-000": {}, "dept-101": {}}
	users := []map[string]string{{"name": "existing.staff", "expired": "normal"}}
	const staffCount = 54
	for i := range staffCount + 2 {
		name := fmt.Sprintf("team%02d", i)
		expiry, group := "now", "dept-101"
		if i == staffCount {
			expiry = "normal"
		} else if i > staffCount {
			group = "dept-000"
		}
		groupMembers[group] = append(groupMembers[group], name)
		if i < 50 {
			groupMembers["dept-100"] = append(groupMembers["dept-100"], name)
		}
		users = append(users, map[string]string{"name": name, "expired": expiry})
		passwdLines = append(passwdLines, fmt.Sprintf("%s:x:%d:100:Staff:/home/%s:/bin/false", name, 1400+i, name))
	}
	writeGroups := func() {
		lines := []string{"users:x:100:"}
		gid := 65536
		for name, members := range groupMembers {
			lines = append(lines, fmt.Sprintf("%s:x:%d:%s", name, gid, strings.Join(members, ",")))
			gid++
		}
		if err := os.WriteFile(groupPath, []byte(strings.Join(lines, "\n")+"\n"), 0600); err != nil {
			t.Error(err)
		}
	}
	if err := os.WriteFile(passwdPath, []byte(strings.Join(passwdLines, "\n")+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	writeGroups()

	// 构造 106 个 DSM 本地群组（含 4 个内置系统组、1 个 excluded_groups 屏蔽组、101 个业务组），验证分页读取超过 100 组。
	allGroups := []string{"administrators", "users", "http", "root", "temp-hidden"}
	for i := 0; i <= 101; i++ {
		allGroups = append(allGroups, fmt.Sprintf("dept-%03d", i))
	}
	createCalls := 0
	nextUID := 1300
	backend := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		target := r.Form.Get("api") + ":" + r.Form.Get("method")
		var data any = map[string]any{}
		switch target {
		case "SYNO.API.Info:query":
			data = dsmV6Info
		case "SYNO.API.Auth:login":
			data = map[string]string{"sid": "dsm-groups-sid"}
		case "SYNO.API.Auth:logout":
		case "SYNO.Core.Group:list":
			if r.Form.Get("version") != "1" {
				t.Errorf("expected SYNO.Core.Group:list version=1, got %q", r.Form.Get("version"))
			}
			offset, limit := 0, 100
			_, _ = fmt.Sscanf(r.Form.Get("offset"), "%d", &offset)
			_, _ = fmt.Sscanf(r.Form.Get("limit"), "%d", &limit)
			page := []map[string]string{}
			for i := offset; i < len(allGroups) && i < offset+limit; i++ {
				page = append(page, map[string]string{"name": allGroups[i]})
			}
			data = map[string]any{"groups": page, "total": len(allGroups)}
		case "SYNO.Core.Group.Member:list":
			data = map[string]any{"users": []map[string]string{{"name": "admin"}}}
		case "SYNO.Core.User:list":
			offset, limit := 0, 50
			_, _ = fmt.Sscanf(r.Form.Get("offset"), "%d", &offset)
			_, _ = fmt.Sscanf(r.Form.Get("limit"), "%d", &limit)
			end := min(offset+limit, len(users))
			data = map[string]any{"users": users[min(offset, end):end], "total": len(users)}
		case "SYNO.Core.User:get":
			var name string
			if json.Unmarshal([]byte(r.Form.Get("name")), &name) != nil || name == "" {
				t.Error("expected local profile name")
			}
			data = map[string]any{"users": []map[string]string{{"name": name, "expired": "normal", "email": "", "description": "staff"}}}
		case "SYNO.Core.User:create":
			createCalls++
			var name string
			_ = json.Unmarshal([]byte(r.Form.Get("name")), &name)
			nextUID++
			passwdLines = append(passwdLines, fmt.Sprintf("%s:x:%d:100:Staff:/home/%s:/bin/false", name, nextUID, name))
			if err := os.WriteFile(passwdPath, []byte(strings.Join(passwdLines, "\n")+"\n"), 0600); err != nil {
				t.Error(err)
			}
		case "SYNO.Core.Group.Member:change":
			var group string
			var addMembers, removeMembers []string
			if json.Unmarshal([]byte(r.Form.Get("group")), &group) != nil ||
				json.Unmarshal([]byte(r.Form.Get("add_member")), &addMembers) != nil ||
				json.Unmarshal([]byte(r.Form.Get("remove_member")), &removeMembers) != nil {
				t.Errorf("invalid group change payload: %v", r.Form)
			}
			for _, m := range addMembers {
				if !slices.Contains(groupMembers[group], m) {
					groupMembers[group] = append(groupMembers[group], m)
				}
			}
			for _, m := range removeMembers {
				groupMembers[group] = slices.DeleteFunc(groupMembers[group], func(existing string) bool { return existing == m })
			}
			writeGroups()
		default:
			t.Errorf("unexpected DSM call %s", target)
			w.WriteHeader(400)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"success": true, "data": data})
	}))
	t.Cleanup(backend.Close)

	cert := filepath.Join(f.directory, "dsm-groups.pem")
	if err := os.WriteFile(cert, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: backend.Certificate().Raw}), 0600); err != nil {
		t.Fatal(err)
	}
	secret := filepath.Join(f.directory, "dsm-groups-secret")
	if err := os.WriteFile(secret, []byte("fake-dsm-secret"), 0600); err != nil {
		t.Fatal(err)
	}

	c := f.cfg.Snapshot()
	c.DataDirectory = filepath.Join(f.directory, "dsm-groups-db")
	c.PublicURL = "http://127.0.0.1:8787/"
	c.NAS = &config.NAS{Server: "192.0.2.6:445", IdentityDirectory: f.directory, SessionMinutes: 60, MaxSessions: 8, MaxConnections: 2}
	c.Administration = &config.Administration{
		Users: []string{"nfm-admin-user"},
		Accounts: &config.AccountManagement{
			DSMURL:         backend.URL,
			Username:       "fixture-manager",
			PasswordFile:   secret,
			CAFile:         cert,
			GroupsSource:   "dsm",
			ExcludedGroups: []string{"temp-hidden"},
		},
	}
	s, err := New(c, f.configPath)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })

	call := func(method, endpoint, key, body string, want int) string {
		t.Helper()
		w := httptest.NewRecorder()
		r := httptest.NewRequest(method, endpoint, strings.NewReader(body))
		r.Header.Set("Authorization", "Bearer "+f.adminKey)
		if key != "" {
			r.Header.Set("Idempotency-Key", key)
		}
		s.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("%s %s: got %d want %d body=%s", method, endpoint, w.Code, want, w.Body.String())
		}
		return w.Body.String()
	}

	// 1. GET /api/v1/nas/groups 实时分页返回 102 个业务群组并排除内置组与 excluded_groups
	var grpResp struct {
		GroupsSource string   `json:"groups_source"`
		Groups       []string `json:"groups"`
	}
	if err := json.Unmarshal([]byte(call("GET", "/api/v1/nas/groups", "", "", 200)), &grpResp); err != nil {
		t.Fatal(err)
	}
	if grpResp.GroupsSource != "dsm" || len(grpResp.Groups) != 102 || grpResp.Groups[0] != "dept-000" || grpResp.Groups[101] != "dept-101" {
		t.Fatalf("unexpected dynamic groups response: source=%q count=%d", grpResp.GroupsSource, len(grpResp.Groups))
	}
	for _, forbidden := range []string{"administrators", "users", "http", "root", "temp-hidden"} {
		for _, got := range grpResp.Groups {
			if strings.EqualFold(got, forbidden) {
				t.Fatalf("forbidden group %q leaked in GET /api/v1/nas/groups", forbidden)
			}
		}
	}

	// 2. GET /api/v1/nas/accounts/capabilities 同步返回 groups_source="dsm" 与实时群组
	var capResp struct {
		GroupsSource string   `json:"groups_source"`
		Groups       []string `json:"groups"`
	}
	if err := json.Unmarshal([]byte(call("GET", "/api/v1/nas/accounts/capabilities", "", "", 200)), &capResp); err != nil {
		t.Fatal(err)
	}
	if capResp.GroupsSource != "dsm" || len(capResp.Groups) != 102 {
		t.Fatalf("unexpected capabilities groups: source=%q count=%d", capResp.GroupsSource, len(capResp.Groups))
	}

	const filter = "/api/v1/nas/accounts?group=dept-101&q=TEAM&state=disabled&include_total=1"
	type accountPage struct {
		Items        []nasAccount `json:"items"`
		NextOffset   int          `json:"next_offset"`
		ManagedTotal *int         `json:"managed_total"`
	}
	var first, rest accountPage
	if err := json.Unmarshal([]byte(call("GET", filter, "", "", 200)), &first); err != nil {
		t.Fatal(err)
	}
	if len(first.Items) != 50 || first.NextOffset != 51 || first.ManagedTotal == nil || *first.ManagedTotal != len(users) {
		t.Fatalf("unexpected filtered first page: %+v", first)
	}
	if err := json.Unmarshal([]byte(call("GET", fmt.Sprintf("%s&offset=%d", filter, first.NextOffset), "", "", 200)), &rest); err != nil {
		t.Fatal(err)
	}
	if len(rest.Items) != staffCount-50 || rest.NextOffset != 0 || rest.ManagedTotal != nil {
		t.Fatalf("unexpected filtered last page: %+v", rest)
	}
	for i, account := range append(first.Items, rest.Items...) {
		if account.Name != fmt.Sprintf("team%02d", i) || account.State != "disabled" {
			t.Fatal("invalid order or filtered membership", account)
		}
	}
	var exactPage accountPage
	if err := json.Unmarshal([]byte(call("GET", "/api/v1/nas/accounts?group=dept-100&state=disabled&include_total=1", "", "", 200)), &exactPage); err != nil ||
		len(exactPage.Items) != 50 || exactPage.NextOffset != 0 {
		t.Fatal("unexpected continuation when the last page is full", exactPage.NextOffset, err)
	}
	for _, group := range []string{"dept", "DEPT-101", "temp-hidden", "nonexistent-group"} {
		call("GET", "/api/v1/nas/accounts?group="+group, "", "", 400)
	}
	var noMatches accountPage
	if err := json.Unmarshal([]byte(call("GET", filter+"&offset=55", "", "", 200)), &noMatches); err != nil ||
		len(noMatches.Items) != 0 || noMatches.NextOffset != 0 {
		t.Fatal("filter returned accounts from a different group or state", noMatches, err)
	}

	// 3. 开户时传入内置组、排除组、不存在群组均在建号前拦截（绝不调用 SYNO.Core.User:create）
	for i, badGroup := range []string{"administrators", "users", "temp-hidden", "nonexistent-group"} {
		body := fmt.Sprintf(`{"username":"new.user%d","password":"Pass123456!","groups":[%q]}`, i, badGroup)
		call("POST", "/api/v1/nas/accounts", fmt.Sprintf("open-bad-group-%d", i), body, 400)
	}
	if createCalls != 0 {
		t.Fatalf("expected 0 user create calls for invalid groups, got %d", createCalls)
	}

	// 4. 传入第二页中的合法实时群组 dept-101 成功建号并加组
	call("POST", "/api/v1/nas/accounts", "open-valid-group-001", `{"username":"new.valid","password":"Pass123456!","groups":["dept-101"]}`, 201)
	if createCalls != 1 {
		t.Fatalf("expected 1 user create call, got %d", createCalls)
	}

	// 5. 调动改组接口拦截非法组并放行合法实时组
	var existing nasAccount
	if err := json.Unmarshal([]byte(call("GET", "/api/v1/nas/accounts/existing.staff", "", "", 200)), &existing); err != nil {
		t.Fatal(err)
	}
	call("POST", "/api/v1/nas/accounts/existing.staff/group", "", fmt.Sprintf(`{"account_id":%q,"group":"temp-hidden","member":true}`, existing.ID), 400)
	call("POST", "/api/v1/nas/accounts/existing.staff/group", "", fmt.Sprintf(`{"account_id":%q,"group":"nonexistent","member":true}`, existing.ID), 400)
	call("POST", "/api/v1/nas/accounts/existing.staff/group", "", fmt.Sprintf(`{"account_id":%q,"group":"dept-000","member":true}`, existing.ID), 200)
	if !slices.Contains(groupMembers["dept-000"], "existing.staff") {
		t.Fatalf("expected existing.staff added to dept-000, got %v", groupMembers["dept-000"])
	}
	call("POST", "/api/v1/nas/accounts/existing.staff/group", "", fmt.Sprintf(`{"account_id":%q,"group":"dept-000","member":false}`, existing.ID), 200)
	if slices.Contains(groupMembers["dept-000"], "existing.staff") {
		t.Fatalf("expected existing.staff removed from dept-000, got %v", groupMembers["dept-000"])
	}
}
