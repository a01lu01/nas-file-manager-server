//go:build windows

package main

import (
	"archive/zip"
	"os"
	"path/filepath"
	"testing"
)

func TestWindowsUpdatePayload(t *testing.T) {
	home := t.TempDir()
	u := &preparedUpdate{Exe: filepath.Join(home, windowsFiles[0]), Stage: t.TempDir()}
	path := u.file("payload.zip")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	z := zip.NewWriter(f)
	for _, name := range windowsFiles {
		dst := filepath.Join(home, name)
		if err := os.MkdirAll(filepath.Dir(dst), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(dst, []byte("old"), 0600); err != nil {
			t.Fatal(err)
		}
		w, err := z.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = w.Write([]byte("new")); err != nil {
			t.Fatal(err)
		}
	}
	if err = z.Close(); err != nil {
		t.Fatal(err)
	}
	if err = f.Close(); err != nil {
		t.Fatal(err)
	}
	if err = platformPrepare(t.Context(), u, path); err != nil {
		t.Fatal(err)
	}
	for n, want := range []string{"new", "old"} {
		if err = swapProgram(u, n == 1); err != nil {
			t.Fatal(err)
		}
		for _, name := range windowsFiles {
			b, err := os.ReadFile(filepath.Join(home, name))
			if err != nil || string(b) != want {
				t.Fatal(name, err, string(b))
			}
		}
	}
}
