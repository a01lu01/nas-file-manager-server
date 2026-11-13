package files

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/a01lu01/nas-file-manager-server/internal/config"
)

func TestExclusiveRenameDoesNotOverwrite(t *testing.T) {
	directory := t.TempDir()
	for name, value := range map[string]string{"source": "new", "target": "original"} {
		if err := os.WriteFile(filepath.Join(directory, name), []byte(value), 0600); err != nil {
			t.Fatal(err)
		}
	}
	r, err := Open(config.Root{ID: "test", Path: directory, Backend: "delegated_local"})
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	if err := r.RenameExclusive("source", "target"); !errors.Is(err, os.ErrExist) {
		t.Fatal(err)
	}
	body, err := r.FS.ReadFile("target")
	if err != nil || string(body) != "original" {
		t.Fatal(string(body), err)
	}
	if err := r.RenameExclusive("source", "unique"); err != nil {
		t.Fatal(err)
	}
	if err := r.SyncDirectory("."); err != nil {
		t.Fatal(err)
	}
}
