//go:build windows

package main

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"time"
)

func findWindowsNvidiaSMI() string {
	if p, err := exec.LookPath("nvidia-smi.exe"); err == nil {
		return p
	}
	if sysRoot := os.Getenv("SYSTEMROOT"); sysRoot != "" {
		candidate := filepath.Join(sysRoot, "System32", "nvidia-smi.exe")
		if info, err := os.Stat(candidate); err == nil && info.Mode().IsRegular() {
			return candidate
		}
	}
	return ""
}

// Only admission and explicit device discovery may launch a one-shot CLI
// fallback. Periodic sampling calls monitorAdapters directly.
func readAdapters(ctx context.Context) []adapterSample {
	rows := monitorAdapters(ctx)
	if ctx.Err() != nil {
		return nil
	}
	complete := len(rows) > 0
	for _, row := range rows {
		if row.Total == nil || row.Used == nil {
			complete = false
		}
	}
	if complete {
		return rows
	}
	if fallback := readAdaptersCLI(ctx); len(fallback) > 0 {
		return fallback
	}
	if ctx.Err() != nil {
		return nil
	}
	return rows
}

func readAdaptersCLI(ctx context.Context) []adapterSample {
	if ctx.Err() != nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	bin := findWindowsNvidiaSMI()
	if bin == "" {
		return nil
	}
	cmd := exec.CommandContext(ctx, bin,
		"--query-gpu=index,name,utilization.gpu,memory.used,memory.total,utilization.encoder,utilization.decoder",
		"--format=csv,noheader,nounits")
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	cmd.WaitDelay = 200 * time.Millisecond
	out := &boundedOutput{limit: 16 << 10}
	cmd.Stdout = out
	if cmd.Run() != nil || ctx.Err() != nil {
		return nil
	}
	return parseAdapters(out.buffer.Bytes())
}
