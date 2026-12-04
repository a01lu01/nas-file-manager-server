package main

import (
	"bytes"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"testing"
)

func TestCourseProfileWithHDDMediaFixtures(t *testing.T) {
	fixtures := os.Getenv("NFM_WORKER_COURSE_FIXTURE_DIR")
	if fixtures == "" {
		t.Skip("runs on the media host with generated course-profile fixtures")
	}
	conf, err := readSettings("config.example.json")
	if err != nil {
		t.Fatal(err)
	}
	conf.Directory = t.TempDir()
	work, err := openWorkArea(conf)
	if err != nil {
		t.Fatal(err)
	}
	defer work.close()
	if err := conf.checkTools(t.Context()); err != nil {
		t.Fatal(err)
	}
	profile, err := conf.selectProfile("course-avc")
	if err != nil {
		t.Fatal(err)
	}
	jitter := filepath.Join(conf.Directory, "timestamp-jitter.mov")
	// Shift alternating frames by one 90 kHz clock tick. Their average
	// cadence is still 30 fps, but individual intervals straddle 1/30 s.
	args := []string{"-hide_banner", "-nostdin", "-v", "error", "-n", "-filter_threads", "4",
		"-f", "lavfi", "-i", "testsrc2=size=960x540:rate=30",
		"-f", "lavfi", "-i", "sine=frequency=440:sample_rate=48000",
		"-t", "4", "-vf", `settb=1/90000,setpts=PTS-mod(N\,2),scale=out_range=full`, "-fps_mode", "passthrough",
		"-enc_time_base:v", "1:90000", "-video_track_timescale", "90000",
		"-c:v", "libx264", "-preset", "ultrafast", "-threads:v", "4", "-crf", "15",
		"-pix_fmt", "yuvj420p", "-color_range:v", "pc", "-c:a", "aac", "-b:a", "128k", jitter}
	if _, err := conf.runTool(t.Context(), conf.Directory, conf.FFmpeg, 1024, args...); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name                 string
		width, height        int
		sourceFrames, frames int64
		rotation             float64
		gap                  bool
	}{
		{"wide", 1920, 1080, 240, 120, 0, false},
		{"portrait", 1080, 1920, 240, 120, 0, false},
		{"rotation", 1920, 1080, 240, 120, 90, false},
		{"small", 960, 540, 96, 96, 0, false},
		{"vfr", 1920, 1080, 194, 97, 0, true},
		{"timestamp-jitter", 960, 540, 120, 120, 0, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(fixtures, tc.name+".mov")
			if tc.name == "timestamp-jitter" {
				path = jitter
			}
			out, err := work.encodeTrial(t.Context(), path, profile)
			if err != nil || len(out.Observations) != 0 {
				t.Fatal(out.Observations, err)
			}
			video := videoStream(out.Candidate)
			averageFPS := fraction(video.FrameRate, "/")
			if video.Width != tc.width || video.Height != tc.height ||
				out.Source.DecodedFrames != tc.sourceFrames || out.Candidate.DecodedFrames != tc.frames ||
				len(out.Candidate.Streams) != 2 || out.Candidate.Streams[1].Codec != "aac" || len(out.Quality) != 3 ||
				averageFPS <= 0 || averageFPS > 30.001 {
				t.Fatal(video, out.Source.DecodedFrames, out.Candidate.DecodedFrames, out.Candidate.Streams, out.Quality)
			}
			if tc.rotation != 0 && (len(video.SideData) != 1 || video.SideData[0].Rotation == nil ||
				*video.SideData[0].Rotation != tc.rotation) {
				t.Fatal("portrait rotation changed", video.SideData)
			}
			if tc.name == "timestamp-jitter" && (video.PixelFormat != "yuvj420p" || video.ColorRange != "pc") {
				t.Fatal("full-range SDR lost its range", video)
			}
			checkCourseFrameTimestamps(t, conf, out.SamplePath, tc.frames, tc.gap)
		})
	}
}

func checkCourseFrameTimestamps(t *testing.T, conf settings, filename string, count int64, hasGap bool) {
	t.Helper()
	args := []string{"-v", "error", "-threads", "4", "-select_streams", "v:0", "-show_frames",
		"-show_entries", "frame=best_effort_timestamp_time,key_frame", "-of", "json"}
	data, err := conf.runTool(t.Context(), conf.Directory, conf.FFprobe, maxJSONBytes, append(args, movInput(filename)...)...)
	if err != nil {
		t.Fatal(err)
	}
	var probe struct {
		Frames []struct {
			PTS      string `json:"best_effort_timestamp_time"`
			KeyFrame int    `json:"key_frame"`
		} `json:"frames"`
	}
	if err := decodeLimited(bytes.NewReader(data), &probe); err != nil || int64(len(probe.Frames)) != count {
		t.Fatal("missing source-aligned output timestamps", len(probe.Frames), err)
	}
	last := math.Inf(-1)
	first := 0.0
	lastSlot := -1
	var gap, keyAroundTwoSeconds bool
	for i, frame := range probe.Frames {
		pts, err := strconv.ParseFloat(frame.PTS, 64)
		interval := pts - last
		if i == 0 {
			first = pts
		}
		slot := int(math.Floor((pts-first)*30 + 0.25))
		if err != nil || !(interval > 0) || slot <= lastSlot {
			t.Fatal("a frame interval was used twice or timestamps are invalid", i, pts, interval, err)
		}
		gap = gap || i > 0 && interval > 0.7
		keyAroundTwoSeconds = keyAroundTwoSeconds || frame.KeyFrame == 1 && pts >= 2 && pts <= 2.3
		last = pts
		lastSlot = slot
	}
	if gap != hasGap || !keyAroundTwoSeconds {
		t.Fatal("unexpected VFR gap or missing keyframe near 2s", gap, keyAroundTwoSeconds)
	}
}
