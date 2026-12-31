package main

import (
	"bufio"
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"slices"
	"strings"
	"time"
)

type desktopPolicyPayload struct {
	NodeLabel     string     `json:"node_label"`
	Threads       int        `json:"threads"`
	QuotaGiB      int64      `json:"quota_gib"`
	Jobs          []string   `json:"jobs"`
	Hours         *gpuWindow `json:"hours"`
	EncodeThreads int        `json:"encode_threads"`
	MaxLoad       int        `json:"max_load"`
	MemoryGiB     int64      `json:"memory_gib"`
	TimeoutS      int        `json:"timeout_s"`
	X264          bool       `json:"x264"`
	X265          bool       `json:"x265"`
	GPUEnabled    bool       `json:"gpu_enabled"`
	GPUBackend    string     `json:"gpu_backend"`
	GPUDevice     int        `json:"gpu_device"`
	GPUQuality    int        `json:"gpu_quality"`
	GPUPreset     string     `json:"gpu_preset"`
	GPUMinVRAMMiB int        `json:"gpu_min_vram_mib"`
	GPUFallback   bool       `json:"gpu_fallback_cpu"`
	GPUHours      *gpuWindow `json:"gpu_hours"`
	ReserveGiB    int64      `json:"reserve_gib"`
	CacheHours    int        `json:"cache_hours"`
	Reuse         bool       `json:"reuse"`
	AutoClean     bool       `json:"auto_clean"`
	RateMiBS      int64      `json:"rate_mib_s"`
	RangeKiB      int        `json:"range_kib"`
	GalleryWaitS  int        `json:"gallery_wait_s"`
}

type desktopPolicyMeta struct {
	Revision uint64   `json:"revision"`
	Pending  bool     `json:"pending"`
	Damaged  bool     `json:"damaged"`
	Filter   bool     `json:"filter"`
	Grant    []string `json:"grant"`
	Reason   string   `json:"reason"`
}

type desktopBootstrap struct {
	ServerURL string                `json:"server_url"`
	APIKey    string                `json:"api_key"`
	IPCToken  string                `json:"ipc_token"`
	Policy    *desktopPolicyPayload `json:"policy,omitempty"`
}

type desktopCommand struct {
	Op string `json:"op"`
}

// readDesktopBootstrap 从受保护的 stdin 管道读取首行引导 JSON（密钥绝不落盘、不进 argv、不进环境变量）。
func readDesktopBootstrap(r *bufio.Reader) (desktopBootstrap, error) {
	line, err := r.ReadBytes('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		return desktopBootstrap{}, fault("desktop_bootstrap_failed")
	}
	if len(line) == 0 || len(line) > 16384 {
		return desktopBootstrap{}, fault("desktop_bootstrap_invalid")
	}
	var boot desktopBootstrap
	dec := json.NewDecoder(strings.NewReader(string(line)))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&boot); err != nil {
		return desktopBootstrap{}, fault("desktop_bootstrap_invalid")
	}
	boot.ServerURL = strings.TrimSpace(boot.ServerURL)
	boot.APIKey = strings.TrimSpace(boot.APIKey)
	boot.IPCToken = strings.TrimSpace(boot.IPCToken)
	if boot.ServerURL == "" || len(boot.APIKey) < 16 || len(boot.IPCToken) < 32 {
		return desktopBootstrap{}, fault("desktop_bootstrap_invalid")
	}
	return boot, nil
}

// watchDesktopStdin 持续监听父进程管道：桌面壳异常退出导致 stdin EOF 时立即取消上下文，确保 1 秒内清理 FFmpeg 进程树。
func watchDesktopStdin(r *bufio.Reader, cancel context.CancelCauseFunc) {
	for {
		line, err := r.ReadBytes('\n')
		if len(line) > 0 && len(line) <= 4096 {
			var cmd desktopCommand
			if json.Unmarshal(line, &cmd) == nil && cmd.Op == "shutdown" {
				cancel(fault("desktop_shutdown"))
				return
			}
		}
		if err != nil {
			cancel(fault("desktop_host_exited"))
			return
		}
	}
}

type desktopStatusView struct {
	Capacity         int                `json:"capacity"`
	Decision         *desktopDecision   `json:"decision,omitempty"`
	Version          string             `json:"version"`
	Build            string             `json:"build"`
	Intake           nodeView           `json:"intake"`
	Activity         activitySnapshot   `json:"activity"`
	System           hostSample         `json:"system"`
	Free             int64              `json:"free"`
	Quota            int64              `json:"quota"`
	Threads          int                `json:"threads"`
	CPUs             string             `json:"cpus"`
	Tool             string             `json:"tool"`
	Encoders         []string           `json:"encoders"`
	HardwareBackends []string           `json:"hardware_backends,omitempty"`
	Policy           *desktopPolicyMeta `json:"policy,omitempty"`
}

func (w *workArea) desktopToLocalSettings(req desktopPolicyPayload) localSettings {
	base := w.defaults()
	out := base
	if name := strings.TrimSpace(req.NodeLabel); name != "" {
		out.Name = name
	}
	if req.Jobs != nil {
		out.Jobs = slices.Clone(req.Jobs)
	}
	out.Hours = req.Hours
	out.Slots = 1
	out.CPUSet = ""
	out.NUMA = "auto"
	budget := w.cpuBudget("")
	if req.Threads > 0 {
		out.Threads = min(req.Threads, max(budget, 1))
	} else {
		out.Threads = min(base.Threads, max(budget, 1))
	}
	out.EncodeThreads = min(max(req.EncodeThreads, 0), max(budget, 1))
	out.MaxLoad = req.MaxLoad
	out.Memory = req.MemoryGiB * gibibyte
	out.Timeout = req.TimeoutS
	out.X264 = req.X264
	out.X265 = req.X265
	out.Coordinate = false
	out.GPU = false
	out.GPUHours = req.GPUHours
	out.DesktopGPU = &desktopGPUSettings{
		Enabled:     req.GPUEnabled,
		Backend:     req.GPUBackend,
		Device:      req.GPUDevice,
		Quality:     req.GPUQuality,
		Preset:      req.GPUPreset,
		MinVRAMMiB:  req.GPUMinVRAMMiB,
		FallbackCPU: req.GPUFallback,
	}
	out.Disk = "default"
	out.Quota = max(req.QuotaGiB, 8) * gibibyte
	out.Reserve = req.ReserveGiB * gibibyte
	out.CacheHours = req.CacheHours
	out.Reuse = req.Reuse && req.CacheHours > 0
	out.AutoClean = req.AutoClean && req.CacheHours > 0
	out.Rate = req.RateMiBS * (1 << 20)
	out.Range = req.RangeKiB * (1 << 10)
	out.GalleryWait = req.GalleryWaitS
	return out
}

func (w *workArea) desktopPolicySnapshot(ctx context.Context) *desktopPolicyMeta {
	if w.policy == nil {
		return nil
	}
	pv := w.policyView(ctx)
	return &desktopPolicyMeta{
		Revision: pv.Revision,
		Pending:  pv.Pending,
		Damaged:  pv.Damaged,
		Filter:   pv.Filter,
		Grant:    pv.Grant,
		Reason:   pv.Reason,
	}
}

func (w *workArea) serveDesktopIPC(ctx context.Context, token string, cancel context.CancelCauseFunc) (string, func(), error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return "", nil, fault("desktop_ipc_unavailable")
	}
	expected := sha256.Sum256([]byte(token))

	mux := http.NewServeMux()
	auth := func(next http.HandlerFunc) http.HandlerFunc {
		return func(rw http.ResponseWriter, r *http.Request) {
			rw.Header().Set("Cache-Control", "no-store")
			rw.Header().Set("X-Content-Type-Options", "nosniff")
			if r.Header.Get("Origin") != "" {
				deny(rw, http.StatusForbidden, "forbidden")
				return
			}
			raw, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
			if !ok {
				deny(rw, http.StatusUnauthorized, "unauthorized")
				return
			}
			got := sha256.Sum256([]byte(raw))
			if subtle.ConstantTimeCompare(expected[:], got[:]) != 1 {
				deny(rw, http.StatusUnauthorized, "unauthorized")
				return
			}
			next(rw, r)
		}
	}

	mux.HandleFunc("POST /api/desktop/control", auth(func(rw http.ResponseWriter, r *http.Request) { w.currentArea().deskControl(rw, r) }))
	mux.HandleFunc("POST /api/desktop/history", auth(func(rw http.ResponseWriter, r *http.Request) {
		w.currentArea().board.editHistory(rw, r)
	}))
	mux.HandleFunc("/api/desktop/status", auth(func(rw http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			deny(rw, http.StatusMethodNotAllowed, "method_not_allowed")
			return
		}
		area := w.currentArea()
		free, freeErr := area.free()
		if freeErr != nil {
			free = -1
		}
		var snap activitySnapshot
		if area.board != nil {
			snap = area.board.snapshot(historyLimit)
		} else {
			snap = activitySnapshot{Now: time.Now().UnixMilli(), Running: []activity{}, History: []activity{}, Summary: &activitySummary{}, Warnings: []string{}}
		}
		var encoders []string
		var hwBackends []string
		if w.node != nil {
			w.node.mu.RLock()
			encoders = area.enabledCodecs(slices.Clone(w.node.tools))
			hwBackends = slices.Clone(w.node.hwBackends)
			w.node.mu.RUnlock()
		}
		shellConfirmed.Store(true)
		respond(rw, http.StatusOK, desktopStatusView{
			Capacity:         area.capacity(),
			Decision:         area.deskView(),
			Version:          version,
			Build:            buildNumber,
			Intake:           w.node.state(time.Now()),
			Activity:         snap,
			System:           w.samples.sample(r.Context()),
			Free:             free,
			Quota:            area.c.Quota,
			Threads:          area.c.Threads,
			CPUs:             area.c.CPUList,
			Tool:             area.c.ToolVersion,
			Encoders:         encoders,
			HardwareBackends: hwBackends,
			Policy:           w.desktopPolicySnapshot(r.Context()),
		})
	}))

	mux.HandleFunc("/api/desktop/settings", auth(func(rw http.ResponseWriter, r *http.Request) {
		if w.policy == nil || w.node == nil {
			deny(rw, http.StatusServiceUnavailable, "policy_unavailable")
			return
		}
		switch r.Method {
		case http.MethodGet:
			respond(rw, http.StatusOK, w.desktopPolicySnapshot(r.Context()))
		case http.MethodPost:
			var req desktopPolicyPayload
			dec := json.NewDecoder(http.MaxBytesReader(rw, r.Body, 16384))
			dec.DisallowUnknownFields()
			if dec.Decode(&req) != nil || dec.Decode(&struct{}{}) != io.EOF {
				deny(rw, http.StatusBadRequest, "policy_invalid")
				return
			}
			if err := w.saveDesktopPolicy(w.desktopToLocalSettings(req)); err != nil {
				code, status := safeReason(err), http.StatusBadRequest
				switch code {
				case "policy_busy", "policy_disk_busy":
					status = http.StatusConflict
				case "policy_write", "work_mount_changed":
					status = http.StatusServiceUnavailable
				}
				deny(rw, status, code)
				return
			}
			respond(rw, http.StatusOK, map[string]any{
				"ok":     true,
				"policy": w.desktopPolicySnapshot(r.Context()),
			})
		default:
			deny(rw, http.StatusMethodNotAllowed, "method_not_allowed")
		}
	}))

	mux.HandleFunc("/api/desktop/settings/cache", auth(func(rw http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			deny(rw, http.StatusMethodNotAllowed, "method_not_allowed")
			return
		}
		if w.policy == nil || w.node == nil {
			deny(rw, http.StatusServiceUnavailable, "policy_unavailable")
			return
		}
		var req struct {
			Action  string `json:"action"`
			Confirm bool   `json:"confirm"`
		}
		dec := json.NewDecoder(http.MaxBytesReader(rw, r.Body, 512))
		dec.DisallowUnknownFields()
		if dec.Decode(&req) != nil || dec.Decode(&struct{}{}) != io.EOF ||
			(req.Action != "inspect" && req.Action != "clear") || (req.Action == "clear") != req.Confirm {
			deny(rw, http.StatusBadRequest, "policy_invalid")
			return
		}
		w.policy.mu.Lock()
		rev := w.policy.saved.Revision
		w.policy.mu.Unlock()
		checkCtx, checkCancel := context.WithTimeout(r.Context(), 10*time.Second)
		defer checkCancel()
		result, err := w.inspectCache(checkCtx, rev, req.Confirm)
		if err != nil {
			deny(rw, http.StatusConflict, safeReason(err))
			return
		}
		respond(rw, http.StatusOK, result)
	}))

	mux.HandleFunc("/api/desktop/settings/checks", auth(func(rw http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			deny(rw, http.StatusMethodNotAllowed, "method_not_allowed")
			return
		}
		var req struct {
			Probe string `json:"probe"`
		}
		dec := json.NewDecoder(http.MaxBytesReader(rw, r.Body, 512))
		dec.DisallowUnknownFields()
		if dec.Decode(&req) != nil || dec.Decode(&struct{}{}) != io.EOF {
			deny(rw, http.StatusBadRequest, "policy_invalid")
			return
		}
		switch req.Probe {
		case "server", "disk", "tools", "encoders":
		default:
			deny(rw, http.StatusBadRequest, "policy_invalid")
			return
		}
		checkCtx, checkCancel := context.WithTimeout(r.Context(), 10*time.Second)
		defer checkCancel()
		result, err := w.selfCheck(checkCtx, req.Probe)
		if err != nil {
			respond(rw, http.StatusOK, probeResult{OK: false, Details: []string{safeReason(err)}})
			return
		}
		respond(rw, http.StatusOK, result)
	}))

	mux.HandleFunc("/api/desktop/intake", auth(func(rw http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			deny(rw, http.StatusMethodNotAllowed, "method_not_allowed")
			return
		}
		if w.node == nil {
			deny(rw, http.StatusServiceUnavailable, "intake_storage")
			return
		}
		var req struct {
			Mode string `json:"mode"`
		}
		dec := json.NewDecoder(http.MaxBytesReader(rw, r.Body, 512))
		dec.DisallowUnknownFields()
		if dec.Decode(&req) != nil || dec.Decode(&struct{}{}) != io.EOF || !validIntake(req.Mode) {
			deny(rw, http.StatusBadRequest, "intake_invalid")
			return
		}
		if err := w.owner().desk.changeMode(); err != nil {
			deny(rw, 409, safeReason(err))
			return
		}
		current := w.node.state(time.Now())
		if err := w.node.change(req.Mode, current.Revision); err != nil {
			deny(rw, http.StatusConflict, codeOf(err))
			return
		}
		respond(rw, http.StatusOK, w.node.state(time.Now()))
	}))

	mux.HandleFunc("/api/desktop/host-cpu", auth(func(rw http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			deny(rw, http.StatusMethodNotAllowed, "method_not_allowed")
			return
		}
		var req struct {
			Total uint64 `json:"total"`
			Idle  uint64 `json:"idle"`
		}
		dec := json.NewDecoder(http.MaxBytesReader(rw, r.Body, 512))
		dec.DisallowUnknownFields()
		if dec.Decode(&req) != nil || dec.Decode(&struct{}{}) != io.EOF || req.Total == 0 || req.Idle > req.Total {
			deny(rw, http.StatusBadRequest, "cpu_sample_invalid")
			return
		}
		setInjectedHostCPU(req.Total, req.Idle, time.Now())
		respond(rw, http.StatusOK, map[string]string{"status": "ok"})
	}))

	mux.HandleFunc("/api/desktop/update", auth(func(rw http.ResponseWriter, r *http.Request) { w.installAPI(rw, r, true) }))
	mux.HandleFunc("/api/desktop/shutdown", auth(func(rw http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			deny(rw, http.StatusMethodNotAllowed, "method_not_allowed")
			return
		}
		respond(rw, http.StatusOK, map[string]string{"status": "stopping"})
		go cancel(fault("desktop_shutdown"))
	}))

	srv := &http.Server{
		Handler:           mux,
		ReadHeaderTimeout: 4 * time.Second,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      15 * time.Second,
		IdleTimeout:       30 * time.Second,
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = srv.Serve(ln)
	}()

	addr := ln.Addr().String()
	// 向桌面壳汇报随机监听地址，随后刷新 stdout。
	_ = json.NewEncoder(os.Stdout).Encode(map[string]string{"event": "ipc_ready", "addr": addr})
	_ = os.Stdout.Sync()

	stop := func() {
		shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer shutdownCancel()
		if srv.Shutdown(shutdownCtx) != nil {
			_ = srv.Close()
		}
		<-done
	}
	go func() {
		<-ctx.Done()
		stop()
	}()
	return addr, stop, nil
}

func emitDesktopLog(level, code, message string) {
	_ = json.NewEncoder(os.Stderr).Encode(map[string]any{
		"ts":      time.Now().UnixMilli(),
		"level":   level,
		"code":    code,
		"message": fmt.Sprint(message),
	})
}
