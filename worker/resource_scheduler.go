package main

import (
	"context"
	"os"
	"strconv"
	"strings"
	"time"
)

type sharedScheduler struct {
	client   *resourceClient
	cpu      chan struct{}
	gpu      chan struct{}
	transfer chan struct{}
	cpuGroup *os.File
	gpuGroup *os.File
}

func newSharedScheduler(c settings, key string) (*sharedScheduler, error) {
	cpuGroup, gpuGroup, err := openResourceGroups()
	if err != nil {
		return nil, err
	}
	return &sharedScheduler{
		client: newResourceClient(c.Shared.CoordinatorURL, key),
		cpu:    make(chan struct{}, 1), gpu: make(chan struct{}, 1), transfer: make(chan struct{}, 1),
		cpuGroup: cpuGroup, gpuGroup: gpuGroup,
	}, nil
}

func (s *sharedScheduler) close() {
	if s.client != nil {
		s.client.http.CloseIdleConnections()
	}
	s.cpuGroup.Close()
	s.gpuGroup.Close()
}

func takeSlot(ctx context.Context, slot chan struct{}) (func(), error) {
	select {
	case <-ctx.Done():
		return nil, context.Cause(ctx)
	case slot <- struct{}{}:
		if err := context.Cause(ctx); err != nil {
			<-slot
			return nil, err
		}
		return func() { <-slot }, nil
	}
}

func (w *workArea) transferSlot(ctx context.Context) (func(), error) {
	if w.dualNVENC() {
		return takeSlot(ctx, w.owner().slots.transferGate())
	}
	if w.shared == nil {
		return func() {}, nil
	}
	return takeSlot(ctx, w.shared.transfer)
}

func (w *workArea) cpuTools(ctx context.Context) (settings, func(), error) {
	c := w.c
	if w.dualNVENC() {
		// Independent source / output verification, with a shared CPU limit.
		c.Threads /= 2
		local := *c.local
		local.EncodeThreads /= 2
		c.local = &local
	}
	if w.shared == nil {
		return c, func() {}, nil
	}
	stage(ctx, "wait_cpu")
	c.toolGroup = w.shared.cpuGroup
	for {
		release, err := takeSlot(ctx, w.shared.cpu)
		if err != nil {
			return c, nil, err
		}
		var state cpuQueueStatus
		var known bool
		choice := "auto"
		if c.local != nil {
			choice = c.local.NUMA
		}
		if c.local == nil || c.local.Coordinate {
			state, known = w.shared.client.cpuStatus(ctx)
		}
		switch {
		case !known && choice == "auto":
			c.CPUList = lessLoadedNUMA(ctx, c.Shared.NUMA0, c.Shared.NUMA1)
		case choice != "0" && !state.NUMA1Busy:
			c.CPUList = c.Shared.NUMA1
		case choice != "1" && !state.NUMA0Busy:
			c.CPUList = c.Shared.NUMA0
		default:
			stage(ctx, "wait_yunlong")
			release()
			if err := pause(ctx, 5*time.Second); err != nil {
				return c, nil, err
			}
			continue
		}
		if err := context.Cause(ctx); err != nil {
			release()
			return c, nil, err
		}
		return c, release, nil
	}
}

func lessLoadedNUMA(ctx context.Context, node0, node1 string) string {
	set0, _ := cpuSet(node0)
	set1, _ := cpuSet(node1)
	before := cpuUse(set0, set1)
	if pause(ctx, 100*time.Millisecond) != nil {
		return node1
	}
	after := cpuUse(set0, set1)
	ratio := func(node int) float64 {
		total := after[node][1] - before[node][1]
		if total <= 0 {
			return 1
		}
		return float64(after[node][0]-before[node][0]) / float64(total)
	}
	if ratio(0) < ratio(1) {
		return node0
	}
	return node1
}

func cpuUse(node0, node1 map[int]bool) [2][2]int64 {
	var use [2][2]int64
	data, err := os.ReadFile("/proc/stat")
	if err != nil {
		return use
	}
	for _, line := range strings.Split(string(data), "\n") {
		fields := strings.Fields(line)
		if len(fields) < 9 || !strings.HasPrefix(fields[0], "cpu") {
			continue
		}
		cpu, err := strconv.Atoi(strings.TrimPrefix(fields[0], "cpu"))
		if err != nil {
			continue
		}
		var node int
		switch {
		case node0[cpu]:
		case node1[cpu]:
			node = 1
		default:
			continue
		}
		for i, raw := range fields[1:9] {
			value, _ := strconv.ParseInt(raw, 10, 64)
			use[node][1] += value
			if i != 3 && i != 4 {
				use[node][0] += value
			}
		}
	}
	return use
}
