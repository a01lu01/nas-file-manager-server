package main

import (
	"math"
	"path/filepath"
	"time"
)

const (
	numa0Default = "0-17,40-57"
	numa1Default = "20-37,60-77"
	gpuMaxHold   = 900

	// Match the default software encoding budget of the shared CPU stage.
	sharedEncodeThreadDefault = 18
)

type resourceSettings struct {
	device         int
	CoordinatorURL string     `json:"coordinator_url,omitempty"`
	NUMA0          string     `json:"numa0_cpus,omitempty"`
	NUMA1          string     `json:"numa1_cpus,omitempty"`
	GPUFFmpeg      string     `json:"gpu_ffmpeg,omitempty"`
	GPUPreset      string     `json:"gpu_preset,omitempty"`
	GPUCQ          *float64   `json:"gpu_cq,omitempty"`
	GPUHold        int        `json:"gpu_hold_seconds,omitempty"`
	GPUFreeMiB     int        `json:"gpu_min_free_mib,omitempty"`
	Window         *gpuWindow `json:"gpu_window,omitempty"`
}

type gpuWindow struct {
	Start    string `json:"start"`
	End      string `json:"end"`
	Timezone string `json:"timezone,omitempty"`
	startMin int
	endMin   int
	location *time.Location
}

func (r *resourceSettings) configure(c *settings) error {
	if r.NUMA0 == "" {
		r.NUMA0 = numa0Default
	}
	if r.NUMA1 == "" {
		r.NUMA1 = numa1Default
	}
	if c.CPUList == "" {
		c.CPUList = r.NUMA1
	}
	if c.Threads == 0 {
		c.Threads = 36
	}
	lower, lOK := cpuSet(r.NUMA0)
	upper, uOK := cpuSet(r.NUMA1)
	cpus, ok := cpuCount(c.CPUList)
	if !lOK || !uOK || !ok || len(lower) < cpus || len(upper) < cpus {
		return fault("shared_resources_invalid")
	}
	for cpu := range lower {
		if upper[cpu] {
			return fault("shared_resources_invalid")
		}
	}
	if r.GPUHold == 0 {
		r.GPUHold = gpuMaxHold
	}
	if r.GPUPreset == "" {
		r.GPUPreset = "p5"
	}
	if len(r.GPUPreset) != 2 || r.GPUPreset[0] != 'p' || r.GPUPreset[1] < '1' || r.GPUPreset[1] > '7' {
		return fault("shared_resources_invalid")
	}
	if r.GPUHold < 1 || r.GPUHold > gpuMaxHold || r.GPUFreeMiB < 0 || r.GPUFreeMiB > 8192 {
		return fault("shared_resources_invalid")
	}
	if r.GPUFFmpeg != "" && (!filepath.IsAbs(r.GPUFFmpeg) || r.GPUCQ == nil ||
		*r.GPUCQ < 1 || *r.GPUCQ > 51 || math.IsNaN(*r.GPUCQ) || math.IsInf(*r.GPUCQ, 0)) {
		return fault("shared_resources_invalid")
	}
	return prepareWindow(r.Window)
}

func prepareWindow(window *gpuWindow) error {
	if window != nil {
		start, startErr := time.Parse("15:04", window.Start)
		end, endErr := time.Parse("15:04", window.End)
		timezone := window.Timezone
		if timezone == "" {
			timezone = "Asia/Shanghai"
		}
		location, zoneErr := time.LoadLocation(timezone)
		if startErr != nil || endErr != nil || zoneErr != nil || start.Equal(end) {
			return fault("shared_resources_invalid")
		}
		window.startMin = start.Hour()*60 + start.Minute()
		window.endMin = end.Hour()*60 + end.Minute()
		window.location = location
	}
	return nil
}

func (r resourceSettings) holdBudget(now time.Time) time.Duration {
	return r.Window.remaining(now, time.Duration(r.GPUHold)*time.Second)
}

func (window *gpuWindow) remaining(now time.Time, budget time.Duration) time.Duration {
	if window == nil {
		return budget
	}
	now = now.In(window.location)
	minute := now.Hour()*60 + now.Minute()
	endDay := now.Day()
	switch {
	case window.startMin < window.endMin:
		if minute < window.startMin || minute >= window.endMin {
			return 0
		}
	case minute >= window.startMin:
		endDay++
	case minute >= window.endMin:
		return 0
	}
	close := time.Date(now.Year(), now.Month(), endDay, window.endMin/60, window.endMin%60, 0, 0, now.Location())
	return min(budget, close.Sub(now))
}
