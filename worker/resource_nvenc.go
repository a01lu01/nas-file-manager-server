package main

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"
)

type encodeExecution struct {
	OriginalCheck decodeRecord `json:"original_check,omitzero"`
	OutputCheck   decodeRecord `json:"output_check,omitzero"`
	FPS           float64      `json:"fps,omitempty"`
	Decoder       string       `json:"decoder,omitempty"`
	Filter        string       `json:"filter,omitempty"`
	Encoder       string       `json:"encoder,omitempty"`
	Retry         string       `json:"retry,omitempty"`
	FirstIssue    string       `json:"first_issue,omitempty"`
	FirstMS       int64        `json:"first_ms,omitempty"`
	RetryMS       int64        `json:"retry_ms,omitempty"`
	Backend       string       `json:"encode_backend,omitempty"`
	Version       string       `json:"encode_backend_version,omitempty"`
	Fallback      string       `json:"encode_fallback,omitempty"`
	Preset        string       `json:"encode_preset,omitempty"`
	GPUCQ         *float64     `json:"gpu_cq,omitempty"`
}

func nvencCompatible(source inspection, picture picturePlan, profile encodingProfile) bool {
	v := videoStream(source)
	start, err := strconv.ParseFloat(source.Format.StartTime, 64)
	if err != nil || start != 0 || v.Codec != "hevc" || profile.Encoder != "libx264" || picture.resize ||
		v.Width > 1920 || v.Height > 1920 || v.Width*v.Height > 1920*1080 {
		return false
	}
	for _, info := range v.SideData {
		if info.Rotation != nil && *info.Rotation != 0 {
			return false
		}
	}
	return source.DecodedFrames > 0
}

func nvencArgs(path string, source inspection, picture picturePlan, profile encodingProfile, resources *resourceSettings, maxBytes int64) []string {
	args := []string{"-hide_banner", "-nostdin", "-v", "error", "-n", "-xerror", "-err_detect", "explode",
		"-hwaccel", "cuda", "-hwaccel_device", strconv.Itoa(resources.device), "-hwaccel_output_format", "cuda",
		"-extra_hw_frames", "16", "-noautorotate", "-threads", "1"}
	args = append(args, movInput(path)...)
	for _, stream := range source.TrackIndexes {
		args = append(args, "-map", "0:"+strconv.Itoa(stream))
	}
	args = append(args, "-c:v", "h264_nvenc", "-gpu", strconv.Itoa(resources.device), "-preset", resources.GPUPreset, "-tune", "hq", "-rc", "vbr",
		"-cq", strconv.FormatFloat(*resources.GPUCQ, 'f', -1, 64), "-b:v", "0", "-profile:v", "high",
		"-bf", "3", "-b_ref_mode", "middle", "-rc-lookahead", "20", "-spatial-aq", "1", "-temporal-aq", "1",
		"-pix_fmt", "cuda", "-fps_mode", "passthrough", "-enc_time_base:v", "demux", "-c:a", "copy",
		"-dn", "-write_tmcd", "0", "-movflags", "+faststart")
	video := videoStream(source)
	for _, tag := range [][2]string{
		{"-color_range:v", video.ColorRange},
		{"-colorspace:v", video.ColorSpace},
		{"-color_primaries:v", video.Primaries},
		{"-color_trc:v", video.Transfer},
	} {
		if tag[1] != "" && tag[1] != "unknown" {
			args = append(args, tag[0], tag[1])
		}
	}
	args = picture.nvencOutput(args)
	if filter := picture.nvencFilter(); filter != "" {
		args = append(args, "-vf", filter)
	}
	if picture.maxFPS > 0 && picture.nv.base == "" {
		args = append(args, "-bsf:v", fmt.Sprintf("setts=pts=PTS:dts=DTS:duration='max(DURATION,ceil(1/(%d*TB)))'", picture.maxFPS))
	}
	if profile.KeyframeSeconds > 0 {
		args = append(args, "-forced-idr", "1", "-force_key_frames:v", fmt.Sprintf("expr:gte(t,n_forced*%d)", profile.KeyframeSeconds))
	}
	return append(args, "-fs", strconv.FormatInt(maxBytes, 10), "-f", "mp4", "candidate.part")
}

func (w *workArea) tryNVENC(ctx context.Context, directory, input string, source inspection, picture picturePlan, profile encodingProfile, maxBytes int64) (bool, string) {
	wait := time.Duration(0)
	if w.c.local != nil {
		wait = time.Duration(w.c.local.GPUWait) * time.Second
	}
	until := time.Now().Add(wait)
	for {
		ok, why := w.tryGPUOnce(ctx, directory, input, source, picture, profile, maxBytes)
		remaining := time.Until(until)
		if ok || why != "gpu_busy" || remaining <= 0 {
			return ok, why
		}
		stage(ctx, "wait_yunlong")
		if pause(ctx, min(5*time.Second, remaining)) != nil {
			return false, why
		}
	}
}

func (w *workArea) tryGPUOnce(ctx context.Context, directory, input string, source inspection, picture picturePlan, profile encodingProfile, maxBytes int64) (bool, string) {
	s, r := w.shared, w.c.Shared
	if s == nil || r == nil || r.GPUFFmpeg == "" || w.c.local == nil || !w.c.local.GPU {
		return false, ""
	}
	if !w.gpuAllowed(ctx, "nvenc") {
		return false, "gpu_backend_not_allowed"
	}
	if !nvencCompatible(source, picture, profile) {
		return false, "gpu_input_unsupported"
	}
	if s.client == nil || w.c.local != nil && !w.c.local.Coordinate {
		return false, "gpu_coordinator_unavailable"
	}
	now := time.Now()
	budget := r.holdBudget(now)
	required := time.Duration(math.Ceil(float64(source.DecodedFrames)/160)+60) * time.Second
	if budget < required {
		return false, "gpu_time_budget"
	}
	select {
	case s.gpu <- struct{}{}:
		defer func() { <-s.gpu }()
	default:
		return false, "gpu_busy"
	}
	id, err := grantID()
	if err != nil {
		return false, "gpu_coordinator_unavailable"
	}
	grant, ok, err := s.client.borrow(ctx, id, int(budget/time.Second))
	if err != nil {
		s.client.release(id)
		return false, "gpu_coordinator_unavailable"
	}
	if !ok {
		return false, "gpu_busy"
	}
	defer s.client.release(id)

	deadline, stopDeadline := context.WithDeadline(ctx, minTime(now.Add(budget), grant.Deadline).Add(-time.Second))
	defer stopDeadline()
	gpuCtx, stopGPU := context.WithCancelCause(deadline)
	heartbeat, stopHeartbeat := context.WithCancel(gpuCtx)
	done := make(chan struct{})
	go func() {
		defer close(done)
		keepLease(heartbeat, func(call context.Context) (time.Time, error) {
			return s.client.renew(call, id)
		}, grant.Expires.Add(-time.Second), 30*time.Second, stopGPU)
	}()
	defer func() {
		stopHeartbeat()
		stopGPU(nil)
		<-done
	}()

	c := w.c
	c.CPUList, c.toolGroup = r.NUMA1, s.gpuGroup
	probe, stopProbe := context.WithTimeout(gpuCtx, 5*time.Second)
	version, versionErr := c.runTool(probe, directory, r.GPUFFmpeg, 4096, "-version")
	if versionErr != nil || !strings.HasPrefix(string(version), "ffmpeg version 8.1.1 ") {
		stopProbe()
		return false, "gpu_tool_unavailable"
	}
	r, err = c.gpuDevice(probe, directory)
	if err != nil {
		stopProbe()
		return false, safeReason(err)
	}
	stopProbe()
	if !w.gpuAllowed(gpuCtx, "nvenc") {
		return false, "gpu_backend_not_allowed"
	}
	err = c.runEncoder(gpuCtx, directory, r.GPUFFmpeg, "nvdec-nvenc", source.Format.Duration, nvencArgs(input, source, picture, profile, r, maxBytes))
	if err != nil {
		if cause := context.Cause(gpuCtx); cause != nil {
			if cause == context.DeadlineExceeded {
				return false, "gpu_time_budget"
			}
			return false, "gpu_lease_lost"
		}
		return false, "gpu_encode_failed"
	}
	return true, ""
}

// Both the self-test and real encodes use the same selected card and
// minimum free memory. Never mutate the settings shared by the other slot.
func (c settings) gpuDevice(ctx context.Context, directory string) (*resourceSettings, error) {
	choice := *c.Shared
	if c.local != nil && c.local.Device < 0 {
		choice.device = selectGPU(readAdapters(ctx))
	}
	if choice.GPUFreeMiB > 0 {
		data, err := c.runTool(ctx, directory, "/usr/bin/nvidia-smi", 128, "-i", strconv.Itoa(choice.device), "--query-gpu=memory.free", "--format=csv,noheader,nounits")
		free, parseErr := strconv.Atoi(strings.TrimSpace(string(data)))
		if err != nil || parseErr != nil || free < choice.GPUFreeMiB {
			return nil, fault("gpu_memory_unavailable")
		}
	}
	return &choice, nil
}

func selectGPU(cards []adapterSample) int {
	id := 0
	var best int64 = -1
	for _, card := range cards {
		if card.Total != nil && card.Used != nil && *card.Total-*card.Used > best {
			id, best = card.Index, *card.Total-*card.Used
		}
	}
	return id
}

func minTime(a, b time.Time) time.Time {
	if a.Before(b) {
		return a
	}
	return b
}

func (c settings) videoTimeline(ctx context.Context, directory, path string) (string, []int64, error) {
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	args := []string{"-v", "error", "-select_streams", "v:0", "-show_packets",
		"-show_entries", "stream=time_base:packet=pts", "-of", "json"}
	args = append(args, movInput(path)...)
	output, err := c.runTool(ctx, directory, c.FFprobe, 24<<20, args...)
	if err != nil {
		return "", nil, err
	}
	var report struct {
		Streams []struct {
			Clock string `json:"time_base"`
		} `json:"streams"`
		Packets []struct {
			PTS *int64 `json:"pts"`
		} `json:"packets"`
	}
	if json.Unmarshal(output, &report) != nil || len(report.Streams) != 1 || len(report.Packets) == 0 {
		return "", nil, fault("gpu_timeline_unavailable")
	}
	times := make([]int64, 0, len(report.Packets))
	for _, packet := range report.Packets {
		if packet.PTS == nil {
			return "", nil, fault("gpu_timeline_unavailable")
		}
		times = append(times, *packet.PTS)
	}
	slices.Sort(times)
	return report.Streams[0].Clock, times, nil
}

func (c settings) validateTimeline(ctx context.Context, directory, input, output string, picture picturePlan) error {
	sourceClock, source := picture.nv.clock, picture.nv.pts
	if len(source) == 0 {
		var err error
		sourceClock, source, err = c.videoTimeline(ctx, directory, input)
		if err != nil {
			return fault("gpu_timeline_unavailable")
		}
	}
	clock, pts, err := c.videoTimeline(ctx, directory, output)
	if err != nil || fraction(clock, "/") <= 0 || fraction(sourceClock, "/") <= 0 {
		return fault("gpu_timeline_unavailable")
	}
	if clock != sourceClock {
		return fault("gpu_timebase_differs")
	}
	if !timelineMatches(sourceClock, source, clock, pts, picture.maxFPS) {
		return fault("gpu_timeline_differs")
	}
	return nil
}

func timelineMatches(sourceClock string, source []int64, candidateClock string, candidate []int64, maxFPS int) bool {
	if sourceClock != candidateClock || len(source) == 0 {
		return false
	}
	if maxFPS == 0 {
		return slices.Equal(source, candidate)
	}
	unit := fraction(sourceClock, "/")
	if unit <= 0 {
		return false
	}
	// Match the select expression used by both encoders, retaining the original PTS.
	start := source[0]
	if len(candidate) == 0 || candidate[0] != start {
		return false
	}
	index := 1
	last := 0.0
	for _, pts := range source[1:] {
		bucket := math.Floor(float64(pts-start)*unit*float64(maxFPS) + 0.25)
		if bucket > last {
			if index >= len(candidate) || candidate[index] != pts {
				return false
			}
			index++
			last = bucket
		}
	}
	return index == len(candidate)
}
