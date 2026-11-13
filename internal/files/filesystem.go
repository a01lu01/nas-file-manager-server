package files

import (
	"io"
	"io/fs"
	"os"
)

// File contains the handle operations used by the shared transfer engine.
type File interface {
	io.ReadWriteSeeker
	io.Closer
	Stat() (os.FileInfo, error)
	ReadDir(int) ([]fs.DirEntry, error)
	Sync() error
	Chmod(os.FileMode) error
}

type FileSystem interface {
	Open(string) (File, error)
	OpenFile(string, int, os.FileMode) (File, error)
	Stat(string) (os.FileInfo, error)
	Lstat(string) (os.FileInfo, error)
	Mkdir(string, os.FileMode) error
	Remove(string) error
	ReadFile(string) ([]byte, error)
	WriteFile(string, []byte, os.FileMode) error
	Chmod(string, os.FileMode) error
	RenameNoReplace(string, string, string) error
	SyncDirectory(string) error
	Close() error
}

type localFS struct{ *os.Root }

func (r *localFS) Open(name string) (File, error) { return r.Root.Open(name) }
func (r *localFS) OpenFile(name string, flag int, mode os.FileMode) (File, error) {
	return r.Root.OpenFile(name, flag, mode)
}
