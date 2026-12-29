//go:build linux

package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestAtomicServiceUpdateRollback(t *testing.T) {
	home := t.TempDir()
	exe := filepath.Join(home, "nfm-media-worker")
	u := &preparedUpdate{Exe: exe, Stage: t.TempDir()}
	config := filepath.Join(home, "worker.json")
	for path, data := range map[string]string{exe: "worker3", stagedWorker(u): "worker4", config: "untouched"} {
		if err := os.WriteFile(path, []byte(data), 0700); err != nil {
			t.Fatal(err)
		}
	}
	check := func(path, want string) {
		b, e := os.ReadFile(path)
		if string(b) != want || e != nil {
			t.Fatal(e, path, string(b))
		}
	}
	if err := swapProgram(u, false); err != nil {
		t.Fatal(err)
	}
	check(exe, "worker4")
	check(u.file("previous"), "worker3")
	if err := swapProgram(u, true); err != nil {
		t.Fatal(err)
	}
	check(exe, "worker3")
	check(config, "untouched")
}
