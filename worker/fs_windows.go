//go:build windows

package main

import (
	"os"
	"syscall"
	"unsafe"
)

const (
	winLockfileFailImmediately = 0x00000001
	winLockfileExclusiveLock   = 0x00000002
	winFileFlagOpenReparse     = 0x00200000
)

func openNoFollow(path string, flags int, perm os.FileMode) (*os.File, error) {
	// 对只读路径先检查 Lstat 拒绝符号链接/重解析点，再打开并二次核验句柄属性。
	if info, err := os.Lstat(path); err == nil {
		if info.Mode()&os.ModeSymlink != 0 {
			return nil, fault("workspace_unexpected_file")
		}
	}
	f, err := os.OpenFile(path, flags, perm)
	if err != nil {
		return nil, err
	}
	var bh syscall.ByHandleFileInformation
	if err := syscall.GetFileInformationByHandle(syscall.Handle(f.Fd()), &bh); err != nil ||
		bh.FileAttributes&syscall.FILE_ATTRIBUTE_REPARSE_POINT != 0 {
		f.Close()
		return nil, fault("workspace_unexpected_file")
	}
	return f, nil
}

func openRegular(root *os.Root, name string, flags int) (*os.File, error) {
	// Go 1.24+ os.Root 在 Windows 上内置防符号链接/路径穿越检查；打开后进一步核验重解析点与硬链接数。
	f, err := root.OpenFile(name, flags, 0o600)
	if err != nil {
		return nil, err
	}
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || !private(info, 0o600) {
		f.Close()
		return nil, fault("workspace_unexpected_file")
	}
	var bh syscall.ByHandleFileInformation
	if err := syscall.GetFileInformationByHandle(syscall.Handle(f.Fd()), &bh); err != nil ||
		bh.FileAttributes&syscall.FILE_ATTRIBUTE_REPARSE_POINT != 0 || bh.NumberOfLinks != 1 {
		f.Close()
		return nil, fault("workspace_unexpected_file")
	}
	return f, nil
}

func lockWorkFile(f *os.File) error {
	var ov syscall.Overlapped
	r1, _, e1 := procLockFileEx.Call(
		f.Fd(),
		winLockfileExclusiveLock|winLockfileFailImmediately,
		0,
		1,
		0,
		uintptr(unsafe.Pointer(&ov)),
	)
	if r1 == 0 {
		return e1
	}
	return nil
}

func openLockFile(root *os.Root) (*os.File, error) {
	return root.OpenFile(".lock", os.O_CREATE|os.O_RDWR, 0o600)
}

func handleVolumeSerial(f *os.File) uint64 {
	if f == nil {
		return 0
	}
	var bh syscall.ByHandleFileInformation
	if err := syscall.GetFileInformationByHandle(syscall.Handle(f.Fd()), &bh); err != nil {
		return 0
	}
	return uint64(bh.VolumeSerialNumber)
}

func fileStamp(f *os.File, info os.FileInfo) (cacheStamp, error) {
	var bh syscall.ByHandleFileInformation
	if err := syscall.GetFileInformationByHandle(syscall.Handle(f.Fd()), &bh); err != nil {
		return cacheStamp{}, err
	}
	ino := (uint64(bh.FileIndexHigh) << 32) | uint64(bh.FileIndexLow)
	return cacheStamp{uint64(bh.VolumeSerialNumber), ino, info.Size(), info.ModTime().UnixNano()}, nil
}

func (w *workArea) mountDevice() uint64 {
	return handleVolumeSerial(w.lock)
}

func (w *workArea) sameMountDevice(info os.FileInfo) bool {
	// Windows 下工作区由 os.Root 约束在根目录内，拒绝符号链接/重解析点即可防跨卷逃逸。
	return info.Mode()&os.ModeSymlink == 0
}

func private(info os.FileInfo, _ os.FileMode) bool {
	// Windows NTFS 不使用 POSIX 0600/0700 权限位；此处拒绝符号链接和特殊设备节点。
	return info.Mode()&(os.ModeSymlink|os.ModeDevice|os.ModeNamedPipe|os.ModeSocket) == 0
}

func fsFreeBytes(_ *os.File, dirPath string) (int64, error) {
	ptr, err := syscall.UTF16PtrFromString(dirPath)
	if err != nil {
		return 0, fault("workspace_unavailable")
	}
	var freeAvail uint64
	r1, _, _ := procGetDiskFreeSpaceExW.Call(
		uintptr(unsafe.Pointer(ptr)),
		uintptr(unsafe.Pointer(&freeAvail)),
		0,
		0,
	)
	if r1 == 0 {
		return 0, fault("workspace_unavailable")
	}
	return int64(freeAvail), nil
}

func syncDir(_ *os.Root) error {
	// Windows 不支持对目录句柄执行 FlushFileBuffers/Sync。
	return nil
}

func defaultSettingsPaths() (mount, dir, ffmpeg, ffprobe string) {
	return `C:\ProgramData\NFM-Worker`, `C:\ProgramData\NFM-Worker\work`, `C:\ProgramData\NFM-Worker\bin\ffmpeg.exe`, `C:\ProgramData\NFM-Worker\bin\ffprobe.exe`
}
