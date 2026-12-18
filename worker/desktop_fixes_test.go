package main

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"net/http"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// FIX-1 单测：5 核节点可正常接单 threads: 18 旧预设及 threads: 0 新预设，并按本机线程数上限执行编码。
func TestManagedProfileThreadsDecoupledFromWorkerCPUs(t *testing.T) {
	w := testNodeWork(t, "managed")
	w.c.CPUList = "0-4"
	w.c.Threads = 5

	crf24 := 24
	crf27 := 27

	makeProfile := func(name string, p encodingProfile) selectedProfile {
		t.Helper()
		sel, err := (settings{EncodingProfiles: map[string]encodingProfile{name: p}}).selectProfile(name)
		if err != nil {
			t.Fatalf("selectProfile(%s): %v", name, err)
		}
		return sel
	}

	// ① 现网 0.2.4/0.2.5 旧预设：threads: 18（高于 5 核节点），必须通过 canEncode 且保留原始 revision 摘要
	legacy18 := makeProfile("course-avc", encodingProfile{
		Encoder: "libx264", Preset: "fast", CRF: &crf27, Threads: 18,
	})
	// ② 未来 0.2.6 无 threads 新预设：threads: 0，必须通过 canEncode
	future0 := makeProfile("trial-avc", encodingProfile{
		Encoder: "libx264", Preset: "fast", CRF: &crf24, Threads: 0,
	})
	// ③ 超过硬上限 512 的非法预设仍必须拒收
	overLimit := makeProfile("too-wide", encodingProfile{
		Encoder: "libx264", Preset: "fast", CRF: &crf24, Threads: 513,
	})

	if !w.canEncode(legacy18) {
		t.Fatal("5-core node must accept managed profile with threads=18")
	}
	if !w.canEncode(future0) {
		t.Fatal("5-core node must accept managed profile with threads=0")
	}
	if w.canEncode(overLimit) {
		t.Fatal("managed profile with threads=513 must be rejected")
	}

	reply := allowedReply(w.node)
	reply.Profiles = []selectedProfile{legacy18, future0, overLimit}
	if err := w.acceptReply(time.Now(), testInstance, reply); err != nil {
		t.Fatal(err)
	}
	if got := len(w.allowedProfiles()); got != 2 {
		t.Fatalf("expected 2 allowed profiles, got %d (rejected=%d)", got, w.node.state(time.Now()).Rejected)
	}
	if got := w.node.state(time.Now()).Rejected; got != 1 {
		t.Fatalf("expected 1 rejected profile, got %d", got)
	}

	// 核验实际编码线程夹紧规则
	if got := effectiveEncodeThreads(legacy18.Settings.Threads, w.c.Threads); got != 5 {
		t.Fatalf("expected min(18, 5)=5, got %d", got)
	}
	if got := effectiveEncodeThreads(future0.Settings.Threads, w.c.Threads); got != 5 {
		t.Fatalf("expected threads=0 to use worker threads=5, got %d", got)
	}
	if got := effectiveEncodeThreads(2, w.c.Threads); got != 2 {
		t.Fatalf("expected min(2, 5)=2, got %d", got)
	}
}

// FIX-2 单测：宿主通过回环 IPC 注入主机 CPU 时钟采样，验证校验、TTL 过期与 delta 百分比计算。
func TestInjectedHostCPUSampling(t *testing.T) {
	t.Cleanup(func() {
		injectedHostCPU.mu.Lock()
		injectedHostCPU.total = 0
		injectedHostCPU.idle = 0
		injectedHostCPU.updatedAt = time.Time{}
		injectedHostCPU.mu.Unlock()
	})

	now := time.Now()
	setInjectedHostCPU(1000, 700, now)
	tot, idle, ok := readInjectedHostCPU(now.Add(2 * time.Second))
	if !ok || tot != 1000 || idle != 700 {
		t.Fatalf("unexpected injected reading: total=%d idle=%d ok=%v", tot, idle, ok)
	}
	if _, _, staleOK := readInjectedHostCPU(now.Add(injectedHostCPUTTL + time.Second)); staleOK {
		t.Fatal("stale injected CPU reading should expire")
	}

	var s sampler
	if first := s.cpuDelta(1000, 700); first != nil {
		t.Fatalf("first delta should be nil, got %v", *first)
	}
	// total +400, idle +300 => busy 100 / 400 = 25%
	second := s.cpuDelta(1400, 1000)
	if second == nil || math.Abs(*second-25.0) > 0.01 {
		t.Fatalf("expected ~25.0%% CPU usage, got %v", second)
	}

	// 验证桌面回环接口 POST /api/desktop/host-cpu
	w := testNodeWork(t, "managed")
	token := strings.Repeat("c", 48)
	ctx, cancel := context.WithCancelCause(t.Context())
	defer cancel(nil)
	addr, stop, err := w.serveDesktopIPC(ctx, token, cancel)
	if err != nil {
		t.Fatal(err)
	}
	defer stop()

	badReq, _ := http.NewRequest(http.MethodPost, "http://"+addr+"/api/desktop/host-cpu", strings.NewReader(`{"total":100,"idle":200}`))
	badReq.Header.Set("Authorization", "Bearer "+token)
	badResp, err := http.DefaultClient.Do(badReq)
	if err != nil {
		t.Fatal(err)
	}
	badResp.Body.Close()
	if badResp.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 for idle > total, got %d", badResp.StatusCode)
	}

	goodReq, _ := http.NewRequest(http.MethodPost, "http://"+addr+"/api/desktop/host-cpu", strings.NewReader(`{"total":2000,"idle":1500}`))
	goodReq.Header.Set("Authorization", "Bearer "+token)
	goodResp, err := http.DefaultClient.Do(goodReq)
	if err != nil {
		t.Fatal(err)
	}
	goodResp.Body.Close()
	if goodResp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 for valid host-cpu sample, got %d", goodResp.StatusCode)
	}
	tot, idle, ok = readInjectedHostCPU(time.Now())
	if !ok || tot != 2000 || idle != 1500 {
		t.Fatalf("IPC injection did not update store: total=%d idle=%d ok=%v", tot, idle, ok)
	}
}

// FIX-3 单测：拉取原片遇到 source_changed / not_found / precondition_failed 时必须清理 active.json 释放槽位，不进入无限续租死循环。
func TestUnrecoverableInputErrorClearsActiveCheckpointWithoutRenewLoop(t *testing.T) {
	cases := []struct {
		code   string
		status int
	}{
		{code: "source_changed", status: http.StatusConflict},
		{code: "not_found", status: http.StatusNotFound},
		{code: "precondition_failed", status: http.StatusPreconditionFailed},
	}

	for _, tc := range cases {
		t.Run(tc.code, func(t *testing.T) {
			task := sampleLease()
			w, _ := testWork(t, task)
			w.c.Quota = 16 << 20
			active := activeCheck{Instance: testInstance, Task: task}

			var claimed atomic.Int32
			var renewed atomic.Int32
			api := recordingAPI(t, active, func(resp http.ResponseWriter, req *http.Request) {
				switch {
				case strings.HasSuffix(req.URL.Path, "/claim"):
					if claimed.Add(1) == 1 {
						leaseResp := task
						leaseResp.ExpiresMS = time.Now().Add(time.Minute).UnixMilli()
						resp.Header().Set("Date", time.Now().UTC().Format(http.TimeFormat))
						_ = json.NewEncoder(resp).Encode(leaseResp)
						return
					}
					resp.WriteHeader(http.StatusNoContent)
				case strings.HasSuffix(req.URL.Path, "/inputs/source"):
					resp.Header().Set("Content-Type", "application/json")
					resp.WriteHeader(tc.status)
					_ = json.NewEncoder(resp).Encode(map[string]any{"error": map[string]string{"code": tc.code}})
				case strings.HasSuffix(req.URL.Path, "/renew"):
					renewed.Add(1)
					resp.Header().Set("Date", time.Now().UTC().Format(http.TimeFormat))
					resp.WriteHeader(http.StatusOK)
					_ = json.NewEncoder(resp).Encode(map[string]int64{"lease_expires_ms": time.Now().Add(time.Minute).UnixMilli()})
				case strings.HasSuffix(req.URL.Path, "/yield"):
					// 模拟 Server 0.2.4 尚未放开运行中 yield，返回 409 仍须释放本地槽位
					resp.WriteHeader(http.StatusConflict)
				default:
					t.Errorf("unexpected request: %s %s", req.Method, req.URL.Path)
					resp.WriteHeader(http.StatusNotFound)
				}
			})

			if _, err := w.runOnce(t.Context(), api); codeOf(err) != tc.code {
				t.Fatalf("expected error %s, got %v", tc.code, err)
			}
			if _, err := w.root.Stat("active.json"); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("active.json must be removed after %s, stat err=%v", tc.code, err)
			}

			// 下一轮调度应直接尝试 claim 新任务，绝不续租已失效的旧租约
			res, err := w.runOnce(t.Context(), api)
			if err != nil || res.Status != "no_task" {
				t.Fatalf("expected clean no_task on next cycle, got res=%+v err=%v", res, err)
			}
			if renewed.Load() != 0 {
				t.Fatalf("expected 0 renew calls after %s, got %d", tc.code, renewed.Load())
			}
		})
	}
}
