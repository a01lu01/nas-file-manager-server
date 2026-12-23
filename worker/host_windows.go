//go:build windows

package main

import (
	"syscall"
	"unsafe"
)

type winMemoryStatusEx struct {
	Length               uint32
	MemoryLoad           uint32
	TotalPhys            uint64
	AvailPhys            uint64
	TotalPageFile        uint64
	AvailPageFile        uint64
	TotalVirtual         uint64
	AvailVirtual         uint64
	AvailExtendedVirtual uint64
}

func filetimeToUint64(ft syscall.Filetime) uint64 {
	return (uint64(ft.HighDateTime) << 32) | uint64(ft.LowDateTime)
}

// GetSystemTimes 返回的 kernelTime 已包含 idleTime，因此总时间为 kernel + user。
func hostCPUTimes() (uint64, uint64, bool) {
	var idle, kernel, user syscall.Filetime
	r1, _, _ := procGetSystemTimes.Call(
		uintptr(unsafe.Pointer(&idle)),
		uintptr(unsafe.Pointer(&kernel)),
		uintptr(unsafe.Pointer(&user)),
	)
	if r1 == 0 {
		return 0, 0, false
	}
	idleTicks := filetimeToUint64(idle)
	totalTicks := filetimeToUint64(kernel) + filetimeToUint64(user)
	return totalTicks, idleTicks, true
}

func hostMemory() (total, available int64) {
	var ms winMemoryStatusEx
	ms.Length = uint32(unsafe.Sizeof(ms))
	r1, _, _ := procGlobalMemoryStatusEx.Call(uintptr(unsafe.Pointer(&ms)))
	if r1 == 0 {
		return 0, -1
	}
	return int64(ms.TotalPhys), int64(ms.AvailPhys)
}

func availableRAM() int64 {
	_, avail := hostMemory()
	return avail
}
