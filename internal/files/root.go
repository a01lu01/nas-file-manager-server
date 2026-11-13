package files

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"os"
	"path"
	"sort"
	"strings"
	"syscall"
	"time"
	"unicode/utf8"

	"github.com/a01lu01/nas-file-manager-server/internal/config"
)

const InternalDirectory = ".nfm-internal"
const UploadPrefix = ".nfm-upload-"

var ErrInvalidPath = errors.New("invalid_path")
var ErrUnsupported = errors.New("unsupported_file_type")
var ErrChanged = errors.New("source_changed")
var ErrBusy = errors.New("active_transfer")
var ErrPrivatePermissions = errors.New("private_directory_permissions")

type Root struct {
	Config   config.Root
	FS       *os.Root
	Revision string
	device   uint64
}

type Info struct {
	Name       string `json:"name"`
	Directory  bool   `json:"directory"`
	Size       int64  `json:"size"`
	ModifiedMS int64  `json:"modified_ms"`
	Version    string `json:"version"`
	Identity   string `json:"-"`
}

func Open(c config.Root) (*Root, error) {
	root, err := os.OpenRoot(c.Path)
	if err != nil {
		return nil, err
	}
	info, err := root.Stat(".")
	if err != nil {
		root.Close()
		return nil, err
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		root.Close()
		return nil, ErrUnsupported
	}
	revision := sha256.Sum256([]byte(c.Backend + "\x00" + c.Path + "\x00" + identity(info)))
	return &Root{Config: c, FS: root, Revision: hex.EncodeToString(revision[:]), device: uint64(stat.Dev)}, nil
}

func Path(input string, allowRoot bool) (string, error) {
	if !utf8.ValidString(input) || len(input) > 4096 || strings.ContainsAny(input, "\\\x00") || strings.HasPrefix(input, "/") {
		return "", ErrInvalidPath
	}
	if input == "" || input == "." {
		if allowRoot {
			return ".", nil
		}
		return "", ErrInvalidPath
	}
	for index, part := range strings.Split(input, "/") {
		if part == "" || part == "." || part == ".." || strings.HasPrefix(part, UploadPrefix) || (index == 0 && part == InternalDirectory) {
			return "", ErrInvalidPath
		}
	}
	return input, nil
}

func (r *Root) Check(name string) error {
	if name == "." {
		return nil
	}
	current := ""
	for _, part := range strings.Split(name, "/") {
		current = path.Join(current, part)
		info, err := r.FS.Lstat(current)
		if err != nil {
			return err
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return ErrUnsupported
		}
		stat, ok := info.Sys().(*syscall.Stat_t)
		if !ok || uint64(stat.Dev) != r.device {
			return ErrUnsupported
		}
	}
	return nil
}

func identity(info os.FileInfo) string {
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return ""
	}
	return fmt.Sprintf("%x:%x", stat.Dev, stat.Ino)
}

func Describe(info os.FileInfo) Info {
	version := sha256.Sum256([]byte(fmt.Sprintf("%s:%d:%d:%d", identity(info), info.Size(), info.ModTime().UnixNano(), info.Mode())))
	return Info{Name: info.Name(), Directory: info.IsDir(), Size: info.Size(), ModifiedMS: info.ModTime().UnixMilli(),
		Version: hex.EncodeToString(version[:]), Identity: identity(info)}
}

func (r *Root) Stat(name string) (Info, error) {
	if err := r.Check(name); err != nil {
		return Info{}, err
	}
	info, err := r.FS.Lstat(name)
	if err != nil {
		return Info{}, err
	}
	if !info.IsDir() && !info.Mode().IsRegular() {
		return Info{}, ErrUnsupported
	}
	return Describe(info), nil
}

func (r *Root) OpenRegular(name string) (*os.File, Info, error) {
	if err := r.Check(name); err != nil {
		return nil, Info{}, err
	}
	f, err := r.FS.OpenFile(name, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, Info{}, err
	}
	info, err := f.Stat()
	if err != nil {
		f.Close()
		return nil, Info{}, err
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !info.Mode().IsRegular() || !ok || uint64(stat.Dev) != r.device {
		f.Close()
		return nil, Info{}, ErrUnsupported
	}
	return f, Describe(info), nil
}

func (r *Root) List(ctx context.Context, name, after string, limit int) ([]Info, bool, error) {
	if err := r.Check(name); err != nil {
		return nil, false, err
	}
	dir, err := r.FS.Open(name)
	if err != nil {
		return nil, false, err
	}
	defer dir.Close()
	// Keep only the smallest page candidates while incrementally enumerating the directory.
	items := []Info{}
	more := false
	for {
		if err := ctx.Err(); err != nil {
			return nil, false, err
		}
		entries, readErr := dir.ReadDir(128)
		for _, entry := range entries {
			if entry.Name() <= after || strings.HasPrefix(entry.Name(), UploadPrefix) || (name == "." && entry.Name() == InternalDirectory) {
				continue
			}
			if entry.Type()&os.ModeSymlink != 0 {
				continue
			}
			info, err := entry.Info()
			if err != nil {
				return nil, false, err
			}
			if !info.Mode().IsRegular() && !info.IsDir() {
				continue
			}
			stat, ok := info.Sys().(*syscall.Stat_t)
			if !ok || uint64(stat.Dev) != r.device {
				continue
			}
			items = append(items, Describe(info))
		}
		sort.Slice(items, func(i, j int) bool { return items[i].Name < items[j].Name })
		if len(items) > limit {
			items = items[:limit]
			more = true
		}
		if readErr != nil {
			if errors.Is(readErr, fs.ErrNotExist) {
				return nil, false, readErr
			}
			if !errors.Is(readErr, io.EOF) {
				return nil, false, readErr
			}
			break
		}
	}
	return items, more, nil
}

func (r *Root) PrepareInternal(kind, id string) (string, error) {
	if r.Config.ReadOnly {
		return "", fs.ErrPermission
	}
	for _, name := range []string{InternalDirectory, path.Join(InternalDirectory, kind)} {
		createErr := r.FS.Mkdir(name, 0700)
		if createErr != nil && !errors.Is(createErr, fs.ErrExist) {
			return "", createErr
		}
		if createErr == nil {
			// A NAS may apply inherited ACLs after mkdir. Tighten only directories
			// created by this call, before writing any private task data into them.
			directory, err := r.FS.OpenFile(name, os.O_RDONLY|syscall.O_DIRECTORY|syscall.O_NOFOLLOW, 0)
			if err != nil {
				return "", err
			}
			chmodErr := directory.Chmod(0700)
			closeErr := directory.Close()
			if chmodErr != nil {
				return "", chmodErr
			}
			if closeErr != nil {
				return "", closeErr
			}
		}
		info, err := r.FS.Lstat(name)
		if err != nil {
			return "", err
		}
		if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
			return "", ErrUnsupported
		}
		if info.Mode().Perm()&0077 != 0 {
			return "", ErrPrivatePermissions
		}
	}
	name := path.Join(InternalDirectory, kind, id)
	if err := r.FS.Mkdir(name, 0700); err != nil {
		return "", err
	}
	return name, nil
}

func (r *Root) Close() error { return r.FS.Close() }

func Code(err error) string {
	var networkError net.Error
	if errors.As(err, &networkError) && networkError.Timeout() {
		return "timeout"
	}
	switch {
	case errors.Is(err, ErrInvalidPath):
		return "invalid_path"
	case errors.Is(err, ErrUnsupported):
		return "unsupported_file_type"
	case errors.Is(err, ErrChanged):
		return "source_changed"
	case errors.Is(err, ErrBusy):
		return "active_transfer"
	case errors.Is(err, ErrPrivatePermissions):
		return "private_directory_permissions"
	case errors.Is(err, fs.ErrPermission):
		return "permission_denied"
	case errors.Is(err, fs.ErrNotExist):
		return "not_found"
	case errors.Is(err, fs.ErrExist):
		return "conflict"
	case errors.Is(err, syscall.ENOSPC):
		return "insufficient_space"
	case errors.Is(err, context.DeadlineExceeded):
		return "timeout"
	case errors.Is(err, context.Canceled):
		return "cancelled"
	default:
		return "storage_failure"
	}
}

func Changed(before Info, f *os.File) error {
	after, err := f.Stat()
	if err != nil {
		return err
	}
	if before.Version != Describe(after).Version {
		return ErrChanged
	}
	return nil
}

func Deadline(ctx context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(ctx, 30*time.Second)
}
