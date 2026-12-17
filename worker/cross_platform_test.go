package main

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

func TestPathWithinCrossPlatform(t *testing.T) {
	base := t.TempDir()
	child := filepath.Join(base, "work")
	nested := filepath.Join(base, "a", "b")
	sibling := filepath.Join(filepath.Dir(base), filepath.Base(base)+"-other")

	if !pathWithin(base, child) || !pathWithin(base, nested) {
		t.Fatalf("expected child paths to be within %q", base)
	}
	if pathWithin(base, base) || pathWithin(base, sibling) || pathWithin(base, filepath.Dir(base)) {
		t.Fatalf("unexpectedly accepted non-child path for %q", base)
	}
}

func TestDesktopWorkAreaExclusiveLockAndDiskFree(t *testing.T) {
	if runtime.GOOS == "linux" {
		t.Skip("Linux dedicated worker enforces a distinct mount point")
	}
	mount := t.TempDir()
	resolvedMount, err := filepath.EvalSymlinks(mount)
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(resolvedMount, "work")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	cfg := settings{
		Mount:       resolvedMount,
		Directory:   dir,
		Quota:       64 << 20,
		FreeReserve: 1 << 20,
	}
	work, err := openWorkArea(cfg)
	if err != nil {
		t.Fatalf("openWorkArea failed on desktop: %v", err)
	}
	defer work.close()

	// 同目录再次打开必须因排他锁返回 workspace_busy。
	if _, err := openWorkArea(cfg); codeOf(err) != "workspace_busy" {
		t.Fatalf("expected workspace_busy on second lock, got %v", err)
	}

	free, err := work.free()
	if err != nil || free <= 0 {
		t.Fatalf("unexpected disk free result: free=%d err=%v", free, err)
	}
	if err := writeState(work.root, "desktop-check.json", map[string]string{"ok": "yes"}); err != nil {
		t.Fatalf("writeState failed: %v", err)
	}
	var got map[string]string
	found, err := readState(work.root, "desktop-check.json", &got)
	if err != nil || !found || got["ok"] != "yes" {
		t.Fatalf("readState failed: found=%v got=%v err=%v", found, got, err)
	}
}

func TestDesktopLimitsAndMemorySample(t *testing.T) {
	if runtime.GOOS == "linux" {
		t.Skip("desktop limits test targets macOS and Windows")
	}
	limits := localLimits()
	if limits.CPUs == "" {
		t.Fatal("expected non-empty desktop CPU list")
	}
	c := settings{CPUList: "auto", Threads: 2}
	if err := c.resolveCPU(limits); err != nil || c.CPUList == "" {
		t.Fatalf("resolveCPU failed: %v %+v", err, c)
	}
	total, avail := hostMemory()
	if total <= 0 || avail <= 0 {
		t.Fatalf("expected positive host memory on %s: total=%d avail=%d", runtime.GOOS, total, avail)
	}
}

func TestRunToolProcessCancellation(t *testing.T) {
	if runtime.GOOS == "linux" {
		t.Skip("Linux runTool cancellation is covered by inspect_linux_test.go")
	}
	var program string
	var args []string
	if runtime.GOOS == "windows" {
		p, err := exec.LookPath("ping.exe")
		if err != nil {
			t.Skip("ping.exe unavailable")
		}
		program = p
		args = []string{"-n", "30", "127.0.0.1"}
	} else {
		p, err := exec.LookPath("sleep")
		if err != nil {
			t.Skip("sleep unavailable")
		}
		program = p
		args = []string{"30"}
	}
	ctx, cancel := context.WithTimeout(t.Context(), 250*time.Millisecond)
	defer cancel()
	start := time.Now()
	_, err := (settings{CPUList: "0"}).runTool(ctx, t.TempDir(), program, 4096, args...)
	if err == nil {
		t.Fatal("expected cancellation error")
	}
	if elapsed := time.Since(start); elapsed > 5*time.Second {
		t.Fatalf("process cancellation took too long: %v", elapsed)
	}
}
