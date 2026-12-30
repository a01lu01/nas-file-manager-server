package server

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/unix"
)

func TestNASCPUHostCountersAndMemory(t *testing.T) {
	start := parseNASCPU("cpu 100 20 30 1000 10 10 10 0 5 1")
	end := parseNASCPU("cpu 120 20 30 1050 20 15 15 0 25 1")
	if got := end.usageSince(start); got == nil || got.UsagePercent != 33.33 {
		t.Fatal("guest time must not be counted twice and I/O wait is idle", got)
	}
	if got := parseNASCPU("cpu 120 20 30 1100 20 15 15 0 25 1").usageSince(end); got == nil || got.UsagePercent != 0 {
		t.Fatal("an idle host is a valid zero", got)
	}
	for _, line := range []string{"cpu 2 3 nope 4", "cpu1 2 3 4 5", "cpu 1 2 3 4", "cpu 120 20 30 1050 20 15 15 0"} {
		if got := parseNASCPU(line).usageSince(end); got != nil {
			t.Fatalf("invalid CPU delta for %q: %+v", line, got)
		}
	}
	if end.usageSince(nasCPUCounters{}) != nil {
		t.Fatal("CPU needs two readings")
	}
	if got := parseNASMemory("MemTotal: 4096 kB\nMemFree: 1 kB\nMemAvailable: 3072 kB\n"); got == nil ||
		got.UsedBytes != 1024*1024 || got.TotalBytes != 4*1024*1024 || got.UsagePercent != 25 {
		t.Fatal("use Linux host available memory", got)
	}
	if got := parseNASMemory("MemTotal: 1 kB\nMemAvailable: 0 kB\n"); got == nil || got.AvailableBytes != 0 || got.UsagePercent != 100 {
		t.Fatal("a full host is a valid measurement", got)
	}
	for _, data := range []string{
		"MemTotal: 10 kB\nMemFree: 1 kB\n", "MemTotal: 1 kB\nMemAvailable: 2 kB\n",
		"MemTotal: 10 bytes\nMemAvailable: 1 kB\n", "MemTotal: 18014398509481984 kB\nMemAvailable: 0 kB\n",
	} {
		if got := parseNASMemory(data); got != nil {
			t.Fatalf("invalid memory sample for %q: %+v", data, got)
		}
	}
	replacement := filepath.Join(t.TempDir(), "meminfo")
	if err := os.WriteFile(replacement, []byte("MemTotal: 4 kB\nMemAvailable: 0 kB\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, ok := readNASProc(replacement, 4096); ok {
		t.Fatal("accepted replaced proc contents from a non-proc filesystem")
	}
}

func TestNASMountedVolumesDeduplicateBindMountsAndBtrfsSubvolumes(t *testing.T) {
	mounts := parseNASMounts(`
11 1 8:1 / / rw - ext4 /dev/sda1 rw
13 11 0:46 /@data /srv/share\040a rw - btrfs /dev/mapper/vol1 rw
14 11 0:47 /@other /srv/share-b ro master:1 - btrfs /dev/mapper/vol1 rw
15 11 0:56 /@data /srv/volume2 rw - btrfs /dev/mapper/vol2 rw
16 11 8:1 /state /state rw - ext4 /dev/sda1 rw
17 11 8:1 /originals /srv/local rw - ext4 /dev/root rw
18 11 0:58 / /srv/foreign rw - nfs 192.0.2.1:/data rw
19 11 0:59 / /srv/scratch rw - tmpfs tmpfs rw
`)
	calls := map[string]int{}
	capacity := func(name string, _ nasMount, _ uint32) *nasCapacity {
		calls[name]++
		switch name {
		case "/srv/share a", "/srv/volume2":
			return nil
		default:
			return &nasCapacity{TotalBytes: 100, UsedBytes: 80, AvailableBytes: 10}
		}
	}
	volumes := observeNASVolumes([]nasVolumeTarget{
		{path: "/state"}, {path: "/srv/local"}, {path: "/srv/share a", label: "Main", exactMount: true},
		{path: "/srv/share-b", label: "Other alias", exactMount: true}, {path: "/srv/volume2", label: "Archive"},
		{path: "/srv/foreign/media"}, {path: "/srv/scratch"}, {path: "/srv/missing-bind", exactMount: true},
	}, mounts, capacity)
	if len(volumes) != 3 || volumes[0].capacity == nil || volumes[1].label != "Archive" || volumes[1].capacity != nil ||
		volumes[2].label != "Main" || volumes[2].capacity == nil || len(calls) != 4 ||
		calls["/state"] != 1 || calls["/srv/share a"] != 1 || calls["/srv/share-b"] != 1 || calls["/srv/volume2"] != 1 {
		t.Fatalf("wrong volume grouping or unbounded probes: %+v, %v", volumes, calls)
	}
	for _, volume := range volumes {
		if !strings.HasPrefix(volume.id, "volume-") || strings.Contains(volume.id, "/dev/") {
			t.Fatal("filesystem path leaked", volume)
		}
	}
	stat := unix.Statfs_t{Blocks: 100, Bfree: 20, Bavail: 15, Frsize: 4096, Bsize: 8192}
	want := nasCapacity{TotalBytes: 100 * 4096, UsedBytes: 80 * 4096, AvailableBytes: 15 * 4096}
	if got := nasFilesystemCapacity(stat); got == nil || *got != want {
		t.Fatal("capacity must use fragment size and preserve reserved blocks", got)
	}
	stat.Bavail = 21
	if got := nasFilesystemCapacity(stat); got != nil {
		t.Fatal("invalid capacity counters", got)
	}
}

func TestNASStatusReadsActualProcFSAndMountID(t *testing.T) {
	meminfo, ok := readNASProc("/proc/meminfo", 16<<10)
	if !ok {
		t.Skip("read-only or non-native proc")
	}
	if parseNASMemory(meminfo) == nil {
		t.Skip("kernel does not provide MemAvailable")
	}
	data, ok := readNASProc("/proc/self/mountinfo", 1<<20)
	if !ok {
		t.Skip("mountinfo unavailable")
	}
	target := t.TempDir()
	fd, err := unix.Open(target, unix.O_PATH|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer unix.Close(fd)
	var stat unix.Statfs_t
	if err := unix.Fstatfs(fd, &stat); err != nil {
		t.Fatal(err)
	}
	name := target
	mounts := parseNASMounts(data)
	for {
		if mount, found := mounts[name]; found {
			if cap := readNASVolume(target, mount, uint32(stat.Type)); cap == nil || cap.TotalBytes == 0 {
				t.Fatal("usable mount capacity missing", cap)
			}
			mount.id = "different-mount"
			if cap := readNASVolume(target, mount, uint32(stat.Type)); cap != nil {
				t.Fatal("mount changed between identification and capacity read", cap)
			}
			return
		}
		parent := filepath.Dir(name)
		if name == parent {
			t.Fatal("target not listed under any mount")
		}
		name = parent
	}
}
