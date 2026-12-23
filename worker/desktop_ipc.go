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
	"strings"
	"time"
)

type desktopBootstrap struct {
	ServerURL string `json:"server_url"`
	APIKey    string `json:"api_key"`
	IPCToken  string `json:"ipc_token"`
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
	if len(line) == 0 || len(line) > 8192 {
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
	Version  string           `json:"version"`
	Build    string           `json:"build"`
	Intake   nodeView         `json:"intake"`
	Activity activitySnapshot `json:"activity"`
	System   hostSample       `json:"system"`
	Free     int64            `json:"free"`
	Quota    int64            `json:"quota"`
	Threads  int              `json:"threads"`
	CPUs     string           `json:"cpus"`
	Tool     string           `json:"tool"`
	Encoders []string         `json:"encoders"`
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

	mux.HandleFunc("/api/desktop/status", auth(func(rw http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			deny(rw, http.StatusMethodNotAllowed, "method_not_allowed")
			return
		}
		free, freeErr := w.free()
		if freeErr != nil {
			free = -1
		}
		var snap activitySnapshot
		if w.board != nil {
			snap = w.board.snapshot(20)
		} else {
			snap = activitySnapshot{Now: time.Now().UnixMilli(), Running: []activity{}, History: []activity{}, Warnings: []string{}}
		}
		var encoders []string
		if w.node != nil {
			encoders = append([]string{}, w.node.tools...)
		}
		respond(rw, http.StatusOK, desktopStatusView{
			Version:  version,
			Build:    buildNumber,
			Intake:   w.node.state(time.Now()),
			Activity: snap,
			System:   w.samples.sample(r.Context()),
			Free:     free,
			Quota:    w.c.Quota,
			Threads:  w.c.Threads,
			CPUs:     w.c.CPUList,
			Tool:     w.c.ToolVersion,
			Encoders: encoders,
		})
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
