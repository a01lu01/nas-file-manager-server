package main

import (
	"context"
	"maps"
	"slices"
	"sync"
	"time"
)

type hostSample struct {
	Limits    processLimits   `json:"limits"`
	SampledAt int64           `json:"sampledAt"`
	Adapters  []adapterSample `json:"adapters,omitempty"`
	CPU       *float64        `json:"cpu"`
	RAM       int64           `json:"ram"`
	Available int64           `json:"available"`
}
type sampler struct {
	mu          sync.Mutex
	last        time.Time
	total, idle uint64
	stats       hostSample
	probe       func(context.Context) []adapterSample
}

type hostCPUInjection struct {
	mu        sync.Mutex
	total     uint64
	idle      uint64
	updatedAt time.Time
}

var injectedHostCPU hostCPUInjection

const injectedHostCPUTTL = 15 * time.Second

// setInjectedHostCPU 接收桌面宿主（如 macOS Rust Mach host_statistics）低开销采集的主机 CPU 累计时钟。
func setInjectedHostCPU(total, idle uint64, at time.Time) {
	if total == 0 || idle > total {
		return
	}
	injectedHostCPU.mu.Lock()
	injectedHostCPU.total = total
	injectedHostCPU.idle = idle
	injectedHostCPU.updatedAt = at
	injectedHostCPU.mu.Unlock()
}

func readInjectedHostCPU(now time.Time) (uint64, uint64, bool) {
	injectedHostCPU.mu.Lock()
	defer injectedHostCPU.mu.Unlock()
	if injectedHostCPU.total == 0 || injectedHostCPU.updatedAt.IsZero() || now.Sub(injectedHostCPU.updatedAt) > injectedHostCPUTTL {
		return 0, 0, false
	}
	return injectedHostCPU.total, injectedHostCPU.idle, true
}

// CPU load is a delta across two snapshots of the same counters.
func (s *sampler) cpuLoad() *float64 {
	total, idle, ok := hostCPUTimes()
	if !ok {
		total, idle, ok = readInjectedHostCPU(time.Now())
	}
	if !ok {
		return nil
	}
	return s.cpuDelta(total, idle)
}

func (s *sampler) cpuDelta(total, idle uint64) *float64 {
	lastTotal, lastIdle := s.total, s.idle
	s.total, s.idle = total, idle
	if lastTotal == 0 || total <= lastTotal || idle < lastIdle || idle-lastIdle > total-lastTotal {
		return nil
	}
	used := 100 * (1 - float64(idle-lastIdle)/float64(total-lastTotal))
	return &used
}

// The authenticated node page and opted-in heartbeat share one bounded
// driver query across tabs, outside the activity, job and session locks.
func (s *sampler) sample(ctx context.Context) hostSample {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now()
	age := now.Sub(s.last)
	if age < 3*time.Second {
		return s.stats
	}
	// A long gap between visits must not turn the first reading into a
	// several-hour average. Use a short baseline overlapping the GPU query.
	if age > 15*time.Second {
		s.total, s.idle = 0, 0
	}
	ram, avail := hostMemory()
	s.stats = hostSample{Limits: localLimits(), SampledAt: now.UnixMilli(), RAM: ram, Available: avail, CPU: s.cpuLoad()}
	probe := s.probe
	if probe == nil {
		probe = monitorAdapters
	}
	bounded, cancel := context.WithTimeout(ctx, 1200*time.Millisecond)
	defer cancel()
	s.stats.Adapters = probe(bounded)
	if s.stats.CPU == nil && s.total > 0 && ctx.Err() == nil {
		if wait := 200*time.Millisecond - time.Since(now); wait > 0 {
			select {
			case <-time.After(wait):
			case <-ctx.Done():
			}
		}
		if ctx.Err() == nil {
			s.stats.CPU = s.cpuLoad()
		}
	}
	// Don't reuse an interrupted tab's partial snapshot in a new request.
	if ctx.Err() == nil {
		s.last = now
	} else {
		s.last = time.Time{}
	}
	return s.stats
}

type activitySummary struct {
	Total     int `json:"total"`
	Running   int `json:"running"`
	Attention int `json:"attention"`
	Completed int `json:"completed"`
}

func isAttentionState(state string) bool {
	switch state {
	case "failed", "input_failed", "expired", "needs_review", "interrupted", "local":
		return true
	default:
		return false
	}
}

type activitySnapshot struct {
	SecondWait string           `json:"secondWait,omitempty"`
	Now        int64            `json:"now"`
	Node       string           `json:"node"`
	Running    []activity       `json:"running"`
	History    []activity       `json:"history"`
	Summary    *activitySummary `json:"summary,omitempty"`
	Warnings   []string         `json:"warnings"`
	Used       int64            `json:"used"`
	LastNAS    int64            `json:"lastNAS"`
}

func (b *activityBoard) snapshot(limit int) activitySnapshot {
	b.mu.Lock()
	defer b.mu.Unlock()
	now := time.Now()
	summary := &activitySummary{}
	view := activitySnapshot{Now: now.UnixMilli(), Node: b.node, Running: []activity{}, History: []activity{}, Summary: summary, Warnings: []string{}, Used: b.used, LastNAS: b.lastNAS}
	for _, slot := range []string{"active.json", "active-2.json"} {
		if msg := b.problems[slot]; msg != "" && !slices.Contains(view.Warnings, msg) {
			view.Warnings = append(view.Warnings, msg)
		}
		if t := b.running[slot]; t != nil {
			a := t.row
			a.Spent = maps.Clone(a.Spent)
			a.Spent[a.Phase] += max(0, now.Sub(t.since).Milliseconds())
			a.ETA = estimate(b.history, a)
			view.Running = append(view.Running, a)
			summary.Running++
		}
	}
	if b.diskError {
		view.Warnings = append(view.Warnings, "history_storage")
	}
	for _, row := range b.history {
		if slices.ContainsFunc(view.Running, func(a activity) bool { return row.Key == a.Key }) {
			continue
		}
		switch {
		case row.State == "running":
			summary.Running++
		case row.Reviewed == 0 && isAttentionState(row.State):
			summary.Attention++
		default:
			summary.Completed++
		}
		if len(view.History) < limit {
			row.Protected = b.protected[row.Key]
			view.History = append(view.History, row)
		}
	}
	if len(view.Running) < 2 {
		view.SecondWait = b.secondWait
	}
	summary.Total = summary.Running + summary.Attention + summary.Completed
	return view
}
