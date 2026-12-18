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
		case "SYNO.Core.Group.Member:list":
			data = map[string]any{"users": []map[string]string{{"name": "admin"}}}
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
	if err := os.WriteFile(filepath.Join(f.directory, "group"), []byte("users:x:100:\ndev:x:1400:\n"), 0600); err != nil {
		t.Fatal(err)
	}

	backend := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		target := r.Form.Get("api") + ":" + r.Form.Get("method")
		var data any = map[string]any{}
		switch target {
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
				users = append(users, map[string]string{"name": allDSMUsers[i]})
			}
			data = map[string]any{"users": users, "total": len(allDSMUsers)}
		case "SYNO.Core.User:get":
			var name string
			_ = json.Unmarshal([]byte(r.Form.Get("name")), &name)
			data = map[string]any{"users": []map[string]string{{"name": name, "expired": "normal"}}}
		case "SYNO.Core.User:set":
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
			Groups:         []string{"dev"},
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
	// 纯账号应用可以查询账号列表与修改启停，但不能建号，也不能访问任何文件接口。
	req("GET", "/api/v1/nas/accounts", createdApp.Key, "", 200)
	req("POST", "/api/v1/nas/accounts/zhang.san00/state", createdApp.Key, fmt.Sprintf(`{"account_id":%q,"enabled":true}`, listed.Items[0].ID), 200)
	req("POST", "/api/v1/nas/accounts", createdApp.Key, `{"username":"newuser","password":"Pass123456"}`, 403)
	req("GET", "/api/v1/files?root=test&path=.", createdApp.Key, "", 403)
}

func TestNASDynamicGroupsSourcePaginationAndValidation(t *testing.T) {
	f := newFixture(t)
	passwdPath := filepath.Join(f.directory, "passwd")
	groupPath := filepath.Join(f.directory, "group")
	passwdLines := []string{"existing.staff:x:1200:100:Existing:/home/existing.staff:/bin/false"}
	groupMembers := map[string][]string{"dept-000": {}, "dept-101": {}}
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
		case "SYNO.Core.User:create":
			createCalls++
			var name string
			_ = json.Unmarshal([]byte(r.Form.Get("name")), &name)
			nextUID++
			passwdLines = append(passwdLines, fmt.Sprintf("%s:x:%d:100:Staff:/home/%s:/bin/false", name, nextUID, name))
			if err := os.WriteFile(passwdPath, []byte(strings.Join(passwdLines, "\n")+"\n"), 0600); err != nil {
				t.Error(err)
			}
		case "SYNO.Core.Group.Member:add":
			var group string
			var members []string
			_ = json.Unmarshal([]byte(r.Form.Get("group")), &group)
			_ = json.Unmarshal([]byte(r.Form.Get("member")), &members)
			groupMembers[group] = append(groupMembers[group], members...)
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
}

