package main

import (
	"math"
	"slices"
	"strings"
)

type timeRange struct {
	Low  int64 `json:"low"`
	High int64 `json:"high"`
}

// Include download, verification, upload and readback. Delays waiting for
// other tasks and user decisions are unbounded and displayed separately.
func workingMillis(a activity) int64 {
	var ms int64
	for name, value := range a.Spent {
		if !strings.HasPrefix(name, "wait_") && value > 0 {
			ms += value
		}
	}
	return ms
}
func estimate(history []activity, current activity) *timeRange {
	if current.Source <= 0 || strings.HasPrefix(current.Phase, "wait_") {
		return nil
	}
	var seconds []float64
	for _, a := range history {
		if a.Kind != current.Kind || a.Source <= 0 || isAttentionState(a.State) || a.Ended == 0 || a.State == "yielded" || a.Reviewed > 0 {
			continue
		}
		if current.Kind == "encoding" && !a.Readback {
			continue
		}
		if (a.Profile == nil) != (current.Profile == nil) || a.Profile != nil && *a.Profile != *current.Profile {
			continue
		}
		if current.Execution.Backend != "" && current.Execution.Backend != a.Execution.Backend {
			continue
		}
		scale := float64(current.Source) / float64(a.Source)
		if scale < 0.25 || scale > 4 || a.Reused > 0 && current.Reused == 0 {
			continue
		}
		ms := workingMillis(a)
		if current.Reused >= current.Source {
			ms -= a.Spent["source"]
		}
		if ms <= 0 {
			continue
		}
		remaining := float64(ms)*scale - float64(workingMillis(current))
		if current.Total > 0 && current.Done > 0 && a.Spent[current.Phase] > 0 {
			// Correct this stage using the throughput of the current attempt.
			spent := float64(current.Spent[current.Phase])
			if spent >= 1000 {
				remaining += spent*float64(current.Total)/float64(current.Done) - float64(a.Spent[current.Phase])*scale
			}
		}
		if remaining > 0 && remaining < 365*86400000 {
			seconds = append(seconds, remaining/1000)
		}
		if len(seconds) == 8 {
			break
		}
	}
	if len(seconds) == 0 {
		return nil
	}
	slices.Sort(seconds)
	return &timeRange{max(1, int64(seconds[len(seconds)/4]*0.8)), max(1, int64(math.Ceil(seconds[len(seconds)*3/4]*1.25)))}
}
