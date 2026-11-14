//go:build linux

package monitor

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/a01lu01/nas-file-manager-server/internal/config"
	"github.com/a01lu01/nas-file-manager-server/internal/files"
)

func TestLinuxSourceTracksWritesAndRenamesWithoutReadEvents(t *testing.T) {
	directory := t.TempDir()
	root, err := files.Open(config.Root{ID: "root", Backend: "delegated_local", Path: directory})
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	source, err := newSource()
	if err != nil {
		t.Fatal(err)
	}
	defer source.Close()
	file, err := openDirectory(root, ".")
	if err != nil {
		t.Fatal(err)
	}
	_, err = source.Add(file)
	file.Close()
	if err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(directory, "input.mp4"), []byte("test"), 0600)
	closed := false
	deadline := time.NewTimer(2 * time.Second)
	defer deadline.Stop()
	for !closed {
		select {
		case event := <-source.Events():
			closed = event.Name == "input.mp4" && event.Kind&closeEvent != 0
		case <-deadline.C:
			t.Fatal("missing close-write event")
		}
	}
	os.Rename(filepath.Join(directory, "input.mp4"), filepath.Join(directory, "renamed.mp4"))
	moved := false
	limit := time.After(2 * time.Second)
	for !moved {
		select {
		case event := <-source.Events():
			moved = event.Name == "renamed.mp4" && event.Kind&moveEvent != 0
		case <-limit:
			t.Fatal("missing move event")
		}
	}
	os.ReadFile(filepath.Join(directory, "renamed.mp4"))
	select {
	case event := <-source.Events():
		if event.Kind&(writeEvent|closeEvent|moveEvent) != 0 {
			t.Fatal("read caused a write observation", event)
		}
	case <-time.After(250 * time.Millisecond):
	}
}
