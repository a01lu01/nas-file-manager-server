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
	"time"

	"github.com/a01lu01/nas-file-manager-server/internal/config"
	"github.com/a01lu01/nas-file-manager-server/internal/nas"
	"github.com/a01lu01/nas-file-manager-server/internal/store"
)

func TestNASAccountBatchPreviewExecuteRetryAndCancel(t *testing.T) {
	t.Run("legacy", func(t *testing.T) { exerciseBatchMail(t, false) })
	t.Run("custom", func(t *testing.T) { exerciseBatchMail(t, true) })
}
func exerciseBatchMail(t *testing.T, custom bool) {
	f := newFixture(t)
	var mu sync.Mutex
	passwdPath := filepath.Join(f.directory, "passwd")
	groupPath := filepath.Join(f.directory, "group")
	passwdLines := []string{"existing.user:x:1200:100:Existing:/home/existing.user:/bin/false"}
	devMembers := []string{}
	sharePerms := []map[string]any{
		{"name": "dev", "type": "group", "permission": "ro"},
	}
	if err := os.WriteFile(passwdPath, []byte(strings.Join(passwdLines, "\n")+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(groupPath, []byte("users:x:100:\ndev:x:1400:\n"), 0600); err != nil {
		t.Fatal(err)
	}

	failShareOnce := true
	negotiated := false
	createCalls := map[string]int{}
	mailCalls := map[string]int{}
	nextUID := 1300

	backend := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		_ = r.ParseForm()
		target := r.Form.Get("api") + ":" + r.Form.Get("method")
		var data any = map[string]any{}
		switch target {
		case "SYNO.API.Info:query":
			negotiated = true
			data = dsmV6Info
		case "SYNO.API.Auth:login":
			data = map[string]string{"sid": "batch-sid"}
		case "SYNO.API.Auth:logout":
		case "SYNO.Core.Group.Member:list":
			data = map[string]any{"users": []map[string]string{{"name": "admin"}}}
		case "SYNO.Core.User:get":
			data = map[string]any{"users": []map[string]string{{"name": "zhangsan", "email": "zhangsan@example.test", "expired": "normal"}}}
		case "SYNO.Core.User:create":
			if !negotiated || r.Form.Get("expired") != `"normal"` || r.Form.Get("notify_by_email") != "false" {
				t.Error("batch did not use the negotiated local account creation flow")
			}
			negotiated = false
			var name string
			_ = json.Unmarshal([]byte(r.Form.Get("name")), &name)
			createCalls[name]++
			nextUID++
			passwdLines = append(passwdLines, fmt.Sprintf("%s:x:%d:100:Staff:/home/%s:/bin/false", name, nextUID, name))
			if err := os.WriteFile(passwdPath, []byte(strings.Join(passwdLines, "\n")+"\n"), 0600); err != nil {
				t.Error(err)
			}
		case "SYNO.Core.Group.Member:change":
			var addMembers, removeMembers []string
			if json.Unmarshal([]byte(r.Form.Get("add_member")), &addMembers) != nil ||
				json.Unmarshal([]byte(r.Form.Get("remove_member")), &removeMembers) != nil ||
				len(removeMembers) != 0 {
				t.Errorf("unexpected batch group change payload: %v", r.Form)
			}
			devMembers = append(devMembers, addMembers...)
			if err := os.WriteFile(groupPath, []byte("users:x:100:\ndev:x:1400:"+strings.Join(devMembers, ",")+"\n"), 0600); err != nil {
				t.Error(err)
			}
		case "SYNO.Core.Share.Permission:get":
			data = map[string]any{"permissions": sharePerms}
		case "SYNO.Core.Share.Permission:set":
			if failShareOnce {
				failShareOnce = false
				_ = json.NewEncoder(w).Encode(map[string]any{"success": false, "error": map[string]int{"code": 500}})
				return
			}
			var incoming []map[string]any
			if err := json.Unmarshal([]byte(r.Form.Get("permissions")), &incoming); err != nil {
				t.Error(err)
			}
			sharePerms = incoming
		default:
			t.Errorf("unexpected DSM call %s", target)
			w.WriteHeader(400)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"success": true, "data": data})
	}))
	t.Cleanup(backend.Close)

	cert := filepath.Join(f.directory, "batch.pem")
	if err := os.WriteFile(cert, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: backend.Certificate().Raw}), 0600); err != nil {
		t.Fatal(err)
	}
	secret := filepath.Join(f.directory, "dsm-secret")
	if err := os.WriteFile(secret, []byte("fake-dsm-secret"), 0600); err != nil {
		t.Fatal(err)
	}

	c := f.cfg.Snapshot()
	c.DataDirectory = filepath.Join(f.directory, "batch-db")
	c.PublicURL = "http://127.0.0.1:8787/"
	c.NAS = &config.NAS{Server: "192.0.2.6:445", IdentityDirectory: f.directory, SessionMinutes: 60, MaxSessions: 8, MaxConnections: 2}
	c.Administration = &config.Administration{
		Accounts: &config.AccountManagement{
			DSMURL:         backend.URL,
			Username:       "fixture-manager",
			PasswordFile:   secret,
			CAFile:         cert,
			UsersPrefix:    "",
			ProtectedUsers: []string{"ceo"},
			Groups:         []string{"dev"},
			Shares:         []string{"Public"},
			WelcomeMail:    &config.WelcomeMail{ShowPassword: custom, Address: "mail.example.test:465", From: "welcome@example.test", Website: "https://nfm.example.test/"},
		},
	}
	s, err := New(c, f.configPath)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	s.sendWelcome = func(_ context.Context, cfg config.WelcomeMail, recipient, user, password string, _ []string) error {
		mu.Lock()
		defer mu.Unlock()
		if recipient != "zhangsan@example.test" || cfg.ShowPassword || password != "" {
			t.Error("unexpected welcome recipient or password")
		}
		if custom && (cfg.Title != "OA intake" || cfg.Body != "Private message") {
			t.Error("lost custom mail after resuming")
		}
		mailCalls[user]++
		if mailCalls[user] == 1 {
			return nas.ErrManagementRejected
		}
		return nil
	}

	call := func(method, endpoint, key, body string, want int) string {
		t.Helper()
		w := httptest.NewRecorder()
		req := httptest.NewRequest(method, endpoint, strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+f.adminKey)
		if key != "" {
			req.Header.Set("Idempotency-Key", key)
		}
		s.ServeHTTP(w, req)
		if w.Code != want {
			t.Fatalf("%s %s: got %d want %d body=%s", method, endpoint, w.Code, want, w.Body.String())
		}
		return w.Body.String()
	}

	// 1. 预检：验证受保护账号、已存在账号、重复用户名、非法群组与非法共享权限均能准确标出。
	previewRaw := call("POST", "/api/v1/nas/account-batches/preview", "", `{
		"items": [
			{"username":"ceo","password":"Pass123456"},
			{"username":"existing.user","password":"Pass123456"},
			{"username":"zhangsan","password":"Pass123456","groups":["dev"],"shares":[{"share":"Public","permission":"rw"}]},
			{"username":"zhangsan","password":"Pass123456","groups":["unknown"],"shares":[{"share":"Other","permission":"rw"}]}
		]
	}`, 200)
	var preview struct {
		Valid   bool                      `json:"valid"`
		Ready   int                       `json:"ready"`
		Blocked int                       `json:"blocked"`
		Items   []accountBatchPreviewItem `json:"items"`
	}
	if err := json.Unmarshal([]byte(previewRaw), &preview); err != nil {
		t.Fatal(err)
	}
	if preview.Valid || preview.Ready != 1 || preview.Blocked != 3 {
		t.Fatalf("unexpected preview summary: %+v", preview)
	}

	// 2. 提交合法批次：第 1 次执行共享权限故意失败，验证最终进入 failed 且建号与群组步骤已保留。
	batchPayload := `{
		"items": [
			{"username":"zhangsan","password":"SecretBatchPassword1!","email":"zhangsan@example.test","groups":["dev"],"shares":[{"share":"Public","permission":"rw"}]}
		]
	}`
	const notice = `"notification":{"send":true,"subject":"OA intake","body":"Private message"}`
	if custom {
		batchPayload = strings.Replace(batchPayload, `"groups":`, notice+`,"groups":`, 1)
		out := call("POST", "/api/v1/nas/account-batches/preview", "", strings.Replace(batchPayload, "Private message", "SecretBatchPassword1!", 1), 200)
		if !strings.Contains(out, "invalid_notification") || strings.Contains(out, "SecretBatchPassword1!") {
			t.Fatal("preview disclosure or missed validation")
		}
		// Authorization covers the first real-time send only, never a later item retry.
		batchPayload = strings.Replace(batchPayload, notice, strings.TrimSuffix(notice, "}")+`,"include_initial_password":true}`, 1)
	}
	createdRaw := call("POST", "/api/v1/nas/account-batches", "batch-idem-001", batchPayload, 202)
	if strings.Contains(createdRaw, "Private message") || strings.Contains(createdRaw, "SecretBatchPassword1!") {
		t.Fatal("disclosed notice")
	}
	var batch store.AccountBatch
	if err := json.Unmarshal([]byte(createdRaw), &batch); err != nil {
		t.Fatal(err)
	}
	// 幂等重放应返回同一批次（HTTP 200）。
	replayRaw := call("POST", "/api/v1/nas/account-batches", "batch-idem-001", batchPayload, 200)
	var replayed store.AccountBatch
	if err := json.Unmarshal([]byte(replayRaw), &replayed); err != nil || replayed.ID != batch.ID {
		t.Fatalf("expected idempotent replay, got %s", replayRaw)
	}

	waitBatch := func(wantState string) store.AccountBatch {
		t.Helper()
		deadline := time.Now().Add(5 * time.Second)
		for time.Now().Before(deadline) {
			var cur store.AccountBatch
			raw := call("GET", "/api/v1/nas/account-batches/"+batch.ID, "", "", 200)
			if err := json.Unmarshal([]byte(raw), &cur); err != nil {
				t.Fatal(err)
			}
			if cur.State == wantState && cur.Items[0].MailStep != "sending" {
				return cur
			}
			time.Sleep(30 * time.Millisecond)
		}
		t.Fatalf("timed out waiting for batch state %s", wantState)
		return store.AccountBatch{}
	}

	failedBatch := waitBatch("failed")
	if len(failedBatch.Items) != 1 || failedBatch.Items[0].AccountStep != "completed" || failedBatch.Items[0].GroupsStep != "completed" || failedBatch.Items[0].SharesStep != "failed" {
		t.Fatalf("unexpected failed batch detail: %+v", failedBatch)
	}

	// 3. 单条重试失败项：不重复建号，补齐共享权限与欢迎邮件，并清除内存明文密码。
	retryItem := "/api/v1/nas/account-batches/" + batch.ID + "/items/" + failedBatch.Items[0].ID + "/retry"
	retryRequest := "{}"
	if custom {
		call("POST", retryItem, "", retryRequest, 412)
		retryRequest = "{" + notice + "}"
	}
	call("POST", retryItem, "", retryRequest, 202)
	doneBatch := waitBatch("completed")
	if doneBatch.CompletedItems != 1 || doneBatch.FailedItems != 0 || doneBatch.Items[0].SharesStep != "completed" || doneBatch.Items[0].MailStep != "failed" {
		t.Fatalf("unexpected completed batch: %+v", doneBatch)
	}
	item := doneBatch.Items[0]
	route := "/api/v1/nas/account-batches/" + batch.ID + "/items/" + item.ID + "/retry-mail"
	retry := fmt.Sprintf(`{"confirm":true,"mail_stamp":%d}`, item.UpdatedMS)
	if custom {
		call("POST", route, "", retry, 412)
		retry = strings.TrimSuffix(retry, "}") + "," + notice + "}"
		call("POST", route, "", strings.Replace(retry, "Private message", "Different", 1), 412)
	}
	var sent store.AccountBatchItem
	if err := json.Unmarshal([]byte(call("POST", route, "", retry, 200)), &sent); err != nil || sent.MailStep != "sent" || sent.State != "completed" {
		t.Fatalf("retry: %+v %v", sent, err)
	}
	call("POST", route, "", retry, 412)
	call("POST", "/api/v1/nas/account-batches/"+batch.ID+"/items/"+item.ID+"/retry", "", `{}`, 409)
	mu.Lock()
	if createCalls["zhangsan"] != 1 || mailCalls["zhangsan"] != 2 {
		mu.Unlock()
		t.Fatalf("expected one create and two SMTP attempts, got create=%d mail=%d", createCalls["zhangsan"], mailCalls["zhangsan"])
	}
	mu.Unlock()
	s.batchSecretsMu.Lock()
	_, secretLeft := s.batchSecrets[doneBatch.Items[0].ID]
	s.batchSecretsMu.Unlock()
	if secretLeft {
		t.Fatal("expected plaintext password to be cleared from memory after completion")
	}

	// 4. 列出批次与取消接口可达性校验。
	listedRaw := call("GET", "/api/v1/nas/account-batches", "", "", 200)
	if !strings.Contains(listedRaw, batch.ID) || strings.Contains(listedRaw, "SecretBatchPassword1!") {
		t.Fatalf("unexpected batch list response: %s", listedRaw)
	}
	call("POST", "/api/v1/nas/account-batches/"+batch.ID+"/cancel", "", `{}`, 200)
}

func TestNASAccountBatchDynamicDSMGroupsValidation(t *testing.T) {
	f := newFixture(t)
	if err := os.WriteFile(filepath.Join(f.directory, "passwd"), []byte("existing.user:x:1200:100:Existing:/home/existing.user:/bin/false\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(f.directory, "group"), []byte("users:x:100:\ndept-a:x:65536:\n"), 0600); err != nil {
		t.Fatal(err)
	}

	backend := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		target := r.Form.Get("api") + ":" + r.Form.Get("method")
		var data any = map[string]any{}
		switch target {
		case "SYNO.API.Auth:login":
			data = map[string]string{"sid": "batch-dsm-groups-sid"}
		case "SYNO.API.Auth:logout":
		case "SYNO.Core.Group:list":
			data = map[string]any{
				"groups": []map[string]string{
					{"name": "administrators"},
					{"name": "users"},
					{"name": "temp-hidden"},
					{"name": "dept-a"},
				},
				"total": 4,
			}
		default:
			t.Errorf("unexpected DSM call %s", target)
			w.WriteHeader(400)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"success": true, "data": data})
	}))
	t.Cleanup(backend.Close)

	cert := filepath.Join(f.directory, "batch-dsm-groups.pem")
	if err := os.WriteFile(cert, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: backend.Certificate().Raw}), 0600); err != nil {
		t.Fatal(err)
	}
	secret := filepath.Join(f.directory, "batch-dsm-groups-secret")
	if err := os.WriteFile(secret, []byte("fake-dsm-secret"), 0600); err != nil {
		t.Fatal(err)
	}

	c := f.cfg.Snapshot()
	c.DataDirectory = filepath.Join(f.directory, "batch-dsm-groups-db")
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

	previewPayload := `{"items":[
		{"username":"ok.user","password":"Pass123456!","groups":["dept-a"]},
		{"username":"bad.excluded","password":"Pass123456!","groups":["temp-hidden"]},
		{"username":"bad.builtin","password":"Pass123456!","groups":["administrators"]},
		{"username":"bad.missing","password":"Pass123456!","groups":["ghost-group"]}
	]}`
	raw := call("POST", "/api/v1/nas/account-batches/preview", "", previewPayload, 200)
	var preview struct {
		Valid   bool                      `json:"valid"`
		Ready   int                       `json:"ready"`
		Blocked int                       `json:"blocked"`
		Items   []accountBatchPreviewItem `json:"items"`
	}
	if err := json.Unmarshal([]byte(raw), &preview); err != nil {
		t.Fatal(err)
	}
	if preview.Valid || preview.Ready != 1 || preview.Blocked != 3 || len(preview.Items) != 4 {
		t.Fatalf("unexpected dynamic groups batch preview: %+v", preview)
	}
	if preview.Items[0].Status != "ready" {
		t.Fatalf("expected item 0 ready, got %+v", preview.Items[0])
	}
	for _, idx := range []int{1, 2, 3} {
		if preview.Items[idx].Status != "blocked" || !strings.Contains(strings.Join(preview.Items[idx].Issues, ","), "invalid_group") {
			t.Fatalf("expected item %d blocked with invalid_group, got %+v", idx, preview.Items[idx])
		}
	}

	// 提交含非法群组的批次应返回 400 且不写入批次记录
	call("POST", "/api/v1/nas/account-batches", "batch-bad-group-001", previewPayload, 400)
}
