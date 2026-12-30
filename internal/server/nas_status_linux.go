package server

import (
	"bufio"
	"cmp"
	"io"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/a01lu01/nas-file-manager-server/internal/config"
	"golang.org/x/sys/unix"
)

func newNASStatusSource(targets []nasVolumeTarget) func() nasStatusObservation {
	var previous nasCPUCounters
	return func() nasStatusObservation {
		var observation nasStatusObservation
		// Use kernel procfs counters. A runtime may mount a cgroup-derived
		// replacement at these paths, which cannot provide host metrics.
		if file := openNASProc("/proc/stat"); file != nil {
			line, err := bufio.NewReaderSize(file, 1024).ReadSlice('\n')
			file.Close()
			if err == nil {
				current := parseNASCPU(string(line))
				observation.cpu = current.usageSince(previous)
				previous = current
			} else {
				previous = nasCPUCounters{}
			}
		} else {
			previous = nasCPUCounters{}
		}
		if data, ok := readNASProc("/proc/meminfo", 16<<10); ok {
			observation.memory = parseNASMemory(data)
		}
		if data, ok := readNASProc("/proc/self/mountinfo", 1<<20); ok {
			observation.volumes = observeNASVolumes(targets, parseNASMounts(data), readNASVolume)
		}
		return observation
	}
}

func openNASProc(name string) *os.File {
	file, err := os.Open(name)
	if err != nil {
		return nil
	}
	var stat unix.Statfs_t
	if unix.Fstatfs(int(file.Fd()), &stat) != nil || stat.Type != unix.PROC_SUPER_MAGIC {
		file.Close()
		return nil
	}
	return file
}

func readNASProc(name string, limit int64) (string, bool) {
	file := openNASProc(name)
	if file == nil {
		return "", false
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, limit+1))
	return string(data), err == nil && int64(len(data)) <= limit
}

type nasCPUCounters struct {
	total, idle uint64
}

func parseNASCPU(line string) nasCPUCounters {
	parts := strings.Fields(line)
	if len(parts) < 5 || parts[0] != "cpu" {
		return nasCPUCounters{}
	}
	var counters nasCPUCounters
	// Guest time is already counted in user/nice. Idle includes I/O wait.
	for index, text := range parts[1:min(len(parts), 9)] {
		value, err := strconv.ParseUint(text, 10, 64)
		if err != nil || value > math.MaxUint64-counters.total {
			return nasCPUCounters{}
		}
		counters.total += value
		if index == 3 || index == 4 {
			counters.idle += value
		}
	}
	return counters
}

func (current nasCPUCounters) usageSince(previous nasCPUCounters) *nasCPUUsage {
	if previous.total == 0 || current.total <= previous.total || current.idle < previous.idle {
		return nil
	}
	total, idle := current.total-previous.total, current.idle-previous.idle
	if idle > total {
		return nil
	}
	return &nasCPUUsage{UsagePercent: nasPercent(total-idle, total)}
}

func parseNASMemory(data string) *nasMemoryUsage {
	var total, available uint64
	var foundAvailable bool
	for line := range strings.SplitSeq(data, "\n") {
		fields := strings.Fields(line)
		if len(fields) == 0 || (fields[0] != "MemTotal:" && fields[0] != "MemAvailable:") {
			continue
		}
		if len(fields) != 3 || fields[2] != "kB" {
			return nil
		}
		value, err := strconv.ParseUint(fields[1], 10, 64)
		if err != nil || value > math.MaxInt64/1024 {
			return nil
		}
		if fields[0] == "MemTotal:" {
			total = value * 1024
		} else {
			available, foundAvailable = value*1024, true
		}
	}
	if total == 0 || !foundAvailable || available > total {
		return nil
	}
	return &nasMemoryUsage{nasCapacity: nasCapacity{TotalBytes: total, UsedBytes: total - available, AvailableBytes: available},
		UsagePercent: nasPercent(total-available, total)}
}

func nasPercent(used, total uint64) float64 {
	return math.Round(float64(used)/float64(total)*1e4) / 100
}

type nasMount struct {
	id, device, filesystem, source string
}

var unescapeNASMount = strings.NewReplacer("\\040", " ", "\\011", "\t", "\\012", "\n", "\\134", "\\")

func parseNASMounts(data string) map[string]nasMount {
	result := make(map[string]nasMount)
	for line := range strings.SplitSeq(data, "\n") {
		fields := strings.Fields(line)
		if len(fields) < 10 {
			continue
		}
		separator := slices.Index(fields[6:], "-")
		if separator < 0 || len(fields) < 6+separator+4 {
			continue
		}
		target := unescapeNASMount.Replace(fields[4])
		result[target] = nasMount{id: fields[0], device: fields[2], filesystem: fields[7+separator], source: fields[8+separator]}
	}
	return result
}

func (m nasMount) storageIdentity() (string, uint32) {
	switch m.filesystem {
	case "btrfs":
		// A bind into a Btrfs subvolume can report its own device and fsid.
		// The backing block device is shared by the binds on one volume.
		if strings.HasPrefix(m.source, "/dev/") {
			return "btrfs:" + m.source, unix.BTRFS_SUPER_MAGIC
		}
	case "ext2", "ext3", "ext4":
		return "ext:" + m.device, unix.EXT4_SUPER_MAGIC
	case "xfs":
		return "xfs:" + m.device, unix.XFS_SUPER_MAGIC
	}
	return "", 0
}

func observeNASVolumes(targets []nasVolumeTarget, mounts map[string]nasMount, capacity func(string, nasMount, uint32) *nasCapacity) []nasVolumeObservation {
	byID := make(map[string]nasVolumeObservation)
	for _, target := range targets {
		at := target.path
		mount, found := mounts[at]
		for !found && !target.exactMount && filepath.Dir(at) != at {
			at = filepath.Dir(at)
			mount, found = mounts[at]
		}
		key, magic := mount.storageIdentity()
		if !found || key == "" {
			continue
		}
		item, found := byID[key]
		if !found {
			item.id = "volume-" + config.KeyHash(key)[:16]
		}
		if item.label == "" {
			item.label = target.label
		}
		if item.capacity == nil {
			item.capacity = capacity(target.path, mount, magic)
		}
		byID[key] = item
	}
	result := make([]nasVolumeObservation, 0, len(byID))
	for _, item := range byID {
		result = append(result, item)
	}
	slices.SortFunc(result, func(a, b nasVolumeObservation) int {
		return cmp.Or(cmp.Compare(a.label, b.label), cmp.Compare(a.id, b.id))
	})
	return result
}

func readNASVolume(name string, mount nasMount, magic uint32) *nasCapacity {
	fd, err := unix.Open(name, unix.O_PATH|unix.O_NOFOLLOW|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil
	}
	defer unix.Close(fd)
	info, ok := readNASProc("/proc/self/fdinfo/"+strconv.Itoa(fd), 4096)
	// Match the opened directory to the selected mount, even if a bind changed
	// between reading mountinfo and opening the directory.
	if !ok || nasFDMountID(info) != mount.id {
		return nil
	}
	var stat unix.Statfs_t
	if unix.Fstatfs(fd, &stat) != nil || uint32(stat.Type) != magic {
		return nil
	}
	return nasFilesystemCapacity(stat)
}

func nasFDMountID(info string) string {
	for line := range strings.SplitSeq(info, "\n") {
		if id, ok := strings.CutPrefix(line, "mnt_id:"); ok {
			return strings.TrimSpace(id)
		}
	}
	return ""
}

func nasFilesystemCapacity(stat unix.Statfs_t) *nasCapacity {
	blockSize := stat.Frsize
	if blockSize <= 0 {
		blockSize = stat.Bsize
	}
	if blockSize <= 0 || stat.Blocks == 0 || stat.Blocks > math.MaxInt64/uint64(blockSize) || stat.Bfree > stat.Blocks || stat.Bavail > stat.Bfree {
		return nil
	}
	return &nasCapacity{TotalBytes: stat.Blocks * uint64(blockSize), UsedBytes: (stat.Blocks - stat.Bfree) * uint64(blockSize),
		AvailableBytes: stat.Bavail * uint64(blockSize)}
}
