package main

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Keep the actual source packet timestamps. Video metadata alone cannot prove
// a stream is CFR. This data lives only for one attempt and never enters a receipt.
type nvencPlan struct {
	clock       string
	pts         []int64
	base, scale string
	cuda        bool
	retry       string
}

func exactFrameClock(clock string, pts []int64, frames int64, capFPS int) (string, string) {
	suffix, ok := strings.CutPrefix(clock, "1/")
	scale, err := strconv.ParseInt(suffix, 10, 32)
	if !ok || err != nil || scale < 1 || len(pts) < 2 || int64(len(pts)) != frames || pts[0] != 0 {
		return "", ""
	}
	step := pts[1]
	if step <= 0 || step > 1<<31-1 || capFPS > 0 && int64(capFPS)*step < scale {
		return "", ""
	}
	for i, t := range pts {
		if t != int64(i)*step {
			return "", ""
		}
	}
	a, b := step, scale
	for b != 0 {
		a, b = b, a%b
	}
	return fmt.Sprintf("%d:%d", step/a, scale/a), suffix
}

func (p *picturePlan) planNVENC(v streamReport, frames int64, clock string, pts []int64) {
	n := nvencPlan{clock: clock, pts: pts}
	n.base, n.scale = exactFrameClock(clock, pts, frames, p.maxFPS)
	// Stay on the original software decode/filter path for full range,
	// unsupported pixel layouts, interlaced inputs or dynamic frame selection.
	n.cuda = (v.Codec == "h264" || v.Codec == "hevc") && v.PixelFormat == "yuv420p" && v.ColorRange != "pc" &&
		(v.FieldOrder == "" || v.FieldOrder == "progressive" || v.FieldOrder == "unknown") &&
		(p.maxFPS == 0 || n.base != "")
	p.nv = n
}

func (p picturePlan) nvencOutput(args []string) []string {
	if p.nv.base != "" {
		i := slices.Index(args, "-enc_time_base:v")
		args[i+1] = p.nv.base
		args = append(args, "-video_track_timescale", p.nv.scale)
	}
	if p.nv.retry == "bf0" {
		if i := slices.Index(args, "-bf"); i >= 0 {
			args[i+1] = "0"
			if j := slices.Index(args, "-b_ref_mode"); j >= 0 {
				args[j+1] = "disabled"
			}
		} else {
			args = append(args, "-bf", "0")
		}
	}
	return args
}

func (p picturePlan) nvencFilter() string {
	if p.nv.base != "" {
		p.maxFPS = 0
	}
	if p.nv.cuda && p.resize {
		return fmt.Sprintf("scale_cuda=%d:%d:format=nv12", p.width, p.height)
	}
	return p.filter()
}

func (p *picturePlan) compatibleRetry(why string, direct bool) bool {
	if p.nv.retry != "" {
		return false
	}
	switch why {
	case "gpu_timeline_differs", "gpu_timebase_differs":
		p.nv.retry = "bf0"
	case "gpu_encode_failed":
		if !direct || !p.nv.cuda {
			return false
		}
		p.nv.cuda = false
		p.nv.retry = "software_decode"
	default:
		return false
	}
	return true
}

func (w *workArea) planNVIDIA(ctx context.Context, path, input string, source inspection, p *picturePlan) {
	cfg := w.c.local
	if cfg == nil || !w.gpuAllowed(ctx, "nvenc") || !w.node.nvenc {
		return
	}
	if d := cfg.DesktopGPU; d != nil {
		if !d.Enabled || d.Backend != "" && d.Backend != "auto" && d.Backend != "nvenc" {
			return
		}
	} else if !cfg.GPU {
		return
	}
	stage(ctx, "inspect")
	clock, pts, err := w.c.videoTimeline(ctx, path, input)
	if err == nil {
		p.planNVENC(videoStream(source), source.DecodedFrames, clock, pts)
	}
}

func (w *workArea) gpuBudget(ctx context.Context) (context.Context, context.CancelFunc) {
	limit := time.Duration(w.c.DecodeLimitS) * time.Second
	if p := w.c.local; p != nil {
		limit = p.GPUHours.remaining(time.Now(), limit)
	}
	return context.WithTimeout(ctx, limit)
}

func (p picturePlan) pipeline(backend, encoder string) (string, string, string) {
	decoder, filter := "CPU", "none"
	if p.resize || p.maxFPS > 0 {
		filter = "CPU"
	}
	if backend == "nvdec-nvenc" {
		if p.nv.base != "" && !p.resize {
			filter = "none"
		}
		if p.nv.cuda {
			decoder = "NVDEC"
			if p.resize {
				filter = "scale_cuda"
			}
		}
	}
	return decoder, filter, encoder
}
