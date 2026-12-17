//go:build darwin

package main

import (
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"syscall"
	"time"
)

// macOS 不使用 taskset；通过独立进程组与较低调度优先级运行外部媒体工具，
// 确保取消或让出时整组强杀且尽量不抢占前台办公交互。
func (c settings) runToolProcess(ctx context.Context, directory, program string, stdout io.Writer, args ...string) error {
	cmd := exec.CommandContext(ctx, program, args...)
	cmd.Dir = directory
	cmd.Env = []string{"LC_ALL=C", "PATH=/opt/homebrew/bin:/usr/local/bin:/usr/bin:/bin", "TMPDIR=" + directory, "XDG_CACHE_HOME=" + directory}
	cmd.Stdin, cmd.Stderr = nil, io.Discard
	cmd.Stdout = stdout
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.WaitDelay = 2 * time.Second
	cmd.Cancel = func() error {
		err := syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		if errors.Is(err, syscall.ESRCH) {
			return os.ErrProcessDone
		}
		return err
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	// 将整个进程组调整为较低调度优先级（nice +10）；进程已结束时忽略错误。
	_ = syscall.Setpriority(syscall.PRIO_PGRP, cmd.Process.Pid, 10)
	return cmd.Wait()
}
