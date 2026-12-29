package main

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
)

// All transaction files live beside the program, outside the work area.
// The application never needs to grant the helper a Server or IPC credential.
type preparedUpdate struct {
	Stage, Exe, Ticket, Version string
	Build, Parent, Owner        int
}

func (u *preparedUpdate) base() string            { return filepath.Dir(u.Stage) }
func (u *preparedUpdate) file(name string) string { return filepath.Join(u.Stage, name) }
func (u *preparedUpdate) discard()                { _ = os.RemoveAll(u.Stage) }
func privateUpdateDir(dir string) error {
	if err := os.Mkdir(dir, 0700); err != nil && !errors.Is(err, os.ErrExist) {
		return fault("update_storage")
	}
	info, err := os.Lstat(dir)
	if err != nil || !info.IsDir() || !private(info, 0700) {
		return fault("update_storage")
	}
	return nil
}
func copyNew(dst string, src io.Reader) error {
	f, err := os.OpenFile(dst, os.O_EXCL|os.O_CREATE|os.O_WRONLY, 0700)
	if err != nil {
		return err
	}
	defer f.Close()
	n, err := io.Copy(f, io.LimitReader(src, (1<<30)+1))
	if err != nil || n < 1 || n > 1<<30 {
		return fault("update_integrity")
	}
	if err = f.Sync(); err != nil {
		return err
	}
	return f.Close()
}
func duplicateFile(from, to string) error {
	f, err := openNoFollow(from, os.O_RDONLY, 0)
	if err != nil {
		return err
	}
	defer f.Close()
	return copyNew(to, f)
}
func fileSHA(path string) string {
	f, err := openNoFollow(path, os.O_RDONLY, 0)
	if err != nil {
		return ""
	}
	defer f.Close()
	h := sha256.New()
	if _, err = io.Copy(h, f); err != nil {
		return ""
	}
	return fmt.Sprintf("%x", h.Sum(nil))
}
func verifyNext(parent context.Context, u *preparedUpdate) error {
	ctx, cancel := context.WithTimeout(parent, 20*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, stagedWorker(u), "version")
	cmd.Env = cleanEnv()
	quietCommand(cmd)
	out, err := cmd.Output()
	var actual map[string]string
	if err != nil || json.Unmarshal(out, &actual) != nil || actual["version"] != u.Version || actual["build"] != strconv.Itoa(u.Build) || actual["channel"] != updateChannel {
		return fault("update_integrity")
	}
	return nil
}
func cleanEnv() []string {
	out := []string{}
	for _, v := range os.Environ() {
		if !strings.HasPrefix(strings.ToUpper(v), "NFM_") {
			out = append(out, v)
		}
	}
	return out
}
func journal(dir, name string, val any) error {
	r, e := os.OpenRoot(dir)
	if e != nil {
		return e
	}
	defer r.Close()
	return writeState(r, name, val)
}
func readPlan(dir string) (preparedUpdate, error) {
	var u preparedUpdate
	b, e := os.ReadFile(filepath.Join(dir, "pending.json"))
	if e != nil {
		return u, e
	}
	if json.Unmarshal(b, &u) != nil || u.base() != dir || !filepath.IsAbs(u.Exe) || transactionHome(u.Exe) != dir || !strings.HasPrefix(filepath.Base(u.Stage), "stage-") || !hexToken(u.Ticket, 64) || u.Owner <= 1 || u.Parent < 1 {
		return preparedUpdate{}, fault("update_invalid")
	}
	return u, nil
}
func (u *preparedUpdate) handoff() error {
	helper := u.file("apply" + binExtension())
	if err := duplicateFile(u.Exe, helper); err != nil {
		return fault("update_storage")
	}
	if err := journal(u.base(), "pending.json", u); err != nil {
		return fault("update_storage")
	}
	if err := spawnInstaller(u, helper); err != nil {
		_ = os.Remove(filepath.Join(u.base(), "pending.json"))
		return fault("update_helper")
	}
	return nil
}
func binExtension() string {
	if runtime.GOOS == "windows" {
		return ".exe"
	}
	return ""
}
func beginTransaction(base string) (*os.File, error) {
	f, err := openNoFollow(filepath.Join(base, "transaction.lock"), os.O_RDWR|os.O_CREATE, 0600)
	if err != nil {
		return nil, err
	}
	if lockWorkFile(f) != nil {
		f.Close()
		return nil, fault("update_busy")
	}
	return f, nil
}
func (u *preparedUpdate) finish(phase string) error {
	result := installStatus{Phase: phase, Percent: 100}
	if phase != "installed" {
		result.Reason = "update_rolled_back"
	}
	if err := journal(u.base(), "result.json", result); err != nil {
		return err
	}
	if err := os.Remove(filepath.Join(u.base(), "pending.json")); err != nil {
		return err
	}
	if phase == "installed" {
		// Keep exactly the last confirmed backup, never scan/delete arbitrary
		// directories or touch the active version, work area, or user data.
		base := u.base()
		marker := filepath.Join(base, "previous.json")
		old, _ := os.ReadFile(marker)
		var previous string
		_ = json.Unmarshal(old, &previous)
		if journal(base, "previous.json", filepath.Base(u.Stage)) == nil && previous != filepath.Base(u.Stage) &&
			strings.HasPrefix(previous, "stage-") && filepath.Base(previous) == previous {
			dir := filepath.Join(base, previous)
			if data, err := os.ReadFile(filepath.Join(dir, "healthy")); err == nil && hexToken(string(data), 64) {
				_ = os.RemoveAll(dir)
			}
		}
	}
	return nil
}
func previousInstall() installStatus {
	var out installStatus
	exe, _ := os.Executable()
	if b, err := os.ReadFile(filepath.Join(transactionHome(exe), "result.json")); err == nil {
		_ = json.Unmarshal(b, &out)
	}
	return out
}

type updateOps struct {
	swap    func() error
	restore func() error
	launch  func() (func() error, error)
	healthy func() bool
}

// The previous release stays intact until the native service or the shell
// and its verified sidecar have acknowledged the new version.
func runSwitch(ops updateOps, finish func(string) error) error {
	if err := ops.swap(); err == nil {
		stop, err := ops.launch()
		if err == nil {
			if ops.healthy() {
				return finish("installed")
			}
			if err = stop(); err != nil {
				return err
			}
		}
	}
	if err := ops.restore(); err != nil {
		return err
	}
	if err := finish("rollback"); err != nil {
		return err
	}
	_, err := ops.launch()
	return err
}
func applyUpdate() error {
	self, e := os.Executable()
	if e != nil {
		return e
	}
	dir := filepath.Dir(self)
	base := filepath.Dir(dir)
	u, e := readPlan(base)
	if e != nil || u.Stage != dir || filepath.Base(self) != "apply"+binExtension() || fileSHA(self) != fileSHA(u.Exe) {
		return fault("update_invalid")
	}
	lock, e := beginTransaction(base)
	if e != nil {
		return e
	}
	defer lock.Close()
	if e = stopOld(&u); e != nil {
		_ = u.finish("rollback")
		return e
	}
	return runSwitch(updateOps{
		swap:    func() error { return swapProgram(&u, false) },
		restore: func() error { return swapProgram(&u, true) },
		launch:  func() (func() error, error) { return launchProgram(&u) },
		healthy: func() bool {
			return waitFor(85*time.Second, func() bool {
				data, _ := os.ReadFile(u.file("healthy"))
				return string(data) == u.Ticket
			})
		},
	}, u.finish)
}
func waitFor(limit time.Duration, fn func() bool) bool {
	until := time.Now().Add(limit)
	for time.Now().Before(until) {
		if fn() {
			return true
		}
		time.Sleep(200 * time.Millisecond)
	}
	return false
}

var shellConfirmed atomic.Bool

func (w *workArea) checkInstalled(ctx context.Context, desktop bool) error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	dir := transactionHome(exe)
	u, err := readPlan(dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil || exe != u.Exe {
		return fault("update_invalid")
	}
	// An interrupted switch may leave the old program in place. Never start
	// a second lease loop while an installer still owns this transaction.
	candidate := u.Version == version && strconv.Itoa(u.Build) == buildNumber
	if !candidate {
		lock, e := beginTransaction(dir)
		if e != nil {
			return e
		}
		defer lock.Close()
		return u.finish("rollback")
	}
	healthy := func() bool {
		if ctx.Err() != nil {
			return false
		}
		if desktop {
			return shellConfirmed.Load()
		}
		w.pairingMu.Lock()
		defer w.pairingMu.Unlock()
		return w.pairConsole != nil
	}
	if !waitFor(50*time.Second, healthy) {
		return fault("update_helper")
	}
	if err = os.WriteFile(u.file("healthy"), []byte(u.Ticket), 0600); err != nil {
		return err
	}
	if waitFor(10*time.Second, func() bool {
		_, e := os.Lstat(filepath.Join(dir, "pending.json"))
		return errors.Is(e, os.ErrNotExist)
	}) {
		return nil
	}
	// Power loss after switching and before acknowledgement. The new version
	// has now passed its normal local startup checks independently.
	lock, e := beginTransaction(dir)
	if e != nil {
		return e
	}
	defer lock.Close()
	return u.finish("installed")
}
