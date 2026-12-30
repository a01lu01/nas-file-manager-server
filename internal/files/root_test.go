package files

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/a01lu01/nas-file-manager-server/internal/config"
)

func TestPathsAndSymlinks(t *testing.T) {
	for _, name := range []string{"../secret", "/absolute", "x/../y", "x//y", "x\\y", "x\x00y", ".nfm-internal/x", "."} {
		if _, err := Path(name, false); !errors.Is(err, ErrInvalidPath) {
			t.Fatal(name, err)
		}
	}
	for _, name := range []string{"目录/图 1.jpg", ".nfm-personal.txt", "100%.txt"} {
		if _, err := Path(name, false); err != nil {
			t.Fatal(name, err)
		}
	}
	directory := t.TempDir()
	outside := t.TempDir()
	if err := os.WriteFile(filepath.Join(outside, "secret"), []byte("secret"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(directory, "link")); err != nil {
		t.Fatal(err)
	}
	r, err := Open(config.Root{ID: "test", Backend: "delegated_local", Path: directory})
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	if _, _, err := r.OpenRegular("link/secret"); err == nil {
		t.Fatal("escaped root")
	}
	if err := os.MkdirAll(filepath.Join(directory, "nested/sub"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(directory, "nested/regular"), []byte("x"), 0600); err != nil {
		t.Fatal(err)
	}
	dirFile, dirInfo, err := r.OpenDirectoryNoFollow("nested/sub")
	if err != nil {
		t.Fatal(err)
	}
	dirFile.Close()
	id, err := r.LstatDirectoryIdentity("nested/sub")
	if err != nil || id != dirInfo.Identity {
		t.Fatalf("identity mismatch: %s vs %s (%v)", id, dirInfo.Identity, err)
	}
	for _, invalid := range []string{"link", "nested/regular", "../secret", ".nfm-internal/x"} {
		if f, _, err := r.OpenDirectoryNoFollow(invalid); err == nil {
			f.Close()
			t.Fatalf("expected error opening %s", invalid)
		}
		if _, err := r.LstatDirectoryIdentity(invalid); err == nil {
			t.Fatalf("expected error stating %s", invalid)
		}
	}
}

func TestBoundedListingAndResourceVersions(t *testing.T) {
	directory := t.TempDir()
	for _, name := range []string{"c", "b", "a", ".nfm-internal"} {
		if err := os.WriteFile(filepath.Join(directory, name), []byte(name), 0600); err != nil {
			t.Fatal(err)
		}
	}
	r, err := Open(config.Root{ID: "test", Backend: "delegated_local", Path: directory})
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	items, more, err := r.List(context.Background(), ".", "", 2)
	if err != nil || !more || len(items) != 2 || items[0].Name != "a" || items[1].Name != "b" {
		t.Fatal(items, more, err)
	}
	items, more, err = r.List(context.Background(), ".", "b", 2)
	if err != nil || more || len(items) != 1 || items[0].Name != "c" {
		t.Fatal(items, more, err)
	}
	f, before, err := r.OpenRegular("a")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := r.FS.WriteFile("a", []byte("changed"), 0600); err != nil {
		t.Fatal(err)
	}
	if !errors.Is(Changed(before, f), ErrChanged) {
		t.Fatal("missed mutation")
	}
}

func TestPrivateTaskDirectories(t *testing.T) {
	r, err := Open(config.Root{ID: "test", Backend: "delegated_local", Path: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	for _, id := range []string{"first", "second"} {
		name, err := r.PrepareInternal("jobs", id)
		if err != nil {
			t.Fatal(err)
		}
		for _, directory := range []string{InternalDirectory, InternalDirectory + "/jobs", name} {
			info, err := r.FS.Lstat(directory)
			if err != nil || !info.IsDir() || info.Mode().Perm() != 0700 {
				t.Fatal(directory, info, err)
			}
		}
	}
}

func TestExistingUnsafePrivateDirectoryIsUnchanged(t *testing.T) {
	r, err := Open(config.Root{ID: "test", Backend: "delegated_local", Path: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	if err := r.FS.Mkdir(InternalDirectory, 0755); err != nil {
		t.Fatal(err)
	}
	if _, err := r.PrepareInternal("jobs", "test"); !errors.Is(err, ErrPrivatePermissions) {
		t.Fatal(err)
	}
	info, err := r.FS.Lstat(InternalDirectory)
	if err != nil || info.Mode().Perm() != 0755 {
		t.Fatal(info, err)
	}
}
