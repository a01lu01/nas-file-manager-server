//go:build windows

package main

import (
	"context"
	"errors"
	"io"
	"os"
	"runtime"
	"strings"
	"syscall"
	"unicode/utf16"
	"unsafe"
)

var (
	kernel32DLL                  = syscall.NewLazyDLL("kernel32.dll")
	procInitAttrs                = kernel32DLL.NewProc("InitializeProcThreadAttributeList")
	procUpdateAttr               = kernel32DLL.NewProc("UpdateProcThreadAttribute")
	procDeleteAttrs              = kernel32DLL.NewProc("DeleteProcThreadAttributeList")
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

// Only NUL and this invocation's output writer may cross into the child.
// Inheriting every open pipe makes EOF depend on unrelated tools.
func startTool(directory, program string, args []string, pi *syscall.ProcessInformation) (*os.File, error) {
	const (
		handleList          = 0x00020002
		extendedStartupInfo = 0x00080000
	)
	var size uintptr
	_, _, err := procInitAttrs.Call(0, 1, 0, uintptr(unsafe.Pointer(&size)))
	if size == 0 || size > 1<<20 {
		return nil, err
	}
	attrs := make([]uintptr, (size+unsafe.Sizeof(uintptr(0))-1)/unsafe.Sizeof(uintptr(0)))
	if ok, _, e := procInitAttrs.Call(uintptr(unsafe.Pointer(&attrs[0])), 1, 0, uintptr(unsafe.Pointer(&size))); ok == 0 {
		return nil, e
	}
	var inherited [2]syscall.Handle
	defer func() {
		procDeleteAttrs.Call(uintptr(unsafe.Pointer(&attrs[0])))
		runtime.KeepAlive(&inherited)
	}()

	app, err := syscall.UTF16PtrFromString(program)
	if err != nil {
		return nil, err
	}
	line, err := syscall.UTF16PtrFromString(buildWindowsCommandLine(program, args))
	if err != nil {
		return nil, err
	}
	var dir *uint16
	if directory != "" {
		dir, err = syscall.UTF16PtrFromString(directory)
		if err != nil {
			return nil, err
		}
	}
	nul, err := openInheritableNul()
	if err != nil {
		return nil, err
	}
	defer syscall.CloseHandle(nul)
	var r, w syscall.Handle
	var sa syscall.SecurityAttributes
	sa.Length = uint32(unsafe.Sizeof(sa))
	sa.InheritHandle = 1
	if err := syscall.CreatePipe(&r, &w, &sa, 0); err != nil {
		return nil, err
	}
	defer syscall.CloseHandle(w)
	if err := syscall.SetHandleInformation(r, syscall.HANDLE_FLAG_INHERIT, 0); err != nil {
		_ = syscall.CloseHandle(r)
		return nil, err
	}
	inherited = [2]syscall.Handle{nul, w}
	if ok, _, e := procUpdateAttr.Call(uintptr(unsafe.Pointer(&attrs[0])), 0, handleList, uintptr(unsafe.Pointer(&inherited[0])), unsafe.Sizeof(inherited), 0, 0); ok == 0 {
		_ = syscall.CloseHandle(r)
		return nil, e
	}
	var si struct {
		syscall.StartupInfo
		attributes *uintptr
	}
	si.Cb = uint32(unsafe.Sizeof(si))
	si.Flags = syscall.STARTF_USESTDHANDLES
	si.StdInput, si.StdOutput, si.StdErr = nul, w, nul
	si.attributes = &attrs[0]
	flags := uint32(winCreateSuspended | winBelowNormalPriorityClass | winCreateNoWindow | winCreateUnicodeEnvironment | extendedStartupInfo)
	env := buildWindowsEnvBlock(directory)
	err = syscall.CreateProcess(app, line, nil, nil, true, flags, &env[0], dir, &si.StartupInfo, pi)
	if err != nil {
		_ = syscall.CloseHandle(r)
		return nil, err
	}
	return os.NewFile(uintptr(r), "tool-stdout"), nil
}

func resumeFailed(result uintptr) bool { return uint32(result) == ^uint32(0) }

// Start suspended, attach the job before resuming, then close the job
// before waiting for pipe EOF. A helper can outlive its immediate parent.
func (c settings) runToolProcess(ctx context.Context, directory, program string, stdout io.Writer, args ...string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	job, err := createKillOnCloseJob()
	if err != nil {
		return err
	}
	defer func() {
		if job != 0 {
			_ = syscall.CloseHandle(job)
		}
	}()
	var pi syscall.ProcessInformation
	reader, err := startTool(directory, program, args, &pi)
	if err != nil {
		return err
	}
	defer reader.Close()
	defer syscall.CloseHandle(pi.Process)
	ok, _, assignErr := procAssignProcessToJobObject.Call(uintptr(job), uintptr(pi.Process))
	if ok == 0 {
		_ = syscall.TerminateProcess(pi.Process, 1)
		_ = syscall.CloseHandle(pi.Thread)
		return assignErr
	}
	res, _, resumeErr := procResumeThread.Call(uintptr(pi.Thread))
	_ = syscall.CloseHandle(pi.Thread)
	if resumeFailed(res) {
		return resumeErr
	}

	copyDone := make(chan error, 1)
	go func() {
		_, err := io.Copy(stdout, reader)
		copyDone <- err
	}()
	stop := make(chan struct{})
	watchDone := make(chan struct{})
	go func() {
		defer close(watchDone)
		select {
		case <-ctx.Done():
			_, _, _ = procTerminateJobObject.Call(uintptr(job), 1)
		case <-stop:
		}
	}()
	status, waitErr := syscall.WaitForSingleObject(pi.Process, syscall.INFINITE)
	close(stop)
	<-watchDone
	_ = syscall.CloseHandle(job)
	job = 0
	copyErr := <-copyDone
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if waitErr != nil {
		return waitErr
	}
	if status != syscall.WAIT_OBJECT_0 {
		return errors.New("tool_wait_failed")
	}
	var code uint32
	if err := syscall.GetExitCodeProcess(pi.Process, &code); err != nil {
		return err
	}
	if code != 0 {
		return errors.New("tool_exit_nonzero")
	}
	return copyErr
}
