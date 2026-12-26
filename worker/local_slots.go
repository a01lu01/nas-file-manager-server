package main

import (
	"context"
	"os"
	"sync"
	"sync/atomic"
	"time"
)

// Shared by the immutable settings snapshots, regardless of whether an
// external scheduler is configured. It never stores credentials or leases.
type localSlots struct {
	claimMu      sync.Mutex
	nextClaim    time.Time
	spaceMu      sync.Mutex
	reserved     map[string]int64
	promised     atomic.Int64
	primaryGPU   atomic.Bool
	transferOnce sync.Once
	transfer     chan struct{}
}

func (s *localSlots) transferGate() chan struct{} {
	s.transferOnce.Do(func() { s.transfer = make(chan struct{}, 1) })
	return s.transfer
}

func (w *workArea) dualNVENC() bool {
	p := w.c.local
	if !w.c.dualTrial || !w.directNVENC() || !w.node.managed() || p == nil || !p.enables("encoding") ||
		w.c.Threads < 2 || p.EncodeThreads == 1 || !p.X264 {
		return false
	}
	if d := p.DesktopGPU; d != nil {
		return d.Enabled && (d.Backend == "nvenc" || d.Backend == "auto" && len(w.node.hwBackends) == 1)
	}
	return p.GPU
}

func (w *workArea) parallelSlots() bool { return w.shared != nil || w.dualNVENC() }

func (w *workArea) canAddEncode(cards []adapterSample, ram int64, filter bool) bool {
	if !w.dualNVENC() || !w.owner().slots.primaryGPU.Load() || !w.accepts("encoding") ||
		!filter && w.node.canStart("verification") || ram < w.c.MemoryReserve+2*gibibyte ||
		w.c.local.GPUHours.remaining(time.Now(), time.Minute) <= 0 {
		return false
	}
	if l := localLimits(); l.Remaining != nil && *l.Remaining < w.c.MemoryReserve+2*gibibyte {
		return false
	}
	device, minimum := w.nvDevice()
	return hasVRAM(cards, device, minimum+2048)
}

func (w *workArea) nvDevice() (int, int) {
	if d := w.c.local.DesktopGPU; d != nil {
		return d.Device, d.MinVRAMMiB
	}
	return w.c.local.Device, w.c.local.GPUFree
}

// A disabled trial can still have a durable second attempt from a restart.
// Drain it in the ordinary worker, before polling for a fresh lease.
func (w *workArea) serialCheckpoint() string {
	if _, err := w.root.Lstat("active-2.json"); !os.IsNotExist(err) {
		return "active-2.json"
	}
	return "active.json"
}

type primaryTrial struct{}
type additionalSlot struct{}

func secondEncode(ctx context.Context) bool { return ctx.Value(additionalSlot{}) == true }
