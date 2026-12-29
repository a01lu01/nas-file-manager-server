//go:build linux

package main

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

const workerService = "nfm-media-worker.service"

func quietCommand(_ *exec.Cmd)          {}
func transactionHome(exe string) string { return filepath.Join(filepath.Dir(exe), ".nfm-updates") }
func servicePID() int {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	b, err := exec.CommandContext(ctx, "/usr/bin/systemctl", "--user", "show", workerService, "-p", "MainPID", "--value").Output()
	if err != nil {
		return 0
	}
	pid, _ := strconv.Atoi(strings.TrimSpace(string(b)))
	return pid
}
func platformEligible(exe string) bool {
	if os.Geteuid() == 0 || filepath.Base(exe) != "nfm-media-worker" || os.Getenv("container") != "" {
		return false
	}
	for _, f := range []string{"/.dockerenv", "/run/.containerenv", "/run/systemd/container"} {
		if _, err := os.Stat(f); err == nil {
			return false
		}
	}
	return servicePID() == os.Getpid()
}
func stagedWorker(u *preparedUpdate) string { return u.file("nfm-media-worker") }
func platformPrepare(ctx context.Context, u *preparedUpdate, pkg string) error {
	f, err := os.Open(pkg)
	if err != nil {
		return err
	}
	defer f.Close()
	z, err := gzip.NewReader(f)
	if err != nil {
		return fault("update_integrity")
	}
	defer z.Close()
	tr := tar.NewReader(z)
	h, err := tr.Next()
	if err != nil || h.Typeflag != tar.TypeReg || h.Name != "nfm-media-worker" || h.Size <= 0 || h.Size > 256<<20 {
		return fault("update_integrity")
	}
	return copyNew(stagedWorker(u), tr)
}
func spawnInstaller(u *preparedUpdate, helper string) error {
	if !platformEligible(u.Exe) {
		return fault("update_platform")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	return exec.CommandContext(ctx, "/usr/bin/systemd-run", "--user", "--collect", "--property=Type=exec", "--", helper, "update-apply").Run()
}
func serviceAction(action string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Second)
	defer cancel()
	return exec.CommandContext(ctx, "/usr/bin/systemctl", "--user", action, workerService).Run()
}
func stopOld(u *preparedUpdate) error {
	if servicePID() != u.Owner {
		return fault("update_busy")
	}
	return serviceAction("stop")
}
func swapProgram(u *preparedUpdate, rollback bool) error {
	backup := u.file("previous")
	if rollback {
		if _, err := os.Lstat(backup); os.IsNotExist(err) {
			return nil
		}
		return os.Rename(backup, u.Exe)
	}
	if err := os.Link(u.Exe, backup); err != nil {
		return err
	}
	// Service and config paths stay fixed. Rename on this same mount is atomic.
	return os.Rename(stagedWorker(u), u.Exe)
}
func launchProgram(_ *preparedUpdate) (func() error, error) {
	return func() error { return serviceAction("stop") }, serviceAction("start")
}
