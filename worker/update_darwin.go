//go:build darwin

package main

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"time"
)

func quietCommand(_ *exec.Cmd)     {}
func exited(pid int) bool          { return syscall.Kill(pid, 0) == syscall.ESRCH }
func fileAvailable(_ string) bool  { return true }
func bundlePath(exe string) string { return filepath.Dir(filepath.Dir(filepath.Dir(exe))) }
func transactionHome(exe string) string {
	return filepath.Join(filepath.Dir(bundlePath(exe)), ".nfm-media-worker-updates")
}
func platformEligible(exe string) bool {
	app := bundlePath(exe)
	home, err := os.UserHomeDir()
	return err == nil && (app == "/Applications/NFM Media Worker.app" || app == filepath.Join(home, "Applications", "NFM Media Worker.app")) && exe == filepath.Join(app, "Contents/MacOS/nfm-media-worker")
}
func stagedWorker(u *preparedUpdate) string {
	return u.file("next.app/Contents/MacOS/nfm-media-worker")
}
func platformPrepare(parent context.Context, u *preparedUpdate, pkg string) error {
	ctx, cancel := context.WithTimeout(parent, 2*time.Minute)
	defer cancel()
	mnt := u.file("mount")
	if err := os.Mkdir(mnt, 0700); err != nil {
		return err
	}
	if exec.CommandContext(ctx, "/usr/bin/hdiutil", "attach", "-readonly", "-nobrowse", "-mountpoint", mnt, pkg).Run() != nil {
		return fault("update_integrity")
	}
	defer func() {
		c, stop := context.WithTimeout(context.Background(), 20*time.Second)
		defer stop()
		_ = exec.CommandContext(c, "/usr/bin/hdiutil", "detach", mnt).Run()
	}()
	app := u.file("next.app")
	if exec.CommandContext(ctx, "/usr/bin/ditto", filepath.Join(mnt, "NFM Media Worker.app"), app).Run() != nil {
		return fault("update_storage")
	}
	if exec.CommandContext(ctx, "/usr/bin/codesign", "--verify", "--deep", "--strict", app).Run() != nil {
		return fault("update_integrity")
	}
	return duplicateFile(filepath.Join(filepath.Dir(u.Exe), "nfm-media-worker-desktop"), u.file("exchange"))
}
func swapProgram(u *preparedUpdate, rollback bool) error {
	if rollback && fileSHA(u.Exe) == fileSHA(u.file("apply")) {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	return exec.CommandContext(ctx, u.file("exchange"), "--nfm-exchange").Run()
}
