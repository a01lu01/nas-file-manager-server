//go:build linux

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

func (c settings) runToolProcess(ctx context.Context, directory, program string, stdout io.Writer, args ...string) error {
	cmd := exec.CommandContext(ctx, "/usr/bin/taskset", append([]string{"-c", c.CPUList, program}, args...)...)
	cmd.Dir = directory
	cmd.Env = []string{"LC_ALL=C", "PATH=/usr/bin:/bin", "TMPDIR=" + directory, "XDG_CACHE_HOME=" + directory}
	cmd.Stdin, cmd.Stderr = nil, io.Discard
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	setToolGroup(cmd, c.toolGroup)
	cmd.WaitDelay = 2 * time.Second
	cmd.Cancel = func() error {
		err := syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		if errors.Is(err, syscall.ESRCH) {
			return os.ErrProcessDone
		}
		return err
	}
	cmd.Stdout = stdout
	return cmd.Run()
}
