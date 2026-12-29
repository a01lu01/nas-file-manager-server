package main

import (
	"context"
	"math"
	"os"
	"strconv"
	"time"
)

// Local history only. Keep the Server receipt schema unchanged.
type decodeRecord struct {
	Decoder string `json:"decoder"`
	GPUms   int64  `json:"gpu_ms,omitempty"`
	CPUms   int64  `json:"cpu_ms,omitempty"`
	Reason  string `json:"reason,omitempty"`
}

func (w *workArea) verifyDevice(ctx context.Context, m inspection, profile encodingProfile) int {
	// Never use a shared scheduler's GPU outside the lifetime of its lease.
	if !w.directNVENC() || w.c.local == nil || !w.gpuAllowed(ctx, "nvenc") ||
		updateChannel == "internal" && os.Getenv("NFM_VERIFY_DECODER") == "cpu" {
		return -1
	}
	v := videoStream(m)
	count, err := strconv.ParseInt(v.FrameCount, 10, 64)
	if err != nil || count <= 0 || !trialCompatible(m) || v.PixelFormat != "yuv420p" || v.ColorRange == "pc" {
		return -1
	}
	cfg := desktopGPUSettings{Enabled: w.c.local.GPU, Backend: "nvenc", Device: w.c.local.Device, MinVRAMMiB: w.c.local.GPUFree}
	if w.c.local.DesktopGPU != nil {
		cfg = *w.c.local.DesktopGPU
	}
	if backend, _, _ := w.selectDesktopGPU(ctx, profile, cfg); backend != "nvenc" {
		return -1
	}
	dev := cfg.Device
	if dev < 0 || cfg.MinVRAMMiB > 0 || w.dualNVENC() {
		cards := readAdapters(ctx)
		if len(cards) == 0 {
			return -1
		}
		if dev < 0 {
			dev = selectGPU(cards)
		}
		if !hasVRAM(cards, dev, cfg.MinVRAMMiB) {
			return -1
		}
	}
	return dev
}

type decodeFunc func(context.Context, int) (inspection, error)

func verifyPass(ctx context.Context, gpuCtx context.Context, device int, run decodeFunc) (inspection, error) {
	var record decodeRecord
	if ctx.Err() != nil {
		return inspection{}, context.Cause(ctx)
	}
	if device >= 0 && gpuCtx.Err() == nil {
		start := time.Now()
		result, err := run(gpuCtx, device)
		record.GPUms = time.Since(start).Milliseconds()
		if ctx.Err() != nil {
			return result, context.Cause(ctx)
		}
		frames, _ := strconv.ParseInt(videoStream(result).FrameCount, 10, 64)
		duration, _ := strconv.ParseFloat(result.Format.Duration, 64)
		switch {
		case gpuCtx.Err() != nil:
			record.Reason = "gpu_time_budget"
		case err != nil:
			record.Reason = "verify_decode_failed"
		case frames <= 0 || result.DecodedFrames != frames:
			record.Reason = "verify_frame_count"
		case duration <= 0 || math.IsNaN(duration) || math.IsInf(duration, 0) ||
			math.Abs(duration-float64(result.DecodedTimeUS)/1e6) > 0.5:
			record.Reason = "verify_duration"
		default:
			record.Decoder = "NVDEC"
			result.verification = record
			return result, nil
		}
	}
	// One fresh software pass on the same input, never an encoding retry.
	if ctx.Err() != nil {
		return inspection{}, context.Cause(ctx)
	}
	start := time.Now()
	result, err := run(ctx, -1)
	record.Decoder = "CPU"
	record.CPUms = time.Since(start).Milliseconds()
	result.verification = record
	return result, err
}

func (w *workArea) verifyInput(ctx context.Context, c settings, path, file string, m inspection, profile encodingProfile) (inspection, error) {
	ctx, cancel := context.WithTimeout(ctx, time.Duration(c.DecodeLimitS)*time.Second)
	defer cancel()
	device := w.verifyDevice(ctx, m, profile)
	gpuCtx, stop := w.gpuBudget(ctx)
	defer stop()
	if !w.gpuAllowed(gpuCtx, "nvenc") {
		device = -1
	}
	result, err := verifyPass(ctx, gpuCtx, device, func(pass context.Context, dev int) (inspection, error) {
		return c.decodePass(pass, path, file, m, dev)
	})
	traceFrom(ctx).update(func(a *activity) {
		if file == "candidate.part" {
			a.Execution.OutputCheck = result.verification
		} else {
			a.Execution.OriginalCheck = result.verification
		}
	})
	return result, err
}
