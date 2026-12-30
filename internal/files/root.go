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
var ErrOutcomeUncertain = errors.New("operation_result_uncertain")

type Root struct {
	Config   config.Root
	FS       FileSystem
	Revision string
	device   uint64
	Remote   bool
}

type Info struct {
	Name       string `json:"name"`
	Directory  bool   `json:"directory"`
	Size       int64  `json:"size"`
	ModifiedMS int64  `json:"modified_ms"`
	ModTimeNS  int64  `json:"-"`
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
	return &Root{Config: c, FS: &localFS{root}, Revision: hex.EncodeToString(revision[:]), device: uint64(stat.Dev)}, nil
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
		if part == "" || part == "." || part == ".." || strings.HasPrefix(part, UploadPrefix) || generatedPrivateName(part) || (index == 0 && part == InternalDirectory) {
			return "", ErrInvalidPath
		}
	}
	return input, nil
}

func (r *Root) Check(name string) error {
	return r.checkPath(name, "")
}

// Use the identities already read during the component walk. On SMB, two
// different spellings can refer to the same directory.
func (r *Root) checkPath(name, excluded string) error {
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
		if !r.sameDevice(info) {
			return ErrUnsupported
		}
		if excluded != "" && identity(info) == excluded {
			return ErrInvalidPath
		}
	}
	return nil
}

func identity(info os.FileInfo) string {
	if remote, ok := info.Sys().(interface{ ObjectIdentity() string }); ok {
		return remote.ObjectIdentity()
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return ""
	}
	return fmt.Sprintf("%x:%x", stat.Dev, stat.Ino)
}

func (r *Root) sameDevice(info os.FileInfo) bool {
	if r.Remote {
		return identity(info) != ""
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	return ok && uint64(stat.Dev) == r.device
}

func Describe(info os.FileInfo) Info {
	version := sha256.Sum256([]byte(fmt.Sprintf("%s:%d:%d:%d", identity(info), info.Size(), info.ModTime().UnixNano(), info.Mode())))
	return Info{Name: info.Name(), Directory: info.IsDir(), Size: info.Size(), ModifiedMS: info.ModTime().UnixMilli(),
		ModTimeNS: info.ModTime().UnixNano(), Version: hex.EncodeToString(version[:]), Identity: identity(info)}
}

// OpenDirectoryNoFollow opens a local directory inside the root without repeating
// component-wise checkPath traversal, relying on os.Root and O_NOFOLLOW.
func (r *Root) OpenDirectoryNoFollow(name string) (File, Info, error) {
	clean, err := Path(name, true)
	if err != nil {
		return nil, Info{}, err
	}
	if r.Remote {
		if err := r.Check(clean); err != nil {
			return nil, Info{}, err
		}
	}
	file, err := r.FS.OpenFile(clean, os.O_RDONLY|syscall.O_DIRECTORY|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return nil, Info{}, err
	}
	info, err := file.Stat()
	if err != nil || !info.IsDir() || !r.sameDevice(info) {
		file.Close()
		if err != nil {
			return nil, Info{}, err
		}
		return nil, Info{}, ErrUnsupported
	}
	return file, Describe(info), nil
}

// LstatDirectoryIdentity verifies a local directory's identity in a single Lstat call.
func (r *Root) LstatDirectoryIdentity(name string) (string, error) {
	clean, err := Path(name, true)
	if err != nil {
		return "", err
	}
	if r.Remote {
		info, err := r.Stat(clean)
		if err != nil {
			return "", err
		}
		if !info.Directory {
			return "", ErrUnsupported
		}
		return info.Identity, nil
	}
	info, err := r.FS.Lstat(clean)
	if err != nil {
		return "", err
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() || !r.sameDevice(info) {
		return "", ErrUnsupported
	}
	return identity(info), nil
}

func (r *Root) Stat(name string) (Info, error) {
	return r.StatOutside(name, "")
}

// StatOutside also rejects a destination at or below the excluded directory.
func (r *Root) StatOutside(name, excluded string) (Info, error) {
	if err := r.checkPath(name, excluded); err != nil {
		return Info{}, err
	}
	info, err := r.FS.Lstat(name)
	if err != nil {
		return Info{}, err
	}
	if !info.IsDir() && !info.Mode().IsRegular() {
		return Info{}, ErrUnsupported
	}
	if excluded != "" && identity(info) == excluded {
		return Info{}, ErrInvalidPath
	}
	return Describe(info), nil
}

func (r *Root) OpenRegular(name string) (File, Info, error) {
	return r.OpenRegularWithFlags(name, os.O_RDONLY)
}

func (r *Root) OpenRegularWithFlags(name string, flags int) (File, Info, error) {
	if err := r.Check(name); err != nil {
		return nil, Info{}, err
	}
	f, err := r.FS.OpenFile(name, flags|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, Info{}, err
	}
	info, err := f.Stat()
	if err != nil {
		f.Close()
		return nil, Info{}, err
	}
	if !info.Mode().IsRegular() || !r.sameDevice(info) {
		f.Close()
		return nil, Info{}, ErrUnsupported
	}
	return f, Describe(info), nil
}

func (r *Root) List(ctx context.Context, name, after string, limit int) ([]Info, bool, error) {
	return r.ListMatching(ctx, name, after, limit, nil, strings.Compare)
}

func (r *Root) ListMatching(ctx context.Context, name, after string, limit int,
	include func(string, bool) bool, compare func(string, string) int) ([]Info, bool, error) {
	items := []Info{}
	more := false
	err := r.VisitDirectory(ctx, name, func(name string, directory bool) bool {
		return (after == "" || compare(name, after) > 0) && (include == nil || include(name, directory))
	}, func(batch []Info) {
		items = append(items, batch...)
		sort.Slice(items, func(i, j int) bool { return compare(items[i].Name, items[j].Name) < 0 })
		if len(items) > limit {
			items = items[:limit]
			more = true
		}
	})
	if err != nil {
		return nil, false, err
	}
	return items, more, nil
}

// VisitDirectory visits one directory in bounded batches without imposing an order.
func (r *Root) VisitDirectory(ctx context.Context, name string,
	include func(string, bool) bool, visit func([]Info)) error {
	if err := r.Check(name); err != nil {
		return err
	}
	dir, err := r.FS.Open(name)
	if err != nil {
		return err
	}
	defer dir.Close()
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		entries, readErr := dir.ReadDir(128)
		batch := make([]Info, 0, len(entries))
		for _, entry := range entries {
			if strings.HasPrefix(entry.Name(), UploadPrefix) || generatedPrivateName(entry.Name()) ||
				(name == "." && entry.Name() == InternalDirectory) || entry.Type()&os.ModeSymlink != 0 ||
				(include != nil && !include(entry.Name(), entry.IsDir())) {
				continue
			}
			info, err := entry.Info()
			if err != nil {
				return err
			}
			if (!info.Mode().IsRegular() && !info.IsDir()) || !r.sameDevice(info) {
				continue
			}
			batch = append(batch, Describe(info))
		}
		if len(batch) > 0 {
			visit(batch)
		}
		if errors.Is(readErr, io.EOF) {
			return nil
		}
		if readErr != nil {
			return readErr
		}
	}
}

func (r *Root) PrepareInternal(kind, id string, parent ...string) (string, error) {
	if r.Config.ReadOnly {
		return "", fs.ErrPermission
	}
	if remote, ok := r.FS.(interface {
		PrepareInternal(string, string, string) (string, error)
	}); ok {
		location := "."
		if len(parent) > 0 {
			location = parent[0]
		}
		return remote.PrepareInternal(kind, id, location)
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

func (r *Root) TemporaryCopyPath(parent, workspace, id string) string {
	if r.Remote {
		return path.Join(parent, UploadPrefix+"copy-"+id)
	}
	return path.Join(workspace, id)
}

func (r *Root) InternalPath(kind, id, parent string) string {
	if r.Remote {
		return path.Join(parent, InternalDirectory+"-"+kind+"-"+id)
	}
	return path.Join(InternalDirectory, kind, id)
}

func IsCommitPath(name string) bool {
	return strings.HasPrefix(name, InternalDirectory+"/commits/") || strings.HasPrefix(path.Base(path.Dir(name)), InternalDirectory+"-commits-") && generatedPrivateName(path.Base(path.Dir(name)))
}

func (r *Root) PrivateDirectory(name string, info os.FileInfo) bool {
	if remote, ok := r.FS.(interface{ PrivateDirectory(string) bool }); ok {
		return remote.PrivateDirectory(name)
	}
	return info.Mode().Perm()&0077 == 0
}

func (r *Root) RemoveExpected(name string, before os.FileInfo) error {
	if remote, ok := r.FS.(interface {
		RemoveExpected(string, os.FileInfo) error
	}); ok {
		return remote.RemoveExpected(name, before)
	}
	return r.FS.Remove(name)
}

func generatedPrivateName(name string) bool {
	for _, kind := range []string{"jobs", "commits", "cleanup"} {
		prefix := InternalDirectory + "-" + kind + "-"
		if strings.HasPrefix(name, prefix) {
			value := strings.TrimPrefix(name, prefix)
			_, err := hex.DecodeString(value)
			return len(value) == 32 && err == nil
		}
	}
	return false
}

func (r *Root) Close() error { return r.FS.Close() }

func Code(err error) string {
	var networkError net.Error
	if errors.As(err, &networkError) && networkError.Timeout() {
		return "timeout"
	}
	switch {
	case errors.Is(err, ErrOutcomeUncertain):
		return "operation_result_uncertain"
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

func Changed(before Info, f interface{ Stat() (os.FileInfo, error) }) error {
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
