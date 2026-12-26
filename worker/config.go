package main

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

const gibibyte = 1 << 30

type workDisk struct {
	Mount     string `json:"mount"`
	Directory string `json:"directory"`
}
type settings struct {
	dualTrial          bool
	WorkDisks          map[string]workDisk `json:"work_disks,omitempty"`
	local              *localSettings
	workWindow         *gpuWindow
	NodeProtocol       string                     `json:"node_protocol,omitempty"`
	Slots              int                        `json:"max_slots,omitempty"`
	MemoryReserve      int64                      `json:"memory_reserve_bytes,omitempty"`
	Container          bool                       `json:"container,omitempty"`
	CacheHours         int                        `json:"completed_cache_hours"`
	GalleryWaitSeconds int                        `json:"gallery_wait_seconds,omitempty"`
	Mount              string                     `json:"work_mount"`
	Directory          string                     `json:"work_directory"`
	Quota              int64                      `json:"work_quota_bytes"`
	FreeReserve        int64                      `json:"disk_reserve_bytes"`
	RangeBytes         int                        `json:"range_bytes"`
	Rate               int64                      `json:"rate_bytes_per_second"`
	FFmpeg             string                     `json:"ffmpeg"`
	HEIFFmpeg          string                     `json:"heif_ffmpeg,omitempty"`
	FFprobe            string                     `json:"ffprobe"`
	ToolVersion        string                     `json:"tool_version"`
	CPUList            string                     `json:"cpu_list"`
	Threads            int                        `json:"decode_threads"`
	DecodeLimitS       int                        `json:"decode_timeout_seconds"`
	EncodingProfiles   map[string]encodingProfile `json:"encoding_profiles,omitempty"`
	Shared             *resourceSettings          `json:"shared_resources,omitempty"`
	toolGroup          *os.File
	progressSink       *encodeProgress
}

func readSettings(path string) (settings, error) {
	mount, dir, ffmpeg, ffprobe := defaultSettingsPaths()
	c := settings{
		CacheHours: 24, Mount: mount, Directory: dir,
		Quota: 128 * gibibyte, FreeReserve: 20 * gibibyte, RangeBytes: 4 << 20, Rate: 24 << 20,
		FFmpeg: ffmpeg, FFprobe: ffprobe, DecodeLimitS: 4 * 60 * 60,
	}
	f, err := os.Open(path)
	if err != nil {
		return c, fault("config_unavailable")
	}
	defer f.Close()
	if err := decodeLimited(f, &c); err != nil {
		return c, fault("config_invalid")
	}
	if c.NodeProtocol != "" && c.NodeProtocol != "legacy" && c.NodeProtocol != "observe" && c.NodeProtocol != "managed" || c.Slots < 0 || c.Slots > 2 || c.Slots == 2 && c.Shared == nil || c.MemoryReserve < 0 || c.MemoryReserve > 1024*gibibyte {
		return c, fault("config_invalid")
	}
	// Internal measurement only. Do not persist or promote this to a default.
	c.dualTrial = updateChannel == "internal" && os.Getenv("NFM_NVENC_DUAL_TRIAL") == "1" && c.Shared == nil && c.NodeProtocol == "managed"
	if c.Shared != nil {
		if err := c.Shared.configure(&c); err != nil {
			return c, err
		}
	}
	if c.Container && c.ToolVersion == "image" {
		versions := strings.Fields(kernelText("/usr/share/nfm-media/tool-versions"))
		if len(versions) != 3 {
			return c, fault("container_tools_invalid")
		}
		c.ToolVersion = versions[0]
	}
	if err := c.resolveCPU(localLimits()); err != nil {
		return c, err
	}
	cpus, ok := cpuCount(c.CPUList)
	if !filepath.IsAbs(c.Mount) || invalidMountRoot(c.Mount) || filepath.Clean(c.Mount) != c.Mount ||
		!filepath.IsAbs(c.Directory) || filepath.Clean(c.Directory) != c.Directory ||
		!pathWithin(c.Mount, c.Directory) || !filepath.IsAbs(c.FFprobe) ||
		c.HEIFFmpeg != "" && !filepath.IsAbs(c.HEIFFmpeg) ||
		!filepath.IsAbs(c.FFmpeg) || len(c.ToolVersion) < 5 || len(c.ToolVersion) > 80 || canonicalToolVersion(c.ToolVersion) == "" ||
		!ok || c.Threads < 1 || c.Threads > cpus || c.DecodeLimitS < 30 || c.DecodeLimitS > 24*60*60 ||
		c.RangeBytes < 256<<10 || c.RangeBytes > maxRange ||
		c.Rate < 1<<20 || c.Rate > 256<<20 || c.Quota <= 0 || c.Quota > 4*1024*gibibyte || c.FreeReserve < gibibyte {
		return c, fault("config_invalid")
	}
	if c.CacheHours < 0 || c.CacheHours > 8760 || c.GalleryWaitSeconds < 0 || c.GalleryWaitSeconds > 10 {
		return c, fault("config_invalid")
	}
	if len(c.EncodingProfiles) > 16 {
		return c, fault("encoding_profiles_invalid")
	}
	for name, profile := range c.EncodingProfiles {
		if !validProfileName(name) || !profile.valid(cpus) {
			return c, fault("encoding_profiles_invalid")
		}
		if profile.Threads == 0 {
			profile.Threads = c.Threads
			if c.Shared != nil {
				profile.Threads = min(sharedEncodeThreadDefault, cpus)
			}
			c.EncodingProfiles[name] = profile
		}
	}
	return c, nil
}

func cpuCount(spec string) (int, bool) {
	seen, ok := cpuSet(spec)
	return len(seen), ok
}

func cpuSet(spec string) (map[int]bool, bool) {
	if len(spec) > 256 || spec == "" {
		return nil, false
	}
	seen := map[int]bool{}
	for _, part := range strings.Split(spec, ",") {
		from, to, bounded := strings.Cut(part, "-")
		if !bounded {
			to = from
		}
		first, firstErr := strconv.ParseUint(from, 10, 12)
		last, lastErr := strconv.ParseUint(to, 10, 12)
		if firstErr != nil || lastErr != nil || first > last {
			return nil, false
		}
		for cpu := int(first); cpu <= int(last); cpu++ {
			if seen[cpu] {
				return nil, false
			}
			seen[cpu] = true
		}
	}
	return seen, true
}

// pathWithin 判断 child 是否严格位于 parent 目录之下，同时兼容 POSIX "/" 与 Windows "\" 分隔符。
func pathWithin(parent, child string) bool {
	rel, err := filepath.Rel(parent, child)
	if err != nil || rel == "." || rel == ".." {
		return false
	}
	return !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}
