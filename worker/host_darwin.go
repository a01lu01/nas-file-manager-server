//go:build darwin

package main

import (
	"context"
	"os/exec"
	"strconv"
	"strings"
	"time"
)

// macOS Stage 1 CLI 模式下不做高频外部命令 CPU 采样（Stage 2 由 Rust 宿主通过 Mach host_statistics 精准采集并注入）。
func hostCPUTimes() (uint64, uint64, bool) {
	return 0, 0, false
}

func hostMemory() (total, available int64) {
	available = -1
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()

	if out, err := exec.CommandContext(ctx, "/usr/sbin/sysctl", "-n", "hw.memsize").Output(); err == nil {
		if n, err := strconv.ParseInt(strings.TrimSpace(string(out)), 10, 64); err == nil && n > 0 {
			total = n
		}
	}
	out, err := exec.CommandContext(ctx, "/usr/bin/vm_stat").Output()
	if err != nil {
		return total, available
	}
	var pageSize int64 = 16384 // Apple Silicon 默认 16 KiB 页
	var freePages, inactivePages, speculativePages, purgeablePages int64
	for line := range strings.SplitSeq(string(out), "\n") {
		if strings.Contains(line, "page size of ") {
			_, rest, ok := strings.Cut(line, "page size of ")
			if ok {
				if f := strings.Fields(rest); len(f) > 0 {
					if ps, err := strconv.ParseInt(f[0], 10, 64); err == nil && ps > 0 {
						pageSize = ps
					}
				}
			}
			continue
		}
		key, val, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		val = strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(val), "."))
		n, err := strconv.ParseInt(val, 10, 64)
		if err != nil || n < 0 {
			continue
		}
		switch strings.TrimSpace(key) {
		case "Pages free":
			freePages = n
		case "Pages inactive":
			inactivePages = n
		case "Pages speculative":
			speculativePages = n
		case "Pages purgeable":
			purgeablePages = n
		}
	}
	availPages := freePages + inactivePages + speculativePages + purgeablePages
	if availPages > 0 {
		available = availPages * pageSize
	}
	return total, available
}

func availableRAM() int64 {
	_, avail := hostMemory()
	return avail
}
