package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestEffectiveLimits(t *testing.T) {
	root := t.TempDir()
	put := func(name, data string) {
		path := filepath.Join(root, name)
		if os.MkdirAll(filepath.Dir(path), 0700) != nil || os.WriteFile(path, []byte(data), 0600) != nil {
			t.Fatal(name)
		}
	}
	put("status", "Cpus_allowed_list:\t2-3,7,9\n")
	put("cgroup", "0::/services/local")
	put("services/local/cpu.max", "250000 100000")
	put("services/local/memory.max", "max")
	put("services/cpu.max", "175000 100000")
	put("services/memory.max", "1000")
	put("services/memory.current", "480")
	put("memory.max", "2000")
	put("memory.current", "1980")
	limits := readLimits(root, root)
	if *limits.Memory != 1000 || *limits.Remaining != 20 || *limits.MilliCPU != 1750 || limits.fits("0,2") || !limits.fits("2,7") {
		t.Fatal(limits)
	}
	c := settings{CPUList: "auto", Threads: 4}
	if err := c.resolveCPU(limits); err != nil || c.CPUList != "2" || c.Threads != 1 {
		t.Fatal(err, c)
	}
	put("cgroup", "0::/")
	put("cpu.max", "300000 100000")
	c = settings{CPUList: "auto", Threads: 4}
	if c.resolveCPU(readLimits(root, root)) != nil || c.CPUList != "2,3,7" || c.Threads != 3 {
		t.Fatal(c)
	}
	c.CPUList = "auto"
	if c.resolveCPU(processLimits{}) == nil {
		t.Fatal("missing affinity")
	}
	if (settings{Container: true}).resourceCheck(processLimits{}) == nil {
		t.Fatal("missing limits")
	}
}
func TestExactContainerMount(t *testing.T) {
	info := "1 0 0:2 / / rw - overlay overlay rw\n2 1 0:2 /a /work\\040disk rw - ext4 dev rw\n"
	for path, ok := range map[string]bool{"/work disk": true, "/work disk/sub": false, "/work": false} {
		if listedMount(strings.NewReader(info), path) != ok {
			t.Fatal(path)
		}
	}
}
