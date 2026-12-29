//go:build windows

package main

import (
	"slices"
	"strings"
	"syscall"
	"unsafe"
)

var enumDisplayDevices = syscall.NewLazyDLL("user32.dll").NewProc("EnumDisplayDevicesW")

// EnumDisplayDevicesW reads the PCI vendor without opening a video session.
// NVIDIA also supports headless adapters through nvidia-smi.
func displayEncoders() []string {
	enum := enumDisplayDevices
	if enum.Find() != nil {
		return nil
	}
	type displayDevice struct {
		Size        uint32
		Name        [32]uint16
		Description [128]uint16
		Flags       uint32
		ID, Key     [128]uint16
	}
	var out []string
	for i := uintptr(0); i < 64; i++ {
		var d displayDevice
		d.Size = uint32(unsafe.Sizeof(d))
		ok, _, _ := enum.Call(0, i, uintptr(unsafe.Pointer(&d)), 0)
		if ok == 0 {
			break
		}
		id := strings.ToUpper(syscall.UTF16ToString(d.ID[:]))
		var backend string
		switch {
		case strings.Contains(id, "VEN_8086"):
			backend = "qsv"
		case strings.Contains(id, "VEN_1002"):
			backend = "amf"
		case strings.Contains(id, "VEN_10DE"):
			backend = "nvenc"
		default:
			continue
		}
		if !slices.Contains(out, "h264_"+backend) {
			out = append(out, "h264_"+backend, "hevc_"+backend)
		}
	}
	return out
}
