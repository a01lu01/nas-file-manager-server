//go:build linux

package main

import (
	"context"
	"os/exec"
	"time"
)

// This is a read-only, on-demand device query, independent of permission
// to run an encoder. Never pass service credentials to the driver utility.
func readAdapters(ctx context.Context) []adapterSample {
	cmd := exec.CommandContext(ctx, "/usr/bin/nvidia-smi",
		"--query-gpu=index,name,utilization.gpu,memory.used,memory.total,utilization.encoder,utilization.decoder",
		"--format=csv,noheader,nounits")
	cmd.Env = []string{"LC_ALL=C", "PATH=/usr/bin:/bin"}
	cmd.Dir = "/"
	cmd.WaitDelay = 200 * time.Millisecond
	out := &boundedOutput{limit: 16 << 10}
	cmd.Stdout = out
	if cmd.Run() != nil || ctx.Err() != nil {
		return nil
	}
	return parseAdapters(out.buffer.Bytes())
}
