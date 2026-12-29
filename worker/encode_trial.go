package main

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

type qualityWindow struct {
	StartSeconds float64  `json:"start_seconds"`
	Frames       int      `json:"frames"`
	PSNR         *float64 `json:"psnr_db,omitempty"`
}

type trialResult struct {
	Status       string          `json:"status"`
	ReportPath   string          `json:"report_path"`
	SamplePath   string          `json:"sample_path"`
	SourceBytes  int64           `json:"source_bytes"`
	OutputBytes  int64           `json:"output_bytes"`
	SourceSHA    string          `json:"source_sha256"`
	OutputSHA    string          `json:"candidate_sha256"`
	CRF          int             `json:"crf"`
	Profile      selectedProfile `json:"encoding_profile"`
	EncodeMS     int64           `json:"encode_ms"`
	TotalMS      int64           `json:"total_ms"`
	Source       inspection      `json:"source"`
	Candidate    inspection      `json:"candidate"`
	Quality      []qualityWindow `json:"quality_windows"`
	Observations []string        `json:"observations"`
	Execution    encodeExecution `json:"encoding_execution,omitzero"`
}

func digestTrialFile(ctx context.Context, name string) (os.FileInfo, string, error) {
	file, err := openNoFollow(name, os.O_RDONLY, 0)
	if err != nil {
		return nil, "", fault("sample_unavailable")
	}
	defer file.Close()
	before, err := file.Stat()
	if err != nil || !before.Mode().IsRegular() || before.Size() < 1 {
		return nil, "", fault("sample_unavailable")
	}
	hash := sha256.New()
	n, err := io.CopyBuffer(hash, interruptibleReader{ctx, io.LimitReader(file, before.Size())}, make([]byte, 256<<10))
	if err != nil {
		return nil, "", err
	}
	after, err := os.Lstat(name)
	if err != nil || n != before.Size() || !os.SameFile(after, before) || !after.ModTime().Equal(before.ModTime()) || after.Size() != before.Size() {
		return nil, "", fault("source_changed")
	}
	return before, hex.EncodeToString(hash.Sum(nil)), nil
}

func isIgnorableTimecodeTrack(track streamReport) bool {
	return track.Type == "data" && strings.EqualFold(track.CodecTag, "tmcd")
}

func trialCompatible(media inspection) bool {
	video := 0
	for _, track := range media.Streams {
		switch track.Type {
		case "video":
			video++
			if track.Disposition.AttachedPicture != 0 || (track.PixelFormat != "yuv420p" && track.PixelFormat != "yuvj420p") ||
				track.Width < 2 || track.Height < 2 ||
				track.Width%2 != 0 || track.Height%2 != 0 || (track.Codec != "h264" && track.Codec != "hevc") ||
				(track.FieldOrder != "" && track.FieldOrder != "unknown" && track.FieldOrder != "progressive") ||
				track.Transfer == "smpte2084" || track.Transfer == "arib-std-b67" || track.Primaries == "bt2020" {
				return false
			}
			for _, side := range track.SideData {
				if side.Type != "Display Matrix" || side.Rotation == nil || math.Mod(*side.Rotation, 90) != 0 {
					return false
				}
			}
		case "audio":
			if track.Codec != "aac" {
				return false
			}
		case "data":
			if !isIgnorableTimecodeTrack(track) {
				return false
			}
		default:
			return false
		}
	}
	return video == 1
}

func sameTrialLayout(before, after inspection, picture picturePlan) bool {
	rotation := func(track streamReport) float64 {
		for _, side := range track.SideData {
			if side.Rotation != nil {
				return math.Mod(*side.Rotation+360, 360)
			}
		}
		return 0
	}
	index := 0
	for _, old := range before.Streams {
		if isIgnorableTimecodeTrack(old) {
			continue
		}
		if index >= len(after.Streams) {
			return false
		}
		current := after.Streams[index]
		index++
		geometry := picturePlan{}
		if old.Type == "video" {
			geometry = picture
		}
		if old.Type != current.Type || old.Type == "audio" && old.Codec != current.Codec ||
			!geometry.matchesGeometry(old, current) ||
			rotation(old) != rotation(current) || old.Channels != current.Channels ||
			old.Layout != current.Layout || old.SampleRate != current.SampleRate ||
			old.Primaries != current.Primaries || old.ColorSpace != current.ColorSpace ||
			old.Transfer != current.Transfer || old.ColorRange != current.ColorRange {
			return false
		}
		for _, pair := range [][2]string{{old.StartTime, current.StartTime}, {old.Duration, current.Duration}} {
			a, aErr := strconv.ParseFloat(pair[0], 64)
			b, bErr := strconv.ParseFloat(pair[1], 64)
			if (aErr != nil) != (bErr != nil) || math.Abs(a-b) > 0.120 {
				return false
			}
		}
	}
	return index == len(after.Streams)
}

func (c settings) trialQuality(ctx context.Context, dir, source, candidate string, seconds float64, picture picturePlan) ([]qualityWindow, error) {
	if seconds <= 0 || math.IsNaN(seconds) || math.IsInf(seconds, 0) {
		return nil, fault("duration_unavailable")
	}
	windows := []float64{0}
	if seconds >= 4 {
		windows = []float64{seconds * 0.15, seconds * 0.50, min(seconds-1, seconds*0.85)}
	}
	results := make([]qualityWindow, 0, len(windows))
	threads := strconv.Itoa(c.Threads)
	timestamps, sync := "settb=AVTB,setpts=PTS-STARTPTS", ""
	if picture.maxFPS > 0 {
		// Both seeks share a time origin. Keep the offset within the window
		// so a dropped frame at its start cannot shift the entire comparison.
		timestamps, sync = "settb=AVTB", ":ts_sync_mode=nearest"
	}
	reference := timestamps
	if scale := picture.scaleFilter(); scale != "" {
		reference = scale + "," + reference
	}
	filter := "[0:v]" + timestamps + "[a];[1:v]" + reference + "[b];" +
		"[a][b]psnr=stats_file=-:shortest=1:repeatlast=0" + sync + "[quality]"
	for _, begin := range windows {
		args := []string{"-hide_banner", "-nostdin", "-v", "error", "-xerror", "-filter_complex_threads", threads}
		for _, name := range []string{candidate, source} {
			args = append(args, "-hwaccel", "none", "-noautorotate", "-threads", threads,
				"-ss", fmt.Sprintf("%.3f", begin), "-t", "1")
			args = append(args, movInput(name)...)
		}
		args = append(args, "-filter_complex", filter, "-map", "[quality]", "-an", "-f", "null", "-")
		sampleCtx, cancel := context.WithTimeout(ctx, 45*time.Second)
		out, err := c.runTool(sampleCtx, dir, c.FFmpeg, maxJSONBytes, args...)
		cancel()
		if err != nil {
			return nil, err
		}
		sample := qualityWindow{StartSeconds: begin}
		var mse float64
		for _, token := range strings.Fields(string(out)) {
			value, ok := strings.CutPrefix(token, "mse_avg:")
			if !ok {
				continue
			}
			n, err := strconv.ParseFloat(value, 64)
			if err != nil || n < 0 || math.IsNaN(n) || math.IsInf(n, 0) {
				return nil, fault("quality_sample_invalid")
			}
			sample.Frames++
			mse += n
		}
		if sample.Frames == 0 {
			return nil, fault("quality_sample_empty")
		}
		if mse > 0 {
			value := 10 * math.Log10(255*255*float64(sample.Frames)/mse)
			sample.PSNR = &value
		}
		results = append(results, sample)
	}
	return results, nil
}

func (w *workArea) encodeTrial(ctx context.Context, input string, profile selectedProfile) (trialResult, error) {
	target, err := filepath.Abs(input)
	if err != nil || input == "" {
		return trialResult{}, fault("trial_parameters_invalid")
	}
	var mediaType string
	switch strings.ToLower(filepath.Ext(target)) {
	case ".mp4", ".m4v":
		mediaType = "video/mp4"
	case ".mov":
		mediaType = "video/quicktime"
	default:
		return trialResult{}, fault("probe_container_unsupported")
	}
	before, sourceDigest, err := digestTrialFile(ctx, target)
	if err != nil {
		return trialResult{}, err
	}
	used, err := w.used()
	if err != nil {
		return trialResult{}, err
	}
	if before.Size() > w.c.Quota-(4<<20) {
		return trialResult{}, fault("workspace_quota")
	}
	if err := w.reserve(before.Size()+(4<<20), used); err != nil {
		return trialResult{}, err
	}
	var token [16]byte
	if _, err := rand.Read(token[:]); err != nil {
		return trialResult{}, err
	}
	relative := filepath.Join("trial-" + hex.EncodeToString(token[:]))
	if err := w.root.Mkdir(relative, 0o700); err != nil {
		return trialResult{}, err
	}
	dir, err := w.root.OpenRoot(relative)
	if err != nil {
		return trialResult{}, err
	}
	defer dir.Close()
	out, err := w.encodeInto(ctx, dir, target, mediaType, before, sourceDigest, profile)
	if err != nil {
		return trialResult{}, err
	}
	out.ReportPath = filepath.Join(dir.Name(), "report.json")
	if err := writeState(dir, "report.json", out); err != nil {
		return trialResult{}, err
	}
	return out, nil
}

func (w *workArea) prepareEncoding(ctx context.Context, path, target, mediaType string, profile encodingProfile) (inspection, picturePlan, error) {
	tools, release, err := w.cpuTools(ctx)
	if err != nil {
		return inspection{}, picturePlan{}, err
	}
	defer release()
	source, err := tools.probe(ctx, path, target, mediaType)
	if err != nil {
		return source, picturePlan{}, err
	}
	if !trialCompatible(source) {
		return source, picturePlan{}, fault("trial_profile_unsupported")
	}
	picture, err := planPicture(videoStream(source), profile)
	if err != nil {
		return source, picturePlan{}, err
	}
	stage(ctx, "inspect")
	source, err = w.verifyInput(ctx, tools, path, target, source, profile)
	return source, picture, err
}

func (c settings) cpuEncodeArgs(target string, source inspection, picture picturePlan, p encodingProfile, maxBytes int64) []string {
	video := videoStream(source)
	threads := strconv.Itoa(c.Threads)
	encodeThreads := strconv.Itoa(c.effectiveEncodeThreads(p.Threads))
	args := []string{"-hide_banner", "-nostdin", "-v", "error", "-n", "-xerror", "-err_detect", "explode",
		"-hwaccel", "none", "-noautorotate", "-threads", threads, "-filter_threads", threads}
	args = append(args, movInput(target)...)
	for _, index := range source.TrackIndexes {
		args = append(args, "-map", "0:"+strconv.Itoa(index))
	}
	pixelFormat := "yuv420p"
	if video.PixelFormat == "yuvj420p" || video.ColorRange == "pc" {
		// Preserve the full-range SDR samples and signal their range in
		// the bitstream. Converting to the limited format would remap luma.
		pixelFormat = "yuvj420p"
		args = append(args, "-color_range:v", "pc")
	}
	// The MP4 muxer can create a new tmcd track from copied timecode tags.
	args = append(args, "-c:v", p.Encoder, "-preset", p.Preset, "-crf", strconv.Itoa(*p.CRF), "-threads:v", encodeThreads,
		"-pix_fmt", pixelFormat, "-fps_mode", "passthrough", "-c:a", "copy", "-dn", "-write_tmcd", "0", "-movflags", "+faststart",
	)
	if filter := picture.filter(); filter != "" {
		args = append(args, "-vf", filter)
	}
	if picture.maxFPS > 0 {
		// With a cap, the MP4's last frame should hold for at least one
		// output interval. Keep PTS and DTS, including reordering offsets.
		duration := fmt.Sprintf("setts=pts=PTS:dts=DTS:duration='max(DURATION,ceil(1/(%d*TB)))'", picture.maxFPS)
		args = append(args, "-enc_time_base:v", "demux", "-bsf:v", duration)
	}
	if p.KeyframeSeconds > 0 {
		args = append(args, "-force_key_frames:v", fmt.Sprintf("expr:gte(t,n_forced*%d)", p.KeyframeSeconds))
	}
	if p.Encoder == "libx265" {
		args = append(args, "-tag:v", "hvc1", "-x265-params", "pools="+encodeThreads)
	}
	return append(args, "-fs", strconv.FormatInt(maxBytes, 10), "-f", "mp4", "candidate.part")
}

func (w *workArea) cpuEncode(ctx context.Context, path, target string, source inspection, picture picturePlan, p encodingProfile, maxBytes int64) (time.Duration, error) {
	tools, release, err := w.cpuTools(ctx)
	if err != nil {
		return 0, err
	}
	defer release()
	args := tools.cpuEncodeArgs(target, source, picture, p, maxBytes)
	encode, cancel := context.WithTimeout(ctx, time.Duration(tools.DecodeLimitS)*time.Second)
	defer cancel()
	encodeStart := time.Now()
	err = tools.runEncoder(encode, path, tools.FFmpeg, "cpu", source.Format.Duration, args)
	return time.Since(encodeStart), err
}

func (w *workArea) inspectTrialOutput(ctx context.Context, path, target string, source inspection, picture picturePlan, profile encodingProfile, gpu bool) (inspection, []qualityWindow, error) {
	tools, release, err := w.cpuTools(ctx)
	if err != nil {
		return inspection{}, nil, err
	}
	defer release()
	stage(ctx, "verify")
	candidate, err := tools.probe(ctx, path, "candidate.part", "video/mp4")
	if err == nil {
		candidate, err = w.verifyInput(ctx, tools, path, "candidate.part", candidate, profile)
	}
	if err != nil {
		return candidate, nil, err
	}
	if gpu {
		switch {
		case !sameTrialLayout(source, candidate, picture):
			return candidate, nil, fault("gpu_layout_differs")
		case !picture.matchesFrameCount(source, candidate):
			return candidate, nil, fault("gpu_frame_count_differs")
		}
		if err := tools.validateTimeline(ctx, path, target, "candidate.part", picture); err != nil {
			return candidate, nil, err
		}
	}
	duration, _ := strconv.ParseFloat(source.Format.Duration, 64)
	quality, err := tools.trialQuality(ctx, path, target, "candidate.part", duration, picture)
	return candidate, quality, err
}

func clearPartialCandidate(dir *os.Root) error {
	info, err := dir.Lstat("candidate.part")
	switch {
	case os.IsNotExist(err):
		return nil
	case err != nil || !info.Mode().IsRegular() || !private(info, 0o600):
		return fault("workspace_unexpected_file")
	default:
		return dir.Remove("candidate.part")
	}
}

func (w *workArea) encodeInto(ctx context.Context, dir *os.Root, target, mediaType string, before os.FileInfo, sourceDigest string, profile selectedProfile) (trialResult, error) {
	start := time.Now()
	path := dir.Name()
	p := profile.Settings
	source, picture, err := w.prepareEncoding(ctx, path, target, mediaType, p)
	if err != nil {
		return trialResult{Source: source}, err
	}
	if _, err := w.free(); err != nil {
		return trialResult{}, err
	}
	w.planNVIDIA(ctx, path, target, source, &picture)
	gpuCtx, cancelGPU := w.gpuBudget(ctx)
	defer cancelGPU()
	var gpu bool
	var execution encodeExecution
	var fallback, firstIssue string
	var encodeTime, firstTime, retryTime time.Duration
	var candidate inspection
	var quality []qualityWindow
	local := w.c.local
	desktop := w.shared == nil && local != nil && local.DesktopGPU != nil
	allowFallback := !desktop || !local.DesktopGPU.Enabled || local.DesktopGPU.FallbackCPU
	for attempt := 0; attempt < 2; attempt++ {
		if cause := context.Cause(ctx); cause != nil {
			return trialResult{}, cause
		}
		attemptStart := time.Now()
		execution = encodeExecution{}
		switch {
		case desktop:
			gpu, execution, fallback = w.tryDesktopGPU(gpuCtx, path, target, source, picture, p, before.Size())
		case w.shared == nil:
			gpu, execution, fallback = w.tryDirectNVENC(gpuCtx, path, target, source, picture, p, before.Size())
		default:
			gpu, fallback = w.tryNVENC(gpuCtx, path, target, source, picture, p, before.Size())
			if gpu {
				execution = encodeExecution{Backend: "nvdec-nvenc", Version: "8.1.1", Preset: w.c.Shared.GPUPreset, GPUCQ: w.c.Shared.GPUCQ}
				execution.Decoder, execution.Filter, execution.Encoder = picture.pipeline(execution.Backend, "h264_nvenc")
				execution.Decoder = "NVDEC"
			}
		}
		encodeTime = time.Since(attemptStart)
		if gpu {
			candidate, quality, err = w.inspectTrialOutput(ctx, path, target, source, picture, p, true)
			if err != nil {
				gpu, fallback = false, "gpu_validation_failed"
				if code := codeOf(err); strings.HasPrefix(code, "gpu_") {
					fallback = code
				}
			}
		}
		if cause := context.Cause(ctx); cause != nil {
			return trialResult{}, cause
		}
		if attempt > 0 {
			retryTime = time.Since(attemptStart)
		}
		if gpu {
			break
		}
		if gpuCtx.Err() != nil && (fallback != "" || execution.Backend != "") {
			fallback = "gpu_time_budget"
		}
		if execution.Backend != "nvdec-nvenc" || !w.gpuAllowed(gpuCtx, "nvenc") || !picture.compatibleRetry(fallback, w.shared == nil) {
			break
		}
		if err := clearPartialCandidate(dir); err != nil {
			return trialResult{}, err
		}
		firstIssue, firstTime = fallback, time.Since(attemptStart)
	}
	cancelGPU()
	if !gpu {
		if cause := context.Cause(ctx); cause != nil {
			return trialResult{}, cause
		}
		if fallback != "" {
			if err := clearPartialCandidate(dir); err != nil {
				return trialResult{}, err
			}
			if !allowFallback {
				return trialResult{}, fault(fallback)
			}
		}
		execution = encodeExecution{Backend: "cpu", Version: canonicalToolVersion(w.c.ToolVersion), Fallback: fallback, Preset: p.Preset}
		execution.Decoder, execution.Filter, execution.Encoder = picture.pipeline("cpu", p.Encoder)
		traceFrom(ctx).update(func(a *activity) { a.Execution = execution })
		encodeTime, err = w.cpuEncode(ctx, path, target, source, picture, p, before.Size())
		if err != nil {
			return trialResult{}, err
		}
		candidate, quality, err = w.inspectTrialOutput(ctx, path, target, source, picture, p, false)
		if err != nil {
			return trialResult{}, err
		}
	}
	var observations = append([]string{}, compareMedia(source, candidate)...)
	if !sameTrialLayout(source, candidate, picture) {
		observations = append(observations, "media_layout_differs")
	}
	if !picture.matchesFrameCount(source, candidate) {
		observations = append(observations, "frame_count_differs")
	}
	current, digest, err := digestTrialFile(ctx, target)
	if cause := context.Cause(ctx); cause != nil {
		return trialResult{}, cause
	}
	if err != nil || !os.SameFile(current, before) || digest != sourceDigest {
		return trialResult{}, fault("source_changed")
	}
	output, sum, err := digestTrialFile(ctx, filepath.Join(path, "candidate.part"))
	if err != nil {
		return trialResult{}, err
	}
	if output.Size() >= before.Size() {
		observations = append(observations, "candidate_not_smaller")
	}
	if _, err := w.free(); err != nil {
		return trialResult{}, err
	}
	content, err := openRegular(dir, "candidate.part", os.O_RDWR)
	if err != nil {
		return trialResult{}, err
	}
	syncErr := content.Sync()
	if err := content.Close(); syncErr != nil || err != nil {
		return trialResult{}, fault("trial_sync_failed")
	}
	if cause := context.Cause(ctx); cause != nil {
		return trialResult{}, cause
	}
	if err := dir.Rename("candidate.part", "candidate.mp4"); err != nil {
		return trialResult{}, err
	}
	out := trialResult{Status: "trial_ready_for_review",
		SamplePath: filepath.Join(path, "candidate.mp4"), SourceBytes: before.Size(), OutputBytes: output.Size(),
		SourceSHA: sourceDigest, OutputSHA: sum, CRF: *p.CRF, Profile: profile, EncodeMS: encodeTime.Milliseconds(),
		TotalMS: time.Since(start).Milliseconds(), Source: source, Candidate: candidate, Quality: quality, Observations: observations}
	if w.shared != nil || w.node.managed() {
		execution.OriginalCheck, execution.OutputCheck = source.verification, candidate.verification
		execution.Retry, execution.FirstIssue = picture.nv.retry, firstIssue
		execution.FirstMS, execution.RetryMS = firstTime.Milliseconds(), retryTime.Milliseconds()
		if encodeTime.Milliseconds() > 0 && candidate.DecodedFrames > 0 {
			execution.FPS = math.Round(10*float64(candidate.DecodedFrames)/encodeTime.Seconds()) / 10
		}
		out.Execution = execution
	}
	return out, nil
}
