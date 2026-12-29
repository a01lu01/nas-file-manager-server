package main

import (
	"context"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unsafe"
)

// Sample the actual Windows handle table of this process. Keep the runtime
// warm and compare equal windows without forcing a garbage collection.
func checkHandleGrowth(t *testing.T, size int, step func(int)) {
	t.Helper()
	proc := kernel32DLL.NewProc("GetProcessHandleCount")
	count := func() int {
		var n uint32
		if ok, _, err := proc.Call(^uintptr(0), uintptr(unsafe.Pointer(&n))); ok == 0 {
			t.Fatal(err)
		}
		return int(n)
	}
	for i := range 8 {
		step(i)
	}
	start := count()
	counts := []int{start}
	for i := range size {
		step(i)
		if (i+1)%(size/4) == 0 {
			counts = append(counts, count())
		}
	}
	end := counts[len(counts)-1]
	t.Logf("handles calls=%d windows=%v net=%+d", size, counts, end-start)
	if end-start > 32 && end-counts[2] > 12 {
		t.Errorf("handle count keeps rising: %v", counts)
	}
}

func TestWindowsHandleLifecycle(t *testing.T) {
	dir := t.TempDir()
	bin := filepath.Join(dir, "nvidia-smi.exe")
	if output, err := exec.Command("go", "build", "-o", bin, "./testdata/handle_probe.go").CombinedOutput(); err != nil {
		t.Fatalf("build fixture: %v: %s", err, output)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Run("idle-status", func(t *testing.T) {
		w := policyFixture(t)
		w.samples.probe = func(context.Context) []adapterSample { return nil }
		ctx, cancel := context.WithCancelCause(t.Context())
		defer cancel(nil)
		token := strings.Repeat("t", 48)
		addr, stop, err := w.serveDesktopIPC(ctx, token, cancel)
		if err != nil {
			t.Fatal(err)
		}
		defer stop()
		client := http.Client{Timeout: 3 * time.Second, Transport: &http.Transport{MaxConnsPerHost: 1}}
		defer client.CloseIdleConnections()
		checkHandleGrowth(t, 2048, func(i int) {
			req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+addr+"/api/desktop/status", nil)
			if err != nil {
				t.Fatal(err)
			}
			req.Header.Set("Authorization", "Bearer "+token)
			res, err := client.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			_, err = io.Copy(io.Discard, res.Body)
			res.Body.Close()
			if err != nil || res.StatusCode != 200 {
				t.Fatal(err, res.StatusCode)
			}
		})
	})
	t.Run("idle-workspace", func(t *testing.T) {
		w := policyFixture(t)
		checkHandleGrowth(t, 1024, func(i int) {
			_ = w.pulse(t.Context())
			if _, err := w.used(); err != nil {
				t.Fatal(err)
			}
			if _, err := w.free(); err != nil {
				t.Fatal(err)
			}
			var a activeCheck
			if _, err := readState(w.root, "active.json", &a); err != nil {
				t.Fatal(err)
			}
		})
	})
	t.Run("driver-launch", func(t *testing.T) {
		if findWindowsNvidiaSMI() != bin {
			t.Fatal("probe fixture not selected")
		}
		checkHandleGrowth(t, 128, func(i int) {
			ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
			defer cancel()
			results := readAdapters(ctx)
			if len(results) != 1 || results[0].Name != "NVIDIA Fixture" {
				t.Fatal(results)
			}
		})
	})
	t.Run("driver-timeout", func(t *testing.T) {
		t.Setenv("NFM_TEST_STALL", "1")
		checkHandleGrowth(t, 64, func(i int) {
			ctx, cancel := context.WithTimeout(t.Context(), 35*time.Millisecond)
			defer cancel()
			if results := readAdapters(ctx); len(results) != 0 || ctx.Err() == nil {
				t.Fatal("expected a timed-out probe")
			}
		})
	})
	t.Run("media-tools", func(t *testing.T) {
		checkHandleGrowth(t, 160, func(i int) {
			mode := []string{"ok", "fail", "cancel", "missing"}[i%4]
			limit := 3 * time.Second
			if mode == "cancel" {
				limit = 40 * time.Millisecond
			}
			tool := bin
			if mode == "missing" {
				tool = filepath.Join(dir, "missing.exe")
			}
			ctx, cancel := context.WithTimeout(t.Context(), limit)
			defer cancel()
			var out strings.Builder
			err := (settings{}).runToolProcess(ctx, dir, tool, &out, mode)
			if (mode == "ok") != (err == nil) || mode == "ok" && strings.TrimSpace(out.String()) != "ready" || mode == "cancel" && ctx.Err() == nil {
				t.Fatalf("unexpected %s result %v: %s", mode, err, out.String())
			}
		})
	})
}

// This go test binary only runs the loopback fixture owned by the Windows
// host test. It never loads a real node or contacts a Server.
func TestHandleStatusPeer(t *testing.T) {
	if os.Getenv("NFM_HANDLE_TEST_BIN") == "" {
		t.Skip("standalone IPC fixture")
	}
	ctx, cancel := context.WithCancelCause(t.Context())
	defer cancel(nil)
	w := policyFixture(t)
	w.samples.probe = func(context.Context) []adapterSample { return nil }
	_, stop, err := w.serveDesktopIPC(ctx, strings.Repeat("t", 48), cancel)
	if err != nil {
		t.Fatal(err)
	}
	defer stop()
	_, _ = io.Copy(io.Discard, os.Stdin)
}
