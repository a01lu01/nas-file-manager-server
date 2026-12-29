//go:build windows

package main

import (
	"archive/zip"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

func quietCommand(c *exec.Cmd) {
	c.SysProcAttr = &syscall.SysProcAttr{CreationFlags: winCreateNoWindow}
}
func exited(pid int) bool {
	h, e := syscall.OpenProcess(syscall.SYNCHRONIZE, false, uint32(pid))
	if e != nil {
		return e == syscall.Errno(87)
	}
	defer syscall.CloseHandle(h)
	s, e := syscall.WaitForSingleObject(h, 0)
	return e == nil && s == syscall.WAIT_OBJECT_0
}
func fileAvailable(path string) bool {
	f, err := os.OpenFile(path, os.O_WRONLY, 0)
	if err != nil {
		return false
	}
	f.Close()
	return true
}
func transactionHome(exe string) string { return filepath.Join(filepath.Dir(exe), ".nfm-updates") }
func platformEligible(exe string) bool {
	root := os.Getenv("LOCALAPPDATA")
	if root == "" || !strings.EqualFold(filepath.Base(exe), "nfm-media-worker.exe") {
		return false
	}
	rel, err := filepath.Rel(root, exe)
	if err != nil || !filepath.IsLocal(rel) {
		return false
	}
	_, err = os.Stat(filepath.Join(filepath.Dir(exe), "uninstall.exe"))
	return err == nil
}
func stagedWorker(u *preparedUpdate) string { return u.file("nfm-media-worker.exe") }
func platformPrepare(ctx context.Context, u *preparedUpdate, pkg string) error {
	f, err := zip.OpenReader(pkg)
	if err != nil {
		return fault("update_integrity")
	}
	defer f.Close()
	if len(f.File) != len(windowsFiles) {
		return fault("update_integrity")
	}
	for j, item := range f.File {
		name := windowsFiles[j]
		if item.Name != name || !item.Mode().IsRegular() || item.UncompressedSize64 > 512<<20 {
			return fault("update_integrity")
		}
		if err := os.MkdirAll(filepath.Dir(u.file(name)), 0700); err != nil {
			return err
		}
		r, e := item.Open()
		if e != nil {
			return e
		}
		err = copyNew(u.file(name), r)
		r.Close()
		if err != nil {
			return err
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
	}
	return backupWindows(u)
}
func swapProgram(u *preparedUpdate, rollback bool) error {
	for _, name := range windowsFiles {
		next := u.file(name)
		if rollback {
			next = u.file("previous/" + name)
		}
		dst := filepath.Join(filepath.Dir(u.Exe), name)
		if rollback {
			original, err := os.Stat(next)
			live, le := os.Stat(dst)
			if err == nil && le == nil && os.SameFile(original, live) {
				continue
			}
		}
		if !waitFor(5*time.Second, func() bool { return os.Rename(next, dst) == nil }) {
			return fault("update_storage")
		}
	}
	return nil
}
