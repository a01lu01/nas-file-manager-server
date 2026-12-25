package main

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
	"time"
)

func makeTestPairingURI(t *testing.T, payload map[string]any) string {
	t.Helper()
	raw, err := json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	return "nfm-worker://pair?v=1&data=" + base64.RawURLEncoding.EncodeToString(raw)
}

func testUnpairedConsole(t *testing.T) (*mediaConsole, *workArea) {
	t.Helper()
	w := profileWork(t)
	w.c.NodeProtocol = "managed"
	var err error
	w.node, err = newControl(w, []string{"libx264"})
	if err != nil {
		t.Fatal(err)
	}
	w.node.setUnpaired()
	stop := w.startRecorder()
	t.Cleanup(stop)
	w.initPairing("none", "", "", nil)
	ui := newConsole(w, "", fstest.MapFS{"index.html": &fstest.MapFile{Data: []byte("NFM Media")}})
	ui.encoders = []string{"libx264"}
	w.pairConsole = ui
	return ui, w
}

func TestParsePairingCode(t *testing.T) {
	key := strings.Repeat("a", 40)
	uri := makeTestPairingURI(t, map[string]any{
		"url":         "https://nas.example:5301/nfm-dev/",
		"instance_id": testInstance,
		"node_id":     testNode,
		"key":         key,
		"label":       "office-linux",
	})
	got, err := parsePairingCode(uri)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got.URL != "https://nas.example:5301/nfm-dev/" || got.InstanceID != testInstance || got.NodeID != testNode || got.Key != key || got.Label != "office-linux" {
		t.Fatalf("unexpected payload: %+v", got)
	}

	// 支持新版安全主体名格式的 node_id（如 node-<18位hex>）
	principalURI := makeTestPairingURI(t, map[string]any{
		"url":         "https://nas.example:5301/nfm-dev/",
		"instance_id": testInstance,
		"node_id":     "node-0123456789abcdef12",
		"key":         key,
	})
	gotPrincipal, err := parsePairingCode(principalURI)
	if err != nil || gotPrincipal.NodeID != "node-0123456789abcdef12" {
		t.Fatalf("principal node_id should pass: got=%+v err=%v", gotPrincipal, err)
	}

	// 支持带填充的标准 Base64URL
	raw, _ := json.Marshal(map[string]any{"url": "https://nas.example/nfm", "key": key})
	padded := "nfm-worker://pair?v=1&data=" + base64.URLEncoding.EncodeToString(raw)
	if _, err := parsePairingCode(padded); err != nil {
		t.Fatalf("padded base64url should pass: %v", err)
	}

	badCases := []string{
		"",
		"http://nas.example/nfm",
		"nfm-worker://other?v=1&data=e30",
		"nfm-worker://pair?v=2&data=e30",
		"nfm-worker://pair?v=1&data=!!!",
		makeTestPairingURI(t, map[string]any{"url": "http://nas.example/nfm", "key": key}),
		makeTestPairingURI(t, map[string]any{"url": "https://nas.example/nfm", "key": "short"}),
		makeTestPairingURI(t, map[string]any{"url": "https://nas.example/nfm", "key": key, "instance_id": "bad"}),
		makeTestPairingURI(t, map[string]any{"url": "https://nas.example/nfm", "key": key, "node_id": "-bad"}),
		makeTestPairingURI(t, map[string]any{"url": "https://nas.example/nfm", "key": key, "node_id": "bad/node"}),
		makeTestPairingURI(t, map[string]any{"url": "https://nas.example/nfm", "key": key, "node_id": "a"}),
	}
	for _, bad := range badCases {
		if _, err := parsePairingCode(bad); err == nil {
			t.Fatalf("expected error for %q", bad)
		}
	}
}

func TestLoadStartupPairingPrecedence(t *testing.T) {
	w := profileWork(t)
	if _, err := loadStartupPairing(w.root, false); err == nil {
		t.Fatal("expected error when unpaired and console disabled")
	}
	got, err := loadStartupPairing(w.root, true)
	if err != nil || got.Source != "none" {
		t.Fatalf("expected none source, got %+v err=%v", got, err)
	}

	consoleKey := strings.Repeat("c", 40)
	if err := writeState(w.root, pairingFile, persistedPairing{
		Version:    1,
		ServerURL:  "https://console.example/nfm",
		APIKey:     consoleKey,
		InstanceID: testInstance,
		PairedAtMS: time.Now().UnixMilli(),
	}); err != nil {
		t.Fatal(err)
	}
	got, err = loadStartupPairing(w.root, true)
	if err != nil || got.Source != "console" || got.ServerURL != "https://console.example/nfm" || got.APIKey != consoleKey || got.InstanceID != testInstance {
		t.Fatalf("expected console pairing, got %+v err=%v", got, err)
	}

	envKey := strings.Repeat("e", 40)
	t.Setenv("NFM_SERVER_URL", "https://env.example/nfm")
	t.Setenv("NFM_API_KEY", envKey)
	got, err = loadStartupPairing(w.root, true)
	if err != nil || got.Source != "env" || got.ServerURL != "https://env.example/nfm" || got.APIKey != envKey {
		t.Fatalf("expected env precedence over console, got %+v err=%v", got, err)
	}
}

func TestConsolePairFirstBindDefaultsToPausedAndPersists0600(t *testing.T) {
	c, w := testUnpairedConsole(t)
	key := strings.Repeat("k", 48)
	w.pairProbe = func(_ context.Context, serverURL, apiKey, expectedInstance string) (*apiClient, string, error) {
		if serverURL != "https://nas.example:5301/nfm-dev" || apiKey != key || expectedInstance != testInstance {
			t.Fatalf("unexpected probe args: %s / %s / %s", serverURL, apiKey, expectedInstance)
		}
		api, err := newAPI(serverURL, apiKey)
		return api, testInstance, err
	}

	info := callUI(t, c, "GET", "/api/info", "", "", 200)
	if !strings.Contains(info, `"paired":false`) || !strings.Contains(info, `"pairingSource":"none"`) {
		t.Fatalf("unexpected initial info: %s", info)
	}

	token := loginUI(t, c, "")
	callUI(t, c, "POST", "/api/pair", "", `{}`, 401)
	uri := makeTestPairingURI(t, map[string]any{
		"url":         "https://nas.example:5301/nfm-dev/",
		"instance_id": testInstance,
		"key":         key,
	})
	body, _ := json.Marshal(map[string]string{"pairingCode": uri})
	res := callUI(t, c, "POST", "/api/pair", token, string(body), 200)
	if strings.Contains(res, key) {
		t.Fatal("pairing response leaked plaintext api key")
	}
	var got pairingResult
	if err := json.Unmarshal([]byte(res), &got); err != nil {
		t.Fatal(err)
	}
	if !got.Paired || got.PairingSource != "console" || got.Rotated || got.Intake.Mode != "paused" || got.ServerURL != "https://nas.example:5301/nfm-dev" {
		t.Fatalf("unexpected pairing result: %+v", got)
	}

	select {
	case <-w.pairReady:
	default:
		t.Fatal("expected pairReady channel to be closed after first bind")
	}
	if c.homeURL() != "https://nas.example:5301/nfm-dev/" {
		t.Fatalf("unexpected home URL: %s", c.homeURL())
	}
	f, err := w.root.Open(pairingFile)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	stat, err := f.Stat()
	if err != nil || !private(stat, 0o600) {
		t.Fatalf("expected 0600 pairing file, got mode %v err=%v", stat.Mode(), err)
	}
	var saved persistedPairing
	if found, err := readState(w.root, pairingFile, &saved); err != nil || !found || saved.APIKey != key || saved.InstanceID != testInstance {
		t.Fatalf("unexpected persisted pairing: found=%v err=%v", found, err)
	}

	overview := callUI(t, c, "GET", "/api/overview", token, "", 200)
	if strings.Contains(overview, key) || !strings.Contains(overview, `"paired":true`) || !strings.Contains(overview, `"pairingSource":"console"`) {
		t.Fatalf("unexpected overview after pair: %s", overview)
	}
}

type captureRoundTripper struct {
	lastAuth string
	lastURL  string
}

func (rt *captureRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	rt.lastAuth = req.Header.Get("Authorization")
	rt.lastURL = req.URL.String()
	rec := httptest.NewRecorder()
	rec.WriteHeader(http.StatusOK)
	return rec.Result(), nil
}

func TestConsolePairHotRotateKeyUpdatesSharedAPIClient(t *testing.T) {
	c, w := testUnpairedConsole(t)
	oldKey := strings.Repeat("1", 40)
	newKey := strings.Repeat("2", 40)
	rt := &captureRoundTripper{}
	baseAPI, err := newAPI("https://nas.example/nfm-dev", oldKey)
	if err != nil {
		t.Fatal(err)
	}
	baseAPI.http.Transport = rt
	baseAPI.renewals = baseAPI.separate()
	baseAPI.renewals.http.Transport = rt
	workerCopy := *baseAPI
	w.initPairing("console", "https://nas.example/nfm-dev", testInstance, baseAPI)
	c.setHome("https://nas.example/nfm-dev")
	if err := w.node.resetBinding(testInstance, testNode); err != nil {
		t.Fatal(err)
	}
	if err := w.node.change("auto", 1); err != nil && codeOf(err) != "intake_changed" {
		t.Fatal(err)
	}
	// 模拟旧密钥失效触发 disabled，热轮换后应自动恢复 waiting。
	w.node.fail(&apiFault{status: http.StatusUnauthorized, code: "unauthorized"})
	if w.node.state(time.Now()).State != "disabled" {
		t.Fatal("expected node disabled after 401")
	}

	w.pairProbe = func(_ context.Context, serverURL, apiKey, expectedInstance string) (*apiClient, string, error) {
		api, err := newAPI(serverURL, apiKey)
		return api, testInstance, err
	}
	token := loginUI(t, c, "")
	body, _ := json.Marshal(map[string]string{
		"serverURL": "https://nas.example/nfm-dev",
		"apiKey":    newKey,
	})
	res := callUI(t, c, "POST", "/api/pair", token, string(body), 200)
	var got pairingResult
	if err := json.Unmarshal([]byte(res), &got); err != nil {
		t.Fatal(err)
	}
	if !got.Rotated || got.Intake.Mode != "auto" || got.Intake.State != "waiting" {
		t.Fatalf("expected hot-rotate keeping auto and clearing disabled, got %+v", got)
	}

	for name, cli := range map[string]*apiClient{"base": baseAPI, "renewals": baseAPI.renewals, "workerCopy": &workerCopy} {
		resp, err := cli.request(t.Context(), http.MethodGet, "/api/v1/capabilities", nil)
		if err != nil {
			t.Fatalf("%s request failed: %v", name, err)
		}
		resp.Body.Close()
		if rt.lastAuth != "Bearer "+newKey {
			t.Fatalf("%s used stale Authorization header: %q", name, rt.lastAuth)
		}
	}
}

func TestConsolePairRejectsEnvManagedAndInstanceMismatch(t *testing.T) {
	c, w := testUnpairedConsole(t)
	key := strings.Repeat("m", 40)
	baseAPI, err := newAPI("https://nas.example/nfm-dev", key)
	if err != nil {
		t.Fatal(err)
	}
	w.initPairing("env", "https://nas.example/nfm-dev", testInstance, baseAPI)
	token := loginUI(t, c, "")
	body, _ := json.Marshal(map[string]string{"serverURL": "https://nas.example/nfm-dev", "apiKey": key})
	callUI(t, c, "POST", "/api/pair", token, string(body), 409)

	// 切换为 console 绑定，测试实例不一致与任务运行中禁止换绑
	w.initPairing("console", "https://nas.example/nfm-dev", testInstance, baseAPI)
	if err := w.node.resetBinding(testInstance, testNode); err != nil {
		t.Fatal(err)
	}
	otherInstance := strings.Repeat("b", 32)
	w.pairProbe = func(_ context.Context, serverURL, apiKey, expectedInstance string) (*apiClient, string, error) {
		if expectedInstance != "" && expectedInstance != otherInstance {
			return nil, "", fault("node_identity_mismatch")
		}
		api, err := newAPI(serverURL, apiKey)
		return api, otherInstance, err
	}
	callUI(t, c, "POST", "/api/pair", token, string(body), 400)

	// 模拟存在活跃任务，显式换绑实例必须被 409 pair_busy 拦截
	if err := writeState(w.root, "active.json", map[string]string{"test": "busy"}); err != nil {
		t.Fatal(err)
	}
	defer w.root.Remove("active.json")
	uri := makeTestPairingURI(t, map[string]any{
		"url":         "https://nas.example/nfm-dev",
		"instance_id": otherInstance,
		"key":         key,
	})
	switchBody, _ := json.Marshal(map[string]string{"pairingCode": uri})
	callUI(t, c, "POST", "/api/pair", token, string(switchBody), 409)
}

func TestConsolePairRejectsConsoleKeyConflict(t *testing.T) {
	c, _ := testUnpairedConsole(t)
	sharedKey := strings.Repeat("s", 40)
	c.origin = "https://media.example"
	c.secret = sha256.Sum256([]byte(sharedKey))
	token := loginUI(t, c, sharedKey)
	body, _ := json.Marshal(map[string]string{
		"serverURL": "https://nas.example/nfm-dev",
		"apiKey":    sharedKey,
	})
	res := callUI(t, c, "POST", "/api/pair", token, string(body), 400)
	if !strings.Contains(res, `"pair_key_conflict"`) {
		t.Fatalf("expected pair_key_conflict, got %s", res)
	}
}
