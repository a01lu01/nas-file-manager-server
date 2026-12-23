package main

import (
	"bufio"
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

func TestDesktopBootstrapAndIPCAuth(t *testing.T) {
	token := strings.Repeat("t", 48)
	key := strings.Repeat("k", 40)
	payload := `{"server_url":"https://nas.example/nfm-dev/","api_key":"` + key + `","ipc_token":"` + token + `"}` + "\n"
	boot, err := readDesktopBootstrap(bufio.NewReader(strings.NewReader(payload)))
	if err != nil || boot.ServerURL != "https://nas.example/nfm-dev/" || boot.APIKey != key || boot.IPCToken != token {
		t.Fatalf("unexpected bootstrap result: %+v err=%v", boot, err)
	}
	if _, err := readDesktopBootstrap(bufio.NewReader(strings.NewReader(`{"server_url":"https://nas.example","api_key":"short","ipc_token":"short"}` + "\n"))); err == nil {
		t.Fatal("expected short credentials to be rejected")
	}

	w := testNodeWork(t, "managed")
	ctx, cancel := context.WithCancelCause(t.Context())
	defer cancel(nil)

	addr, stop, err := w.serveDesktopIPC(ctx, token, cancel)
	if err != nil {
		t.Fatal(err)
	}
	defer stop()

	// 未携带 Bearer Token 必须拒绝
	resp, err := http.Get("http://" + addr + "/api/desktop/status")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 without token, got %d", resp.StatusCode)
	}

	// 携带正确 Bearer Token 返回完整状态
	req, _ := http.NewRequest(http.MethodGet, "http://"+addr+"/api/desktop/status", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 with valid token, got %d", resp.StatusCode)
	}
	var view desktopStatusView
	if err := json.NewDecoder(resp.Body).Decode(&view); err != nil || view.Version != version {
		t.Fatalf("unexpected status view: %+v err=%v", view, err)
	}

	// 切换暂停模式
	req2, _ := http.NewRequest(http.MethodPost, "http://"+addr+"/api/desktop/intake", strings.NewReader(`{"mode":"paused"}`))
	req2.Header.Set("Authorization", "Bearer "+token)
	req2.Header.Set("Content-Type", "application/json")
	resp2, err := http.DefaultClient.Do(req2)
	if err != nil {
		t.Fatal(err)
	}
	resp2.Body.Close()
	if resp2.StatusCode != http.StatusOK || w.node.state(w.samples.last).Mode != "paused" {
		t.Fatalf("failed to pause intake via desktop IPC: status=%d", resp2.StatusCode)
	}
}
