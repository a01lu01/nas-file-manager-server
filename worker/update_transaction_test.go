package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestInstallWaitsForReceiptsAndResumes(t *testing.T) {
	w := testNodeWork(t, "managed")
	w.policy = &policyStore{live: w}
	p := w.policy
	_, done := w.beginSlot("active.json")
	if done == nil {
		t.Fatal("no active slot")
	}
	p.holdNewTasks(true)
	if !w.draining() || p.installIdle() {
		t.Fatal("claimed while draining")
	}
	if _, release := w.beginSlot("active-2.json"); release != nil {
		t.Fatal("second slot admitted")
	}
	if err := w.root.WriteFile("active.json", []byte("{}"), 0600); err != nil {
		t.Fatal(err)
	}
	done()
	if p.installIdle() {
		t.Fatal("receipt not accounted")
	}
	_, release := w.beginSlot("active.json")
	if release == nil {
		t.Fatal("must finish the existing receipt")
	}
	if err := w.root.Remove("active.json"); err != nil {
		t.Fatal(err)
	}
	release()
	if !p.installIdle() {
		t.Fatal("never drained")
	}
	ctx, cancel := context.WithCancel(t.Context())
	i := &p.install
	i.cancel = cancel
	i.state.Phase = "ready"
	i.pending = &preparedUpdate{Stage: t.TempDir(), Ticket: strings.Repeat("a", 64)}
	if _, err := i.action(p, installRequest{Action: "commit", Ticket: "stale"}, true); codeOf(err) != "update_busy" {
		t.Fatal("wrong confirmation")
	}
	if _, err := i.action(p, installRequest{Action: "start", Ticket: i.pending.Ticket}, true); codeOf(err) != "update_busy" {
		t.Fatal("double install")
	}
	if _, err := i.action(p, installRequest{Action: "cancel"}, true); err != nil {
		t.Fatal(err)
	}
	i.failed(p, ctx.Err())
	if w.draining() || i.state.Phase != "idle" {
		t.Fatal("intake did not recover")
	}
}
func TestInstallTransaction(t *testing.T) {
	for _, tc := range []struct {
		failure string
		events  []string
	}{
		{"success", []string{"swap", "start", "check", "installed"}},
		{"swap", []string{"swap", "restore", "rollback", "start"}},
		{"launch", []string{"swap", "start", "restore", "rollback", "start"}},
		{"health", []string{"swap", "start", "check", "stop", "restore", "rollback", "start"}},
	} {
		t.Run(tc.failure, func(t *testing.T) {
			var events []string
			record := func(s string) error { events = append(events, s); return nil }
			failed := errors.New("simulated failure")
			err := runSwitch(updateOps{
				swap: func() error {
					record("swap")
					if tc.failure == "swap" {
						return failed
					}
					return nil
				},
				restore: func() error { return record("restore") },
				launch: func() (func() error, error) {
					record("start")
					if tc.failure == "launch" && len(events) == 2 {
						return nil, failed
					}
					return func() error { return record("stop") }, nil
				},
				healthy: func() bool { record("check"); return tc.failure == "success" },
			}, record)
			if err != nil || !reflect.DeepEqual(events, tc.events) {
				t.Fatal(err, events)
			}
		})
	}
}
func TestInstallJournalAndLock(t *testing.T) {
	parent := t.TempDir()
	exe := filepath.Join(parent, "app", "Contents", "MacOS", "nfm-media-worker")
	home := transactionHome(exe)
	if err := os.MkdirAll(home, 0700); err != nil {
		t.Fatal(err)
	}
	u := preparedUpdate{Stage: filepath.Join(home, "stage-test"), Exe: exe, Ticket: strings.Repeat("a", 64), Parent: 1, Owner: 2}
	if err := journal(home, "pending.json", u); err != nil {
		t.Fatal(err)
	}
	copy, err := readPlan(home)
	if err != nil || u != copy {
		t.Fatal(copy, err)
	}
	lock, err := beginTransaction(home)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Close()
	if f, err := beginTransaction(home); err == nil {
		f.Close()
		t.Fatal("concurrent installer")
	}
	if err := u.finish("rollback"); err != nil {
		t.Fatal(err)
	}
	if _, err := readPlan(home); !os.IsNotExist(err) {
		t.Fatal(err)
	}
}
