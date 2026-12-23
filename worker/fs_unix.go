//go:build unix

package main

import (
	"os"
	"syscall"
)

func openNoFollow(path string, flags int, perm os.FileMode) (*os.File, error) {
	return os.OpenFile(path, flags|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, perm)
}

func openRegular(root *os.Root, name string, flags int) (*os.File, error) {
	f, err := root.OpenFile(name, flags|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0o600)
	if err != nil {
		return nil, err
	}
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || !private(info, 0o600) || info.Sys().(*syscall.Stat_t).Nlink != 1 {
		f.Close()
		return nil, fault("workspace_unexpected_file")
	}
	return f, nil
}

func lockWorkFile(f *os.File) error {
	return syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
}

func openLockFile(root *os.Root) (*os.File, error) {
	return root.OpenFile(".lock", os.O_CREATE|os.O_RDWR|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0o600)
}

func device(info os.FileInfo) uint64 { return uint64(info.Sys().(*syscall.Stat_t).Dev) }

func fileStamp(f *os.File, info os.FileInfo) (cacheStamp, error) {
	_ = f
	st := info.Sys().(*syscall.Stat_t)
	return cacheStamp{uint64(st.Dev), uint64(st.Ino), info.Size(), info.ModTime().UnixNano()}, nil
}

func (w *workArea) mountDevice() uint64 {
	return device(w.mount)
}

func (w *workArea) sameMountDevice(info os.FileInfo) bool {
	return device(info) == device(w.mount)
}

func private(info os.FileInfo, perm os.FileMode) bool {
	return info.Mode().Perm() == perm && info.Sys().(*syscall.Stat_t).Uid == uint32(os.Geteuid())
}

func fsFreeBytes(f *os.File, _ string) (int64, error) {
	var info syscall.Statfs_t
	if err := syscall.Fstatfs(int(f.Fd()), &info); err != nil {
		return 0, fault("workspace_unavailable")
	}
	return int64(uint64(info.Bavail) * uint64(info.Bsize)), nil
}

func syncDir(root *os.Root) error {
	dir, err := root.Open(".")
	if err != nil {
		return err
	}
	defer dir.Close()
	return dir.Sync()
}

func defaultSettingsPaths() (mount, dir, ffmpeg, ffprobe string) {
	return "/data", "/data/nfm-media-worker/work", "/usr/bin/ffmpeg", "/usr/bin/ffprobe"
}
