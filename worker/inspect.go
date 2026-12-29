package main

import (
	"bytes"
	"context"
	"io"
	"math"
	"strconv"
	"strings"
	"time"
)

type boundedOutput struct {
	buffer bytes.Buffer
	limit  int
}

func (b *boundedOutput) Write(p []byte) (int, error) {
	if b.buffer.Len()+len(p) > b.limit {
		return 0, fault("tool_output_limit")
	}
	return b.buffer.Write(p)
}

func (c settings) runTool(ctx context.Context, directory, program string, limit int, args ...string) ([]byte, error) {
	out := &boundedOutput{limit: limit}
	var stdout io.Writer = out
	if c.progressSink != nil {
		stdout = c.progressSink
	}
	if err := c.runToolProcess(ctx, directory, program, stdout, args...); err != nil {
		if ctx.Err() != nil {
			return nil, context.Cause(ctx)
		}
		return nil, fault("tool_failed")
	}
	return out.buffer.Bytes(), nil
}

// canonicalToolVersion 将第三方静态构建的 FFmpeg 版本串规范化为满足服务端白名单 ^[A-Za-z0-9.+_~:-]{1,80}$ 的安全标识。
// 例如 macOS Martin Riedl 静态包输出的 "9.1-https://www.martin-riedl.de" 会规范化为 "9.1-www.martin-riedl.de"；
// 标准发行版串（如 "6.1.1-3ubuntu5"、"8.1.1"）保持原样不变。
func canonicalToolVersion(raw string) string {
	s := strings.TrimSpace(raw)
	s = strings.ReplaceAll(s, "https://", "")
	s = strings.ReplaceAll(s, "http://", "")
	var b strings.Builder
	b.Grow(min(len(s), 80))
	prevDash := false
	for _, r := range s {
		allowed := (r >= 'A' && r <= 'Z') ||
			(r >= 'a' && r <= 'z') ||
			(r >= '0' && r <= '9') ||
			r == '.' || r == '+' || r == '_' || r == '~' || r == ':' || r == '-'
		if allowed {
			if r == '-' {
				if prevDash {
					continue
				}
				prevDash = true
			} else {
				prevDash = false
			}
			b.WriteRune(r)
		} else if !prevDash {
			b.WriteByte('-')
			prevDash = true
		}
		if b.Len() >= 80 {
			break
		}
	}
	return strings.Trim(b.String(), "-")
}

func (c settings) checkTools(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	if err := c.checkContainer(ctx); err != nil {
		return err
	}
	for _, tool := range []struct{ name, path string }{{"ffmpeg", c.FFmpeg}, {"ffprobe", c.FFprobe}} {
		out, err := c.runTool(ctx, c.Directory, tool.path, 16<<10, "-version")
		if err != nil {
			return fault(tool.name + "_unavailable")
		}
		line, _, _ := strings.Cut(string(out), "\n")
		if !strings.HasPrefix(line, tool.name+" version "+c.ToolVersion+" ") {
			return fault(tool.name + "_version_mismatch")
		}
	}
	return nil
}

type streamReport struct {
	Index       int    `json:"index"`
	Type        string `json:"codec_type"`
	Codec       string `json:"codec_name"`
	CodecTag    string `json:"codec_tag_string,omitempty"`
	Width       int    `json:"width,omitempty"`
	Height      int    `json:"height,omitempty"`
	Ratio       string `json:"sample_aspect_ratio,omitempty"`
	PixelFormat string `json:"pix_fmt,omitempty"`
	FrameCount  string `json:"nb_frames,omitempty"`
	FrameRate   string `json:"avg_frame_rate,omitempty"`
	NominalRate string `json:"r_frame_rate,omitempty"`
	FieldOrder  string `json:"field_order,omitempty"`
	Channels    int    `json:"channels,omitempty"`
	Layout      string `json:"channel_layout,omitempty"`
	SampleRate  string `json:"sample_rate,omitempty"`
	StartTime   string `json:"start_time,omitempty"`
	Duration    string `json:"duration,omitempty"`
	ColorSpace  string `json:"color_space,omitempty"`
	Primaries   string `json:"color_primaries,omitempty"`
	Transfer    string `json:"color_transfer,omitempty"`
	ColorRange  string `json:"color_range,omitempty"`
	Disposition struct {
		AttachedPicture int `json:"attached_pic"`
	} `json:"disposition"`
	SideData []struct {
		Type     string   `json:"side_data_type,omitempty"`
		Rotation *float64 `json:"rotation,omitempty"`
	} `json:"side_data_list,omitempty"`
}

type inspection struct {
	verification decodeRecord
	Format       struct {
		Name      string `json:"format_name"`
		Duration  string `json:"duration,omitempty"`
		StartTime string `json:"start_time,omitempty"`
	} `json:"format"`
	Streams       []streamReport `json:"streams"`
	TrackIndexes  []int          `json:"decoded_track_indexes"`
	DecodedFrames int64          `json:"decoded_video_frames"`
	DecodedTimeUS int64          `json:"decoded_time_us"`
}

const probeFields = "format=format_name,duration,start_time:" +
	"stream=index,codec_type,codec_name,codec_tag_string,width,height,sample_aspect_ratio,pix_fmt,nb_frames,avg_frame_rate,r_frame_rate,field_order," +
	"channels,channel_layout,sample_rate,start_time,duration,color_space,color_primaries,color_transfer,color_range:" +
	"stream_side_data=side_data_type,rotation:stream_disposition=attached_pic"

func movInput(name string) []string {
	return []string{"-protocol_whitelist", "file", "-f", "mov", "-enable_drefs", "0",
		"-use_absolute_path", "0", "-i", name}
}

func (c settings) inspect(ctx context.Context, directory, name, mediaType string) (inspection, error) {
	result, err := c.probe(ctx, directory, name, mediaType)
	if err != nil {
		return result, err
	}
	return c.decode(ctx, directory, name, result)
}

func (c settings) probe(ctx context.Context, directory, name, mediaType string) (inspection, error) {
	var result inspection
	switch mediaType {
	case "video/quicktime", "video/mp4", "video/x-m4v":
	default:
		return result, fault("probe_container_unsupported")
	}
	probeCtx, cancelProbe := context.WithTimeout(ctx, 30*time.Second)
	probeArgs := []string{"-v", "error", "-show_entries", probeFields, "-of", "json"}
	out, err := c.runTool(probeCtx, directory, c.FFprobe, maxJSONBytes, append(probeArgs, movInput(name)...)...)
	cancelProbe()
	if err != nil {
		if ctx.Err() != nil {
			return result, context.Cause(ctx)
		}
		return result, fault("probe_failed")
	}
	if err := decodeLimited(bytes.NewReader(out), &result); err != nil || len(result.Streams) > 32 {
		return result, fault("probe_invalid")
	}
	video := 0
	for _, stream := range result.Streams {
		if stream.Type == "video" && stream.Disposition.AttachedPicture == 0 {
			video++
			result.TrackIndexes = append(result.TrackIndexes, stream.Index)
		}
		if stream.Type == "audio" {
			if stream.Codec == "" || stream.Codec == "unknown" {
				return result, fault("audio_codec_unsupported")
			}
			result.TrackIndexes = append(result.TrackIndexes, stream.Index)
		}
	}
	if video == 0 {
		return result, fault("video_track_missing")
	}
	return result, nil
}

func (c settings) decode(ctx context.Context, directory, name string, result inspection) (inspection, error) {
	decodeCtx, cancelDecode := context.WithTimeout(ctx, time.Duration(c.DecodeLimitS)*time.Second)
	defer cancelDecode()
	return c.decodePass(decodeCtx, directory, name, result, -1)
}

func (c settings) decodeArgs(name string, result inspection, device int) []string {
	threads := strconv.Itoa(c.Threads)
	args := []string{"-hide_banner", "-nostdin", "-v", "error", "-xerror", "-err_detect", "explode",
		"-threads", threads, "-filter_threads", threads}
	if device >= 0 {
		args = append(args, "-noautorotate", "-hwaccel", "cuda", "-hwaccel_device", strconv.Itoa(device),
			"-hwaccel_output_format", "cuda", "-threads:v", "1")
	} else {
		args = append(args, "-hwaccel", "none")
	}
	args = append(args, movInput(name)...)
	for _, index := range result.TrackIndexes {
		args = append(args, "-map", "0:"+strconv.Itoa(index))
	}
	if device >= 0 {
		args = append(args, "-fps_mode", "passthrough", "-c:v", "wrapped_avframe", "-pix_fmt", "+cuda")
	}
	return append(args, "-max_error_rate", "0", "-nostats", "-stats_period", "60", "-progress", "pipe:1", "-f", "null", "-")
}

func (c settings) decodePass(decodeCtx context.Context, directory, name string, result inspection, device int) (inspection, error) {
	args := c.decodeArgs(name, result, device)
	progress, err := c.runTool(decodeCtx, directory, c.FFmpeg, 512<<10, args...)
	if err != nil {
		if decodeCtx.Err() != nil {
			return result, context.Cause(decodeCtx)
		}
		return result, fault("decode_failed")
	}
	finished := false
	for line := range strings.SplitSeq(string(progress), "\n") {
		key, value, _ := strings.Cut(line, "=")
		switch key {
		case "frame":
			result.DecodedFrames, _ = strconv.ParseInt(strings.TrimSpace(value), 10, 64)
		case "out_time_us":
			result.DecodedTimeUS, _ = strconv.ParseInt(strings.TrimSpace(value), 10, 64)
		case "progress":
			finished = value == "end"
		}
	}
	if !finished || result.DecodedFrames < 1 || result.DecodedTimeUS < 1 {
		return result, fault("decode_incomplete")
	}
	return result, nil
}

func compareMedia(source, candidate inspection) []string {
	var flags []string
	a, aErr := strconv.ParseFloat(source.Format.Duration, 64)
	b, bErr := strconv.ParseFloat(candidate.Format.Duration, 64)
	if aErr != nil || bErr != nil || a <= 0 || b <= 0 || math.IsNaN(a) || math.IsNaN(b) || math.IsInf(a, 0) || math.IsInf(b, 0) {
		flags = append(flags, "duration_unavailable")
	} else {
		if math.Abs(a-b) > 0.5 {
			flags = append(flags, "duration_differs")
		}
		if a-float64(source.DecodedTimeUS)/1e6 > 0.5 || b-float64(candidate.DecodedTimeUS)/1e6 > 0.5 {
			flags = append(flags, "decoded_duration_short")
		}
	}
	count := func(probe inspection, kind string) int {
		num := 0
		for _, stream := range probe.Streams {
			if stream.Type == kind && stream.Disposition.AttachedPicture == 0 {
				num++
			}
		}
		return num
	}
	for _, kind := range []string{"video", "audio", "subtitle"} {
		if count(source, kind) != count(candidate, kind) {
			flags = append(flags, kind+"_track_count_differs")
		}
	}
	return flags
}
