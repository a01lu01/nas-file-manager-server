package main

import (
	"bufio"
	"io"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

// Host samples remain host samples. A process may be limited by a CPU set,
// by a cgroup quota, or by both. A nil value means no usable counter.
type processLimits struct {
	CPUs      string `json:"cpus,omitempty"`
	MilliCPU  *int64 `json:"milliCpu,omitempty"`
	Memory    *int64 `json:"memoryBytes,omitempty"`
	Remaining *int64 `json:"remainingBytes,omitempty"`
}

func kernelText(path string) string {
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, 65537))
	if err != nil || len(b) > 65536 {
		return ""
	}
	return strings.TrimSpace(string(b))
}

func readLimits(proc, root string) processLimits {
	var limits processLimits
	for line := range strings.SplitSeq(kernelText(filepath.Join(proc, "status")), "\n") {
		if list, ok := strings.CutPrefix(line, "Cpus_allowed_list:"); ok {
			list = strings.TrimSpace(list)
			if _, ok := cpuSet(list); ok {
				limits.CPUs = list
			}
		}
	}
	// Walk only the visible unified hierarchy. In a private cgroup namespace
	// the container limit normally lives at "/" itself.
	for line := range strings.SplitSeq(kernelText(filepath.Join(proc, "cgroup")), "\n") {
		scope, ok := strings.CutPrefix(line, "0::")
		if !ok || !strings.HasPrefix(scope, "/") || path.Clean(scope) != scope {
			continue
		}
		for dir := filepath.Join(root, filepath.FromSlash(scope)); ; dir = filepath.Dir(dir) {
			f := strings.Fields(kernelText(filepath.Join(dir, "cpu.max")))
			if len(f) == 2 {
				quota, e1 := strconv.ParseInt(f[0], 10, 48)
				period, e2 := strconv.ParseInt(f[1], 10, 48)
				if e1 == nil && e2 == nil && quota > 0 && period > 0 {
					m := max(1, quota*1000/period)
					if limits.MilliCPU == nil || m < *limits.MilliCPU {
						limits.MilliCPU = &m
					}
				}
			}
			limit, err := strconv.ParseInt(kernelText(filepath.Join(dir, "memory.max")), 10, 64)
			if err == nil && limit > 0 {
				if limits.Memory == nil || limit < *limits.Memory {
					limits.Memory = &limit
				}
				used, err := strconv.ParseInt(kernelText(filepath.Join(dir, "memory.current")), 10, 64)
				if err == nil && used >= 0 {
					// File pages are reclaimable. Keep the raw memory.current headroom conservative.
					remaining := max(0, limit-used)
					if limits.Remaining == nil || remaining < *limits.Remaining {
						limits.Remaining = &remaining
					}
				}
			}
			if dir == root || dir == filepath.Dir(dir) {
				break
			}
		}
		break
	}
	return limits
}



func (l processLimits) fits(list string) bool {
	if l.CPUs == "" {
		return true
	}
	allowed, ok := cpuSet(l.CPUs)
	if !ok {
		return false
	}
	cpus, ok := cpuSet(list)
	if !ok {
		return false
	}
	for n := range cpus {
		if !allowed[n] {
			return false
		}
	}
	return true
}

// Restrict even single-thread tools to the selected cores, not the whole NAS.
func (c *settings) resolveCPU(l processLimits) error {
	if c.CPUList != "auto" {
		return nil
	}
	allowed, ok := cpuSet(l.CPUs)
	if !ok || c.Shared != nil || c.Threads < 1 || c.Threads > 32 {
		return fault("cpu_budget_invalid")
	}
	count := min(c.Threads, len(allowed))
	if l.MilliCPU != nil {
		count = min(count, max(1, int(*l.MilliCPU/1000)))
	}
	var ids []int
	for n := range allowed {
		ids = append(ids, n)
	}
	slices.Sort(ids)
	out := make([]string, count)
	for i, n := range ids[:count] {
		out[i] = strconv.Itoa(n)
	}
	c.CPUList = strings.Join(out, ",")
	c.Threads = count
	return nil
}

func (c settings) resourceCheck(l processLimits) error {
	if !l.fits(c.CPUList) || c.Shared != nil && (!l.fits(c.Shared.NUMA0) || !l.fits(c.Shared.NUMA1)) {
		return fault("cpu_set_unavailable")
	}
	if c.Container {
		if isRootUser() || c.Shared != nil || l.CPUs == "" || l.MilliCPU == nil || l.Memory == nil || *l.Memory < 512<<20 || int64(c.Threads) > max(1, *l.MilliCPU/1000) {
			return fault("container_limits_invalid")
		}
	}
	return nil
}

// A bind mount can be on the same device as its parent. Only accept an
// exact kernel mountpoint in container mode; an image directory never qualifies.
func listedMount(r io.Reader, mount string) bool {
	scanner := bufio.NewScanner(r)
	escape := strings.NewReplacer("\\", "\\134", " ", "\\040", "\t", "\\011", "\n", "\\012")
	expected := escape.Replace(mount)
	for scanner.Scan() {
		fields := strings.Fields(scanner.Text())
		if len(fields) >= 10 && fields[4] == expected && slices.Contains(fields[6:], "-") {
			return true
		}
	}
	return false
}


