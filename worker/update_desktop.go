//go:build darwin || windows

package main

import (
	"context"
	"os/exec"
	"path/filepath"
	"time"
)

func spawnInstaller(u *preparedUpdate, helper string) error {
	cmd := exec.Command(helper, "update-apply")
	cmd.Dir = u.Stage
	cmd.Env = cleanEnv()
	quietCommand(cmd)
	if err := cmd.Start(); err != nil {
		return err
	}
	return cmd.Process.Release()
}
func stopOld(u *preparedUpdate) error {
	if !waitFor(50*time.Second, func() bool { return exited(u.Parent) && exited(u.Owner) }) {
		return fault("update_busy")
	}
	return nil
}
func launchProgram(u *preparedUpdate) (func() error, error) {
	shell := filepath.Join(filepath.Dir(u.Exe), "nfm-media-worker-desktop"+binExtension())
	cmd := exec.Command(shell)
	cmd.Dir = filepath.Dir(shell)
	cmd.Env = cleanEnv()
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	// Retain a handle to our own child only. A timed-out trial has not
	// admitted any work. Closing the shell also closes the IPC bootstrap pipe.
	return func() error {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()
		for ctx.Err() == nil {
			if fileAvailable(u.Exe) {
				return nil
			}
			time.Sleep(150 * time.Millisecond)
		}
		return fault("update_busy")
	}, nil
}
