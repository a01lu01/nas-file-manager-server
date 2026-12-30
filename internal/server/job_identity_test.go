package server

import (
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/a01lu01/nas-file-manager-server/internal/files"
	"github.com/a01lu01/nas-file-manager-server/internal/store"
)

// Model an SMB namespace that accepts two spellings for one directory.
type aliasTestFS struct {
	files.FileSystem
	creates []string
}

func aliasTestPath(n string) string {
	if n == "courses" || strings.HasPrefix(n, "courses/") {
		return "Courses" + n[len("courses"):]
	}
	return n
}
func (v *aliasTestFS) Lstat(n string) (os.FileInfo, error) {
	return v.FileSystem.Lstat(aliasTestPath(n))
}
func (v *aliasTestFS) Open(n string) (files.File, error) { return v.FileSystem.Open(aliasTestPath(n)) }
func (v *aliasTestFS) Mkdir(n string, m os.FileMode) error {
	v.creates = append(v.creates, aliasTestPath(n))
	if len(v.creates) > 1 {
		return errors.New("unexpected recursive mkdir")
	}
	return v.FileSystem.Mkdir(aliasTestPath(n), m)
}
func TestCopyRejectsSourceOrDescendantByIdentity(t *testing.T) {
	f := newFixture(t)
	root := *f.app.roots["test"]
	for _, dir := range []string{"Courses", "Courses/week", "Other"} {
		if err := root.FS.Mkdir(dir, 0755); err != nil {
			t.Fatal(err)
		}
	}
	fs := &aliasTestFS{FileSystem: root.FS}
	root.FS = fs
	root.Remote = true
	src, e := root.Stat("Courses")
	if e != nil {
		t.Fatal(e)
	}
	for _, parent := range []string{"courses", "courses/week"} {
		args := jobRequest{RootID: "test", Source: "Courses", SourceVersion: src.Version, TargetParent: parent, TargetName: "backup"}
		x := &execution{server: f.app, ctx: t.Context(), root: &root, request: args, job: store.Job{ID: store.ID(), Owner: "oa", Kind: "copy"}, lastPoll: time.Now()}
		if err := x.copy(); !errors.Is(err, files.ErrInvalidPath) || len(fs.creates) > 0 {
			t.Fatalf("parent %s, mkdir %v, error %v", parent, fs.creates, err)
		}
	}
	if _, err := root.StatOutside("Other", src.Identity); err != nil {
		t.Fatal(err)
	}
}

type substitutedTestFS struct {
	files.FileSystem
	original, replacement os.FileInfo
	seen                  int
	removeCalled          bool
}

func (v *substitutedTestFS) Lstat(n string) (os.FileInfo, error) {
	if n != "entry" {
		return v.FileSystem.Lstat(n)
	}
	// Root.Stat checks each path component, then reads the final object.
	v.seen++
	if v.seen <= 2 {
		return v.original, nil
	}
	return v.replacement, nil
}
func (v *substitutedTestFS) RemoveExpected(_ string, _ os.FileInfo) error {
	v.removeCalled = true
	return errors.New("unexpected delete")
}
func TestRemoteDeleteRejectsReplacementAfterVersionCheck(t *testing.T) {
	for _, kind := range []string{"file", "directory"} {
		t.Run(kind, func(t *testing.T) {
			f := newFixture(t)
			root := *f.app.roots["test"]
			for _, name := range []string{"entry", "replacement"} {
				var err error
				if kind == "directory" {
					err = root.FS.Mkdir(name, 0700)
				} else {
					err = root.FS.WriteFile(name, []byte(name), 0600)
				}
				if err != nil {
					t.Fatal(err)
				}
			}
			a, e := root.FS.Lstat("entry")
			if e != nil {
				t.Fatal(e)
			}
			b, e := root.FS.Lstat("replacement")
			if e != nil {
				t.Fatal(e)
			}
			fs := &substitutedTestFS{FileSystem: root.FS, original: a, replacement: b}
			root.Remote = true
			root.FS = fs
			args := jobRequest{RootID: "test", Source: "entry", SourceVersion: files.Describe(a).Version}
			x := &execution{server: f.app, ctx: t.Context(), root: &root, request: args, job: store.Job{ID: store.ID(), Owner: "oa", Kind: "delete"}, lastPoll: time.Now()}
			if err := x.deleteRemote(); !errors.Is(err, files.ErrChanged) || fs.removeCalled {
				t.Fatalf("err=%v remove=%v", err, fs.removeCalled)
			}
		})
	}
}
