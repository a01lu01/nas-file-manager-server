package main

import (
	"bufio"
	"context"
	"fmt"
	"maps"
	"os"
	"slices"
	"strings"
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

// CPU load is a delta across two snapshots of the same counters.
func (s *sampler) cpuLoad() *float64 {
	f, err := os.Open("/proc/stat")
	if err != nil {
		return nil
	}
	defer f.Close()
	var v [8]uint64
	if n, _ := fmt.Fscanf(f, "cpu %d %d %d %d %d %d %d %d", &v[0], &v[1], &v[2], &v[3], &v[4], &v[5], &v[6], &v[7]); n != 8 {
		return nil
	}
	var total uint64
	for _, value := range v {
		total += value
	}
	return s.cpuDelta(total, v[3]+v[4])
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
	s.stats = hostSample{Limits: localLimits(), SampledAt: now.UnixMilli(), Available: -1, CPU: s.cpuLoad()}
	if f, err := os.Open("/proc/meminfo"); err == nil {
		defer f.Close()
		scan := bufio.NewScanner(f)
		for scan.Scan() {
			line := scan.Text()
			if strings.HasPrefix(line, "MemTotal:") {
				fmt.Sscanf(line, "MemTotal: %d", &s.stats.RAM)
			}
			if strings.HasPrefix(line, "MemAvailable:") {
				var available int64
				if n, _ := fmt.Sscanf(line, "MemAvailable: %d", &available); n == 1 && available >= 0 {
					s.stats.Available = available * 1024
				}
			}
		}
		s.stats.RAM *= 1024
	}
	probe := s.probe
	if probe == nil {
		probe = readAdapters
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

type activitySnapshot struct {
	Now      int64      `json:"now"`
	Node     string     `json:"node"`
	Running  []activity `json:"running"`
	History  []activity `json:"history"`
	Warnings []string   `json:"warnings"`
	Used     int64      `json:"used"`
	LastNAS  int64      `json:"lastNAS"`
}

func (b *activityBoard) snapshot(limit int) activitySnapshot {
	b.mu.Lock()
	defer b.mu.Unlock()
	now := time.Now()
	view := activitySnapshot{Now: now.UnixMilli(), Node: b.node, Running: []activity{}, History: []activity{}, Warnings: []string{}, Used: b.used, LastNAS: b.lastNAS}
	for _, slot := range []string{"active.json", "active-2.json"} {
		if msg := b.problems[slot]; msg != "" && !slices.Contains(view.Warnings, msg) {
			view.Warnings = append(view.Warnings, msg)
		}
		if t := b.running[slot]; t != nil {
			a := t.row
			a.Spent = maps.Clone(a.Spent)
			a.Spent[a.Phase] += max(0, now.Sub(t.since).Milliseconds())
			view.Running = append(view.Running, a)
		}
	}
	if b.diskError {
		view.Warnings = append(view.Warnings, "history_storage")
	}
	for _, row := range b.history {
		if len(view.History) >= limit {
			break
		}
		if !slices.ContainsFunc(view.Running, func(a activity) bool { return row.Key == a.Key }) {
			view.History = append(view.History, row)
		}
	}
	return view
}
