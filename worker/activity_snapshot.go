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

// Only the authenticated node page samples the host. Share one bounded
// driver query across tabs, outside the activity, job and session locks.
func (s *sampler) sample(ctx context.Context) hostSample {
	s.mu.Lock()
	defer s.mu.Unlock()
	if time.Since(s.last) < 3*time.Second {
		return s.stats
	}
	s.last = time.Now()
	s.stats = hostSample{SampledAt: s.last.UnixMilli(), Available: -1}
	if f, err := os.Open("/proc/stat"); err == nil {
		defer f.Close()
		var v [8]uint64
		if n, _ := fmt.Fscanf(f, "cpu %d %d %d %d %d %d %d %d", &v[0], &v[1], &v[2], &v[3], &v[4], &v[5], &v[6], &v[7]); n == 8 {
			var total uint64
			for _, value := range v {
				total += value
			}
			idle := v[3] + v[4]
			if s.total > 0 && total > s.total && idle >= s.idle && idle-s.idle <= total-s.total {
				used := 100 * (1 - float64(idle-s.idle)/float64(total-s.total))
				s.stats.CPU = &used
			}
			s.total, s.idle = total, idle
		}
	}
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
