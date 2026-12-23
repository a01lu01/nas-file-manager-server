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

// Stage 1 在 Windows 上按需探测 nvidia-smi.exe（如存在）；Stage 2 将由 Rust 宿主统一提供 DXGI + PDH 多卡采样。
func readAdapters(ctx context.Context) []adapterSample {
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
