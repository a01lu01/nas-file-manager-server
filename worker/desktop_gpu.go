package main

import (
	"context"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"
)

func hardwareBackendOfEncoder(enc string) string {
	switch {
	case strings.HasSuffix(enc, "_videotoolbox"):
		return "videotoolbox"
	case strings.HasSuffix(enc, "_nvenc"):
		return "nvenc"
	case strings.HasSuffix(enc, "_qsv"):
		return "qsv"
	case strings.HasSuffix(enc, "_amf"):
		return "amf"
	default:
		return ""
	}
}

func desktopCodecPrefix(profileEncoder string) string {
	switch profileEncoder {
	case "libx264":
		return "h264_"
	case "libx265":
		return "hevc_"
	default:
		return ""
	}
}

func desktopReportBackendName(backend string) string {
	if backend == "nvenc" {
		return "nvdec-nvenc"
	}
	return backend
}

// videoToolboxQuality 将 1..51（越小画质越高）映射为 VideoToolbox -q:v 的 25..95（越大画质越高）。
func videoToolboxQuality(cq int) int {
	q := 100 - int(math.Round(float64(cq-1)*1.5))
	if q < 25 {
		return 25
	}
	if q > 95 {
		return 95
	}
	return q
}

func (w *workArea) selectDesktopGPU(ctx context.Context, profile encodingProfile, cfg desktopGPUSettings) (backend, encoder, fallback string) {
	if !cfg.Enabled {
		return "", "", ""
	}
	if w.c.local != nil && w.c.local.GPUHours != nil {
		if w.c.local.GPUHours.remaining(time.Now(), time.Minute) <= 0 {
			return "", "", "gpu_time_budget"
		}
	}
	prefix := desktopCodecPrefix(profile.Encoder)
	if prefix == "" || w.node == nil {
		return "", "", "gpu_input_unsupported"
	}

	w.node.mu.RLock()
	hwBackends := slices.Clone(w.node.hwBackends)
	hwEncoders := slices.Clone(w.node.hwEncoders)
	vtCap := w.node.videotoolbox
	w.node.mu.RUnlock()

	allowed, hasDispatch := ctx.Value(allowedBackendsKey{}).([]string)
	candidates := []string{"videotoolbox", "nvenc", "qsv", "amf"}
	explicit := cfg.Backend != "" && cfg.Backend != "auto"
	if explicit {
		candidates = []string{cfg.Backend}
	}

	sawUnavailable := false
	sawDisallowed := false
	for _, b := range candidates {
		enc := prefix + b
		if !slices.Contains(hwBackends, b) || !slices.Contains(hwEncoders, enc) {
			sawUnavailable = true
			continue
		}
		if b == "videotoolbox" {
			// Server 宣告 videotoolbox 能力位时严格遵守派发白名单；旧 Server 允许本机按用户开关启用（上报时省略 backend）。
			if vtCap && hasDispatch && !slices.Contains(allowed, "videotoolbox") {
				sawDisallowed = true
				continue
			}
		} else if hasDispatch && !slices.Contains(allowed, desktopReportBackendName(b)) {
			sawDisallowed = true
			continue
		} else if ctx.Value(cpuOnlyKey{}) == true && b == "nvenc" {
			sawDisallowed = true
			continue
		}
		if cfg.MinVRAMMiB > 0 && b != "videotoolbox" {
			cards := readAdapters(ctx)
			if len(cards) > 0 {
				dev := cfg.Device
				if dev < 0 {
					dev = selectGPU(cards)
				}
				idx := slices.IndexFunc(cards, func(a adapterSample) bool { return a.Index == dev })
				if idx >= 0 && cards[idx].Total != nil && cards[idx].Used != nil {
					freeMiB := (*cards[idx].Total - *cards[idx].Used) >> 20
					if freeMiB < int64(cfg.MinVRAMMiB) {
						return "", "", "gpu_memory_unavailable"
					}
				}
			}
		}
		return b, enc, ""
	}
	if explicit && sawDisallowed {
		return "", "", "gpu_backend_not_allowed"
	}
	if sawUnavailable || sawDisallowed {
		return "", "", "gpu_tool_unavailable"
	}
	return "", "", "gpu_tool_unavailable"
}

func (c settings) desktopGPUArgs(target string, source inspection, picture picturePlan, p encodingProfile, backend, encoder string, cfg desktopGPUSettings, device int, maxBytes int64) []string {
	video := videoStream(source)
	threads := strconv.Itoa(c.Threads)
	args := []string{"-hide_banner", "-nostdin", "-v", "error", "-n", "-xerror", "-err_detect", "explode",
		"-hwaccel", "none", "-noautorotate", "-threads", threads, "-filter_threads", threads}
	args = append(args, movInput(target)...)
	for _, index := range source.TrackIndexes {
		args = append(args, "-map", "0:"+strconv.Itoa(index))
	}
	pixelFormat := "yuv420p"
	colorRangeWritten := false
	if video.PixelFormat == "yuvj420p" || video.ColorRange == "pc" {
		pixelFormat = "yuvj420p"
		args = append(args, "-color_range:v", "pc")
		colorRangeWritten = true
	}
	args = append(args, "-c:v", encoder)
	q := cfg.Quality
	if q < 1 || q > 51 {
		q = 26
	}
	switch backend {
	case "videotoolbox":
		args = append(args, "-q:v", strconv.Itoa(videoToolboxQuality(q)), "-allow_sw", "0")
		if cfg.Preset == "fast" {
			args = append(args, "-realtime", "1")
		}
		if encoder == "h264_videotoolbox" {
			args = append(args, "-profile:v", "high")
		} else if encoder == "hevc_videotoolbox" {
			args = append(args, "-tag:v", "hvc1")
		}
	case "nvenc":
		preset := "p5"
		switch cfg.Preset {
		case "fast":
			preset = "p3"
		case "quality":
			preset = "p7"
		case "p1", "p2", "p3", "p4", "p5", "p6", "p7":
			preset = cfg.Preset
		}
		cqText := strconv.Itoa(q)
		if cfg.CQ > 0 {
			cqText = strconv.FormatFloat(cfg.CQ, 'f', -1, 64)
		}
		args = append(args, "-gpu", strconv.Itoa(max(device, 0)), "-preset", preset, "-tune", "hq",
			"-rc", "vbr", "-cq", cqText, "-b:v", "0")
		if encoder == "h264_nvenc" {
			args = append(args, "-profile:v", "high")
		} else if encoder == "hevc_nvenc" {
			args = append(args, "-tag:v", "hvc1")
		}
	case "qsv":
		preset := "medium"
		if cfg.Preset == "fast" {
			preset = "veryfast"
		} else if cfg.Preset == "quality" {
			preset = "slow"
		}
		args = append(args, "-preset", preset, "-global_quality", strconv.Itoa(q))
		if encoder == "hevc_qsv" {
			args = append(args, "-tag:v", "hvc1")
		}
	case "amf":
		quality := "balanced"
		if cfg.Preset == "fast" {
			quality = "speed"
		} else if cfg.Preset == "quality" {
			quality = "quality"
		}
		args = append(args, "-quality", quality, "-rc", "cqp", "-qp_i", strconv.Itoa(q), "-qp_p", strconv.Itoa(q))
		if encoder == "hevc_amf" {
			args = append(args, "-tag:v", "hvc1")
		}
	}
	args = append(args, "-pix_fmt", pixelFormat, "-fps_mode", "passthrough", "-enc_time_base:v", "demux",
		"-c:a", "copy", "-dn", "-write_tmcd", "0", "-movflags", "+faststart")
	for _, tag := range [][2]string{
		{"-color_range:v", video.ColorRange},
		{"-colorspace:v", video.ColorSpace},
		{"-color_primaries:v", video.Primaries},
		{"-color_trc:v", video.Transfer},
	} {
		if tag[0] == "-color_range:v" && colorRangeWritten {
			continue
		}
		if tag[1] != "" && tag[1] != "unknown" {
			args = append(args, tag[0], tag[1])
		}
	}
	if filter := picture.filter(); filter != "" {
		args = append(args, "-vf", filter)
	}
	if picture.maxFPS > 0 {
		duration := fmt.Sprintf("setts=pts=PTS:dts=DTS:duration='max(DURATION,ceil(1/(%d*TB)))'", picture.maxFPS)
		args = append(args, "-bsf:v", duration)
	}
	if p.KeyframeSeconds > 0 {
		if backend == "nvenc" {
			args = append(args, "-forced-idr", "1")
		}
		args = append(args, "-force_key_frames:v", fmt.Sprintf("expr:gte(t,n_forced*%d)", p.KeyframeSeconds))
	}
	return append(args, "-fs", strconv.FormatInt(maxBytes, 10), "-f", "mp4", "candidate.part")
}

func (w *workArea) tryDesktopGPU(ctx context.Context, path, target string, source inspection, picture picturePlan, p encodingProfile, maxBytes int64) (bool, encodeExecution, string) {
	if w.c.local == nil || w.c.local.DesktopGPU == nil || !w.c.local.DesktopGPU.Enabled {
		return false, encodeExecution{}, ""
	}
	return w.tryDesktopGPUWith(ctx, path, target, source, picture, p, maxBytes, *w.c.local.DesktopGPU)
}

func (w *workArea) tryDirectNVENC(ctx context.Context, path, target string, source inspection, picture picturePlan, p encodingProfile, maxBytes int64) (bool, encodeExecution, string) {
	if w.c.local == nil || !w.c.local.GPU || !w.directNVENC() {
		return false, encodeExecution{}, ""
	}
	local := w.c.local
	cq := local.CQ
	if cq < 1 || cq > 51 {
		cq = 26
	}
	preset := local.Preset
	if preset == "" {
		preset = "p5"
	}
	cfg := desktopGPUSettings{
		Enabled:     true,
		Backend:     "nvenc",
		Device:      local.Device,
		Quality:     int(math.Round(cq)),
		CQ:          cq,
		Preset:      preset,
		MinVRAMMiB:  local.GPUFree,
		FallbackCPU: true,
	}
	return w.tryDesktopGPUWith(ctx, path, target, source, picture, p, maxBytes, cfg)
}

func (w *workArea) tryDesktopGPUWith(ctx context.Context, path, target string, source inspection, picture picturePlan, p encodingProfile, maxBytes int64, cfg desktopGPUSettings) (bool, encodeExecution, string) {
	backend, encoder, why := w.selectDesktopGPU(ctx, p, cfg)
	if backend == "" {
		return false, encodeExecution{}, why
	}
	device := cfg.Device
	if backend == "nvenc" && device < 0 {
		if cards := readAdapters(ctx); len(cards) > 0 {
			device = selectGPU(cards)
		} else {
			device = 0
		}
	}
	tools, release, err := w.cpuTools(ctx)
	if err != nil {
		return false, encodeExecution{}, "gpu_tool_unavailable"
	}
	defer release()
	reportBackend := desktopReportBackendName(backend)
	args := tools.desktopGPUArgs(target, source, picture, p, backend, encoder, cfg, device, maxBytes)
	encodeCtx, cancel := context.WithTimeout(ctx, time.Duration(tools.DecodeLimitS)*time.Second)
	defer cancel()
	if err := tools.runEncoder(encodeCtx, path, tools.FFmpeg, reportBackend, source.Format.Duration, args); err != nil {
		if cause := context.Cause(ctx); cause != nil {
			return false, encodeExecution{}, ""
		}
		return false, encodeExecution{}, "gpu_encode_failed"
	}
	cq := float64(cfg.Quality)
	if cfg.CQ > 0 {
		cq = cfg.CQ
	}
	return true, encodeExecution{
		Backend: reportBackend,
		Version: canonicalToolVersion(tools.ToolVersion),
		Preset:  cfg.Preset,
		GPUCQ:   &cq,
	}, ""
}
