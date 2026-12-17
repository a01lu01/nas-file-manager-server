//go:build linux

package main

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

func availableRAM() int64 {
	for line := range strings.SplitSeq(kernelText("/proc/meminfo"), "\n") {
		if v, ok := strings.CutPrefix(line, "MemAvailable:"); ok {
			f := strings.Fields(v)
			if len(f) == 2 && f[1] == "kB" {
				if kb, e := strconv.ParseUint(f[0], 10, 52); e == nil {
					return int64(kb) << 10
				}
			}
		}
	}
	return -1
}

func localLimits() processLimits { return readLimits("/proc/self", "/sys/fs/cgroup") }

func isRootUser() bool { return os.Geteuid() == 0 }

func containerMount(path string) bool {
	f, err := os.Open("/proc/self/mountinfo")
	if err != nil {
		return false
	}
	defer f.Close()
	return listedMount(f, path)
}

func (c settings) checkContainer(ctx context.Context) error {
	if !c.Container {
		return nil
	}
	if err := c.resourceCheck(localLimits()); err != nil {
		return err
	}
	if c.FFmpeg != "/usr/bin/ffmpeg" || c.FFprobe != "/usr/bin/ffprobe" || c.HEIFFmpeg != "" {
		return fault("container_tools_invalid")
	}
	manifest := strings.Fields(kernelText("/usr/share/nfm-media/tool-versions"))
	if len(manifest) != 3 || manifest[0] != c.ToolVersion || manifest[1] != c.ToolVersion {
		return fault("container_tools_invalid")
	}
	out, err := c.runTool(ctx, c.Directory, "/usr/bin/taskset", 4096, "--version")
	if err != nil || !strings.HasSuffix(strings.TrimSpace(string(out)), " "+manifest[2]) {
		return fault("container_tools_invalid")
	}
	if path := os.Getenv("NFM_API_KEY_FILE"); path == "" || !filepath.IsAbs(path) || strings.HasPrefix(path, c.Mount+"/") || os.Getenv("NFM_API_KEY") != "" {
		return fault("node_key_unavailable")
	}
	key, err := nodeKey()
	if err != nil {
		return err
	}
	if len(key) < 32 || len(key) > 256 || strings.ContainsAny(key, " \t\r\n") {
		return fault("node_key_invalid")
	}
	return nil
}
