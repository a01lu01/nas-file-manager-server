//go:build windows

package main

import (
	"context"
	"math"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode"
	"unicode/utf8"
	"unsafe"
)

// Windows NVML is supplied by the driver. Load it only from the Windows
// system directory or NVIDIA's legacy driver location, never the work area.
func loadNVML() *syscall.DLL {
	const system32 = 0x800
	const libraryDir = 0x100
	load := kernel32DLL.NewProc("LoadLibraryExW")
	try := func(path string, flags uintptr) *syscall.DLL {
		name, err := syscall.UTF16PtrFromString(path)
		if err != nil {
			return nil
		}
		h, _, _ := load.Call(uintptr(unsafe.Pointer(name)), 0, flags)
		if h == 0 {
			return nil
		}
		return &syscall.DLL{Name: path, Handle: syscall.Handle(h)}
	}
	if dll := try("nvml.dll", system32); dll != nil {
		return dll
	}
	if root := os.Getenv("ProgramFiles"); filepath.IsAbs(root) && len(filepath.VolumeName(root)) == 2 {
		return try(filepath.Join(root, "NVIDIA Corporation", "NVSMI", "nvml.dll"), system32|libraryDir)
	}
	return nil
}

type nvmlSession struct {
	dll                                                             *syscall.DLL
	shutdown, count, byIndex, name, memory, usage, encoder, decoder *syscall.Proc
}

func startNVML() adapterReader { return bindNVML(loadNVML()) }

func bindNVML(dll *syscall.DLL) adapterReader {
	if dll == nil {
		return nil
	}
	find := func(symbol string) *syscall.Proc { p, _ := dll.FindProc(symbol); return p }
	v := &nvmlSession{
		dll: dll, shutdown: find("nvmlShutdown"), count: find("nvmlDeviceGetCount_v2"),
		byIndex: find("nvmlDeviceGetHandleByIndex_v2"), name: find("nvmlDeviceGetName"),
		memory: find("nvmlDeviceGetMemoryInfo"), usage: find("nvmlDeviceGetUtilizationRates"),
		encoder: find("nvmlDeviceGetEncoderUtilization"), decoder: find("nvmlDeviceGetDecoderUtilization"),
	}
	init := find("nvmlInit_v2")
	if init == nil || v.shutdown == nil || v.count == nil || v.byIndex == nil || v.name == nil {
		_ = dll.Release()
		return nil
	}
	if ret, _, _ := init.Call(); uint32(ret) != 0 {
		_ = dll.Release()
		return nil
	}
	return v
}

func (v *nvmlSession) close() {
	_, _, _ = v.shutdown.Call()
	_ = v.dll.Release()
}

func nvPercent(raw uint32) *int {
	if raw > 100 {
		return nil
	}
	n := int(raw)
	return &n
}

func nvCodecUsage(proc *syscall.Proc, device uintptr) *int {
	if proc == nil {
		return nil
	}
	var load, period uint32
	if ret, _, _ := proc.Call(device, uintptr(unsafe.Pointer(&load)), uintptr(unsafe.Pointer(&period))); uint32(ret) != 0 {
		return nil
	}
	return nvPercent(load)
}

func (v *nvmlSession) sample(ctx context.Context) []adapterSample {
	var count uint32
	if ret, _, _ := v.count.Call(uintptr(unsafe.Pointer(&count))); uint32(ret) != 0 || count > 64 {
		return nil
	}
	var cards []adapterSample
	for i := uint32(0); i < count && ctx.Err() == nil; i++ {
		var device uintptr
		if ret, _, _ := v.byIndex.Call(uintptr(i), uintptr(unsafe.Pointer(&device))); uint32(ret) != 0 || device == 0 {
			continue
		}
		var raw [128]byte
		if ret, _, _ := v.name.Call(device, uintptr(unsafe.Pointer(&raw[0])), uintptr(len(raw))); uint32(ret) != 0 {
			continue
		}
		name, _, _ := strings.Cut(string(raw[:]), "\x00")
		name = strings.TrimSpace(name)
		if name == "" || !utf8.ValidString(name) || strings.IndexFunc(name, unicode.IsControl) >= 0 {
			continue
		}
		card := adapterSample{Index: int(i), Name: name}
		if v.memory != nil {
			// nvmlMemory_t (unversioned), all members are bytes. WDDM can
			// return NVML_VALUE_NOT_AVAILABLE; never treat that as free VRAM.
			var mem struct{ Total, Free, Used uint64 }
			if ret, _, _ := v.memory.Call(device, uintptr(unsafe.Pointer(&mem))); uint32(ret) == 0 && mem.Total > 0 && mem.Total <= math.MaxInt64 && mem.Used <= mem.Total {
				total, used := int64(mem.Total), int64(mem.Used)
				card.Total, card.Used = &total, &used
			}
		}
		if v.usage != nil {
			var util struct{ GPU, Memory uint32 }
			if ret, _, _ := v.usage.Call(device, uintptr(unsafe.Pointer(&util))); uint32(ret) == 0 {
				card.Load = nvPercent(util.GPU)
			}
		}
		card.Encode, card.Decode = nvCodecUsage(v.encoder, device), nvCodecUsage(v.decoder, device)
		cards = append(cards, card)
	}
	return cards
}

type adapterReader interface {
	sample(context.Context) []adapterSample
	close()
}

type driverQuery struct {
	ctx   context.Context
	reply chan []adapterSample
}

// Only one native call can be outstanding, even when a driver stalls.
// Callers can abandon it. Never queue an unbounded series of driver calls
// or unload the DLL while a call still owns it.
type adapterMonitor struct {
	open       func() adapterReader
	once       sync.Once
	requests   chan driverQuery
	stop, done chan struct{}
	closeOnce  sync.Once
}

func (m *adapterMonitor) run() {
	defer close(m.done)
	var reader adapterReader
	defer func() {
		if reader != nil {
			reader.close()
		}
	}()
	var retry time.Time
	for {
		select {
		case <-m.stop:
			return
		case req := <-m.requests:
			if req.ctx.Err() != nil {
				continue
			}
			if reader == nil && !time.Now().Before(retry) {
				reader = m.open()
				retry = time.Now().Add(time.Minute)
			}
			var samples []adapterSample
			if reader != nil && req.ctx.Err() == nil {
				samples = reader.sample(req.ctx)
				if len(samples) == 0 && req.ctx.Err() == nil {
					reader.close()
					reader = nil
					retry = time.Now().Add(time.Minute)
				}
			}
			req.reply <- samples
		}
	}
}

func (m *adapterMonitor) read(ctx context.Context) []adapterSample {
	if ctx.Err() != nil {
		return nil
	}
	m.once.Do(func() {
		m.requests = make(chan driverQuery)
		m.stop = make(chan struct{})
		m.done = make(chan struct{})
		go m.run()
	})
	bounded, cancel := context.WithTimeout(ctx, 1200*time.Millisecond)
	defer cancel()
	req := driverQuery{bounded, make(chan []adapterSample, 1)}
	select {
	case <-bounded.Done():
		return nil
	case <-m.done:
		return nil
	case m.requests <- req:
	}
	select {
	case <-bounded.Done():
		return nil
	case rows := <-req.reply:
		if bounded.Err() != nil {
			return nil
		}
		return rows
	}
}

func (m *adapterMonitor) shutdown() {
	m.once.Do(func() { m.done = make(chan struct{}); close(m.done) })
	if m.stop == nil {
		return
	}
	m.closeOnce.Do(func() { close(m.stop) })
	select {
	case <-m.done:
	case <-time.After(500 * time.Millisecond):
	}
}

var windowsAdapters = adapterMonitor{open: startNVML}

func monitorAdapters(ctx context.Context) []adapterSample { return windowsAdapters.read(ctx) }
func shutdownMonitor()                                    { windowsAdapters.shutdown() }
