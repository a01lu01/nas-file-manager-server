package main

import (
	"bufio"
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"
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

func TestDesktopBootstrapPolicyAndSettingsIPC(t *testing.T) {
	token := strings.Repeat("p", 48)
	key := strings.Repeat("k", 40)
	payload := `{"server_url":"https://nas.example/nfm-dev/","api_key":"` + key + `","ipc_token":"` + token + `","policy":{"node_label":"mac-mini","threads":2,"quota_gib":32,"jobs":["verification","encoding"],"hours":null,"encode_threads":2,"max_load":75,"memory_gib":2,"timeout_s":7200,"x264":true,"x265":true,"gpu_enabled":true,"gpu_backend":"videotoolbox","gpu_device":-1,"gpu_quality":26,"gpu_preset":"balanced","gpu_min_vram_mib":0,"gpu_fallback_cpu":true,"gpu_hours":null,"reserve_gib":2,"cache_hours":24,"reuse":true,"auto_clean":true,"rate_mib_s":16,"range_kib":2048,"gallery_wait_s":3}}` + "\n"
	boot, err := readDesktopBootstrap(bufio.NewReader(strings.NewReader(payload)))
	if err != nil || boot.Policy == nil || boot.Policy.NodeLabel != "mac-mini" || boot.Policy.GPUBackend != "videotoolbox" {
		t.Fatalf("unexpected bootstrap policy: %+v err=%v", boot, err)
	}

	w := policyFixture(t)
	ctx, cancel := context.WithCancelCause(t.Context())
	defer cancel(nil)
	addr, stop, err := w.serveDesktopIPC(ctx, token, cancel)
	if err != nil {
		t.Fatal(err)
	}
	defer stop()

	doPost := func(path, body string) *http.Response {
		req, _ := http.NewRequest(http.MethodPost, "http://"+addr+path, strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("Content-Type", "application/json")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		return resp
	}

	// 任务运行期间保存设置须进入排空态（pending=true），任务完成后立即生效。
	old, finish := w.beginSlot("active.json")
	if old == nil {
		t.Fatal("expected active slot")
	}
	settingsBody := `{"node_label":"mac-office","threads":1,"quota_gib":32,"jobs":["verification","encoding"],"hours":null,"encode_threads":1,"max_load":70,"memory_gib":1,"timeout_s":3600,"x264":true,"x265":false,"gpu_enabled":true,"gpu_backend":"auto","gpu_device":-1,"gpu_quality":24,"gpu_preset":"quality","gpu_min_vram_mib":0,"gpu_fallback_cpu":true,"gpu_hours":null,"reserve_gib":1,"cache_hours":12,"reuse":true,"auto_clean":true,"rate_mib_s":10,"range_kib":1024,"gallery_wait_s":2}`
	resp := doPost("/api/desktop/settings", settingsBody)
	var saveResp struct {
		OK     bool              `json:"ok"`
		Policy desktopPolicyMeta `json:"policy"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&saveResp); err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || !saveResp.OK || !saveResp.Policy.Pending {
		t.Fatalf("expected pending drain save, status=%d resp=%+v", resp.StatusCode, saveResp)
	}
	finish()
	if w.currentArea().c.Rate != 10<<20 || w.currentArea().c.local.DesktopGPU == nil || w.currentArea().c.local.DesktopGPU.Preset != "quality" {
		t.Fatalf("expected updated settings after drain: rate=%d gpu=%+v", w.currentArea().c.Rate, w.currentArea().c.local.DesktopGPU)
	}

	// 缓存检查与确认校验
	badCache := doPost("/api/desktop/settings/cache", `{"action":"clear","confirm":false}`)
	badCache.Body.Close()
	if badCache.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 on unconfirmed clear, got %d", badCache.StatusCode)
	}
	okCache := doPost("/api/desktop/settings/cache", `{"action":"inspect","confirm":false}`)
	okCache.Body.Close()
	if okCache.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 on inspect cache, got %d", okCache.StatusCode)
	}

	// 单项自检
	badProbe := doPost("/api/desktop/settings/checks", `{"probe":"gpu"}`)
	badProbe.Body.Close()
	if badProbe.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 on unsupported desktop probe, got %d", badProbe.StatusCode)
	}
	diskProbe := doPost("/api/desktop/settings/checks", `{"probe":"disk"}`)
	var pr probeResult
	if err := json.NewDecoder(diskProbe.Body).Decode(&pr); err != nil {
		t.Fatal(err)
	}
	diskProbe.Body.Close()
	if diskProbe.StatusCode != http.StatusOK || !pr.OK {
		t.Fatalf("expected disk probe ok, status=%d pr=%+v", diskProbe.StatusCode, pr)
	}

	// 未宣告 videotoolbox 能力位时，心跳不应上报 videotoolbox，避免旧 Server 400。
	w.node.mu.Lock()
	w.node.hwBackends = []string{"videotoolbox", "nvenc"}
	w.node.execution = true
	w.node.videotoolbox = false
	w.node.mu.Unlock()
	if err := w.acceptReply(time.Now(), testInstance, allowedReply(w.node)); err != nil {
		t.Fatal(err)
	}
	pOld := w.pulse(t.Context())
	if len(pOld.HardwareBackends) != 1 || pOld.HardwareBackends[0] != "nvenc" {
		t.Fatalf("expected videotoolbox omitted on old server, got %v", pOld.HardwareBackends)
	}
	w.node.mu.Lock()
	w.node.videotoolbox = true
	w.node.mu.Unlock()
	pNew := w.pulse(t.Context())
	if len(pNew.HardwareBackends) != 2 || pNew.HardwareBackends[0] != "videotoolbox" {
		t.Fatalf("expected videotoolbox reported when supported, got %v", pNew.HardwareBackends)
	}
}
