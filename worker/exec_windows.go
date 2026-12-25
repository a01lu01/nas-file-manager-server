//go:build windows

package main

import (
	"context"
	"errors"
	"io"
	"os"
	"strings"
	"syscall"
	"unicode/utf16"
	"unsafe"
)

var (
	kernel32DLL                  = syscall.NewLazyDLL("kernel32.dll")
	procCreateJobObjectW         = kernel32DLL.NewProc("CreateJobObjectW")
	procSetInformationJobObject  = kernel32DLL.NewProc("SetInformationJobObject")
	procAssignProcessToJobObject = kernel32DLL.NewProc("AssignProcessToJobObject")
	procTerminateJobObject       = kernel32DLL.NewProc("TerminateJobObject")
	procResumeThread             = kernel32DLL.NewProc("ResumeThread")
	procLockFileEx               = kernel32DLL.NewProc("LockFileEx")
	procGetDiskFreeSpaceExW      = kernel32DLL.NewProc("GetDiskFreeSpaceExW")
	procGlobalMemoryStatusEx     = kernel32DLL.NewProc("GlobalMemoryStatusEx")
	procGetSystemTimes           = kernel32DLL.NewProc("GetSystemTimes")
)

const (
	jobObjectExtendedLimitInformation = 9
	jobObjectLimitKillOnJobClose      = 0x00002000

	winCreateSuspended          = 0x00000004
	winCreateUnicodeEnvironment = 0x00000400
	winBelowNormalPriorityClass = 0x00004000
	winCreateNoWindow           = 0x08000000
)

// 对应 Win32 JOBOBJECT_BASIC_LIMIT_INFORMATION（windows/amd64 64 字节对齐）。
type jobObjectBasicLimitInformation struct {
	PerProcessUserTimeLimit int64
	PerJobUserTimeLimit     int64
	LimitFlags              uint32
	MinimumWorkingSetSize   uintptr
	MaximumWorkingSetSize   uintptr
	ActiveProcessLimit      uint32
	Affinity                uintptr
	PriorityClass           uint32
	SchedulingClass         uint32
}

// 对应 Win32 IO_COUNTERS（48 字节）。
type winIOCounters struct {
	ReadOperationCount  uint64
	WriteOperationCount uint64
	OtherOperationCount uint64
	ReadTransferCount   uint64
	WriteTransferCount  uint64
	OtherTransferCount  uint64
}

// 对应 Win32 JOBOBJECT_EXTENDED_LIMIT_INFORMATION（windows/amd64 144 字节）。
type jobObjectExtendedLimitInformationData struct {
	BasicLimitInformation jobObjectBasicLimitInformation
	IoInfo                winIOCounters
	ProcessMemoryLimit    uintptr
	JobMemoryLimit        uintptr
	PeakProcessMemoryUsed uintptr
	PeakJobMemoryUsed     uintptr
}

func createKillOnCloseJob() (syscall.Handle, error) {
	r1, _, e1 := procCreateJobObjectW.Call(0, 0)
	if r1 == 0 {
		return 0, e1
	}
	job := syscall.Handle(r1)
	var info jobObjectExtendedLimitInformationData
	info.BasicLimitInformation.LimitFlags = jobObjectLimitKillOnJobClose
	ok, _, e2 := procSetInformationJobObject.Call(
		uintptr(job),
		jobObjectExtendedLimitInformation,
		uintptr(unsafe.Pointer(&info)),
		unsafe.Sizeof(info),
	)
	if ok == 0 {
		_ = syscall.CloseHandle(job)
		return 0, e2
	}
	return job, nil
}

func buildWindowsCommandLine(program string, args []string) string {
	parts := make([]string, 0, len(args)+1)
	parts = append(parts, syscall.EscapeArg(program))
	for _, arg := range args {
		parts = append(parts, syscall.EscapeArg(arg))
	}
	return strings.Join(parts, " ")
}

func buildWindowsEnvBlock(directory string) []uint16 {
	// 仅透传系统运行 DLL 与 GPU 驱动/着色器缓存必需的基础变量，避免将节点密钥等敏感环境变量带入 FFmpeg。
	keep := []string{
		"SYSTEMROOT", "SYSTEMDRIVE", "WINDIR", "COMSPEC", "PATH", "PATHEXT",
		"NUMBER_OF_PROCESSORS", "PROCESSOR_ARCHITECTURE",
		"PROGRAMDATA", "LOCALAPPDATA", "APPDATA", "USERPROFILE",
	}
	entries := make([]string, 0, len(keep)+4)
	for _, key := range keep {
		if val, ok := os.LookupEnv(key); ok && val != "" {
			entries = append(entries, key+"="+val)
		}
	}
	entries = append(entries,
		"LC_ALL=C",
		"TMP="+directory,
		"TEMP="+directory,
		"TMPDIR="+directory,
	)
	var block []uint16
	for _, entry := range entries {
		block = append(block, utf16.Encode([]rune(entry))...)
		block = append(block, 0)
	}
	block = append(block, 0)
	return block
}

func openInheritableNul() (syscall.Handle, error) {
	name, err := syscall.UTF16PtrFromString("NUL")
	if err != nil {
		return syscall.InvalidHandle, err
	}
	var sa syscall.SecurityAttributes
	sa.Length = uint32(unsafe.Sizeof(sa))
	sa.InheritHandle = 1
	return syscall.CreateFile(
		name,
		syscall.GENERIC_READ|syscall.GENERIC_WRITE,
		syscall.FILE_SHARE_READ|syscall.FILE_SHARE_WRITE,
		&sa,
		syscall.OPEN_EXISTING,
		syscall.FILE_ATTRIBUTE_NORMAL,
		0,
	)
}

// Windows 使用 Win32 Job Object 托管子进程树：
// 严格遵循 CREATE_SUSPENDED -> AssignProcessToJobObject -> ResumeThread，
// 防止 FFmpeg 或其派生进程在纳入 Job 前逃逸；取消或关闭句柄时整棵进程树立即终止。
func (c settings) runToolProcess(ctx context.Context, directory, program string, stdout io.Writer, args ...string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	job, err := createKillOnCloseJob()
	if err != nil {
		return err
	}
	defer syscall.CloseHandle(job)

	var sa syscall.SecurityAttributes
	sa.Length = uint32(unsafe.Sizeof(sa))
	sa.InheritHandle = 1

	var outRead, outWrite syscall.Handle
	if err := syscall.CreatePipe(&outRead, &outWrite, &sa, 0); err != nil {
		return err
	}
	// 父进程读端不可被子进程继承，避免子进程持有多余句柄导致 EOF 挂起。
	if err := syscall.SetHandleInformation(outRead, syscall.HANDLE_FLAG_INHERIT, 0); err != nil {
		_ = syscall.CloseHandle(outRead)
		_ = syscall.CloseHandle(outWrite)
		return err
	}
	nulHandle, err := openInheritableNul()
	if err != nil {
		_ = syscall.CloseHandle(outRead)
		_ = syscall.CloseHandle(outWrite)
		return err
	}

	appPtr, err := syscall.UTF16PtrFromString(program)
	if err != nil {
		_ = syscall.CloseHandle(nulHandle)
		_ = syscall.CloseHandle(outRead)
		_ = syscall.CloseHandle(outWrite)
		return err
	}
	cmdLinePtr, err := syscall.UTF16PtrFromString(buildWindowsCommandLine(program, args))
	if err != nil {
		_ = syscall.CloseHandle(nulHandle)
		_ = syscall.CloseHandle(outRead)
		_ = syscall.CloseHandle(outWrite)
		return err
	}
	var dirPtr *uint16
	if directory != "" {
		dirPtr, err = syscall.UTF16PtrFromString(directory)
		if err != nil {
			_ = syscall.CloseHandle(nulHandle)
			_ = syscall.CloseHandle(outRead)
			_ = syscall.CloseHandle(outWrite)
			return err
		}
	}
	envBlock := buildWindowsEnvBlock(directory)

	var si syscall.StartupInfo
	si.Cb = uint32(unsafe.Sizeof(si))
	si.Flags = syscall.STARTF_USESTDHANDLES
	si.StdInput = nulHandle
	si.StdOutput = outWrite
	si.StdErr = nulHandle

	var pi syscall.ProcessInformation
	flags := uint32(winCreateSuspended | winBelowNormalPriorityClass | winCreateNoWindow | winCreateUnicodeEnvironment)
	err = syscall.CreateProcess(appPtr, cmdLinePtr, nil, nil, true, flags, &envBlock[0], dirPtr, &si, &pi)
	// 创建完成后立即释放父进程侧的写端与 NUL 句柄。
	_ = syscall.CloseHandle(outWrite)
	_ = syscall.CloseHandle(nulHandle)
	if err != nil {
		_ = syscall.CloseHandle(outRead)
		return err
	}
	defer syscall.CloseHandle(pi.Process)

	// 在主线程恢复执行前绑定至 Job Object，彻底消除子进程逃逸窗口。
	ok, _, assignErr := procAssignProcessToJobObject.Call(uintptr(job), uintptr(pi.Process))
	if ok == 0 {
		_ = syscall.TerminateProcess(pi.Process, 1)
		_ = syscall.CloseHandle(pi.Thread)
		_ = syscall.CloseHandle(outRead)
		return assignErr
	}
	res, _, resumeErr := procResumeThread.Call(uintptr(pi.Thread))
	_ = syscall.CloseHandle(pi.Thread)
	if res == ^uintptr(0) {
		_, _, _ = procTerminateJobObject.Call(uintptr(job), 1)
		_ = syscall.CloseHandle(outRead)
		return resumeErr
	}

	readerFile := os.NewFile(uintptr(outRead), "tool-stdout")
	copyDone := make(chan error, 1)
	go func() {
		_, copyErr := io.Copy(stdout, readerFile)
		_ = readerFile.Close()
		copyDone <- copyErr
	}()

	waitDone := make(chan struct{})
	watchDone := make(chan struct{})
	go func() {
		defer close(watchDone)
		select {
		case <-ctx.Done():
			_, _, _ = procTerminateJobObject.Call(uintptr(job), 1)
		case <-waitDone:
		}
	}()

	_, waitErr := syscall.WaitForSingleObject(pi.Process, syscall.INFINITE)
	close(waitDone)
	<-watchDone
	copyErr := <-copyDone

	if ctx.Err() != nil {
		return ctx.Err()
	}
	if waitErr != nil {
		return waitErr
	}
	var exitCode uint32
	if err := syscall.GetExitCodeProcess(pi.Process, &exitCode); err != nil {
		return err
	}
	if exitCode != 0 {
		return errors.New("tool_exit_nonzero")
	}
	return copyErr
}
