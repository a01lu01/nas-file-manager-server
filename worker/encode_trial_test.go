package main

import (
	"encoding/json"
	"os/exec"
	"path/filepath"
	"slices"
	"testing"
)

func TestCPUEncodeUsesLocalThreadBudget(t *testing.T) {
	cases := []struct {
		name               string
		node, preset, want int
		shared             *resourceSettings
	}{
		{name: "new preset", node: 8, want: 8},
		{name: "old preset within budget", node: 8, preset: 3, want: 3},
		{name: "old preset above budget", node: 8, preset: 18, want: 8},
		{name: "shared resource default", node: 36, shared: &resourceSettings{}, want: 18},
		{name: "shared resource with lower node limit", node: 6, shared: &resourceSettings{}, want: 6},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c := settings{Threads: tc.node, Shared: tc.shared}
			if got := c.effectiveEncodeThreads(tc.preset); got != tc.want {
				t.Fatalf("encode threads = %d, want %d", got, tc.want)
			}
		})
	}
	crf := 27
	p := encodingProfile{Encoder: "libx265", Preset: "fast", CRF: &crf, Threads: 18}
	args := (settings{Threads: 8}).cpuEncodeArgs("source.mov", inspection{}, picturePlan{}, p, 10<<20)
	for key, want := range map[string]string{"-threads": "8", "-filter_threads": "8", "-threads:v": "8", "-x265-params": "pools=8"} {
		i := slices.Index(args, key)
		if i < 0 || i+1 >= len(args) || args[i+1] != want {
			t.Errorf("missing %s %s in %v", key, want, args)
		}
	}
}

func TestTrialAllowsOnlyQuickTimeTimecodeData(t *testing.T) {
	video := streamReport{Index: 0, Type: "video", Codec: "h264", Width: 640, Height: 360, PixelFormat: "yuv420p"}
	audio := streamReport{Index: 1, Type: "audio", Codec: "aac"}
	tmcd := streamReport{Index: 2, Type: "data", CodecTag: "tmcd"}
	source := inspection{Streams: []streamReport{video, audio, tmcd}, TrackIndexes: []int{0, 1}}
	candidate := inspection{Streams: []streamReport{video, audio}}
	if !trialCompatible(source) || !sameTrialLayout(source, candidate, picturePlan{}) {
		t.Fatal("a pure timecode track must not prevent encoding or layout verification")
	}
	for _, extra := range []streamReport{
		{Type: "data", CodecTag: "gpmd"},
		{Type: "data"},
		{Type: "subtitle", CodecTag: "tmcd"},
	} {
		info := inspection{Streams: []streamReport{video, audio, tmcd, extra}}
		if trialCompatible(info) {
			t.Fatalf("accepted unsupported track %+v", extra)
		}
	}
	if sameTrialLayout(source, inspection{Streams: []streamReport{video}}, picturePlan{}) {
		t.Fatal("missing audio must still be detected")
	}
	if sameTrialLayout(source, source, picturePlan{}) {
		t.Fatal("a candidate with a recreated timecode track must be detected")
	}
	crf, cq := 27, 24.0
	p := encodingProfile{Encoder: "libx264", Preset: "fast", CRF: &crf}
	for backend, args := range map[string][]string{
		"CPU":   (settings{Threads: 2}).cpuEncodeArgs("source.mov", source, picturePlan{}, p, 10<<20),
		"NVENC": nvencArgs("source.mov", source, picturePlan{}, p, &resourceSettings{GPUPreset: "p5", GPUCQ: &cq}, 10<<20),
	} {
		i := slices.Index(args, "-write_tmcd")
		if !slices.Contains(args, "-dn") || i < 0 || i+1 >= len(args) || args[i+1] != "0" {
			t.Fatalf("%s must omit timecode: %v", backend, args)
		}
	}
}

func TestCPUEncodeDropsTimecodeAndKeepsBothAudioTracks(t *testing.T) {
	ffmpeg, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("FFmpeg is unavailable")
	}
	ffprobe, err := exec.LookPath("ffprobe")
	if err != nil {
		t.Skip("ffprobe is unavailable")
	}
	dir := t.TempDir()
	run := func(program string, args ...string) []byte {
		t.Helper()
		cmd := exec.CommandContext(t.Context(), program, args...)
		cmd.Dir = dir
		data, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("%s: %v\n%s", filepath.Base(program), err, data)
		}
		return data
	}
	run(ffmpeg, "-hide_banner", "-nostdin", "-v", "error", "-f", "lavfi", "-i", "testsrc2=s=320x240:r=24:d=2",
		"-f", "lavfi", "-i", "sine=frequency=440:sample_rate=48000:d=2",
		"-f", "lavfi", "-i", "sine=frequency=660:sample_rate=48000:d=2",
		"-map", "0:v", "-map", "1:a", "-map", "2:a", "-c:v", "libx264", "-threads:v", "2", "-crf", "12",
		"-c:a", "aac", "-timecode", "01:02:03:00", "source.mov")
	probe := func(name string) inspection {
		t.Helper()
		var info inspection
		args := append([]string{"-v", "error", "-show_entries", probeFields, "-of", "json"}, movInput(name)...)
		if err := json.Unmarshal(run(ffprobe, args...), &info); err != nil {
			t.Fatal(err)
		}
		for _, track := range info.Streams {
			if track.Type == "video" || track.Type == "audio" {
				info.TrackIndexes = append(info.TrackIndexes, track.Index)
			}
		}
		return info
	}
	source := probe("source.mov")
	if len(source.Streams) != 4 || len(source.TrackIndexes) != 3 || !isIgnorableTimecodeTrack(source.Streams[3]) || !trialCompatible(source) {
		t.Fatalf("expected one video, two audio tracks and a timecode track: %+v", source)
	}
	crf := 27
	p := encodingProfile{Encoder: "libx264", Preset: "fast", CRF: &crf}
	run(ffmpeg, (settings{Threads: 2}).cpuEncodeArgs("source.mov", source, picturePlan{}, p, 10<<20)...)
	after := probe("candidate.part")
	if !sameTrialLayout(source, after, picturePlan{}) {
		t.Fatalf("unexpected candidate layout or timing: %+v", after)
	}
	audioHashes := func(name string) string {
		t.Helper()
		return string(run(ffmpeg, "-hide_banner", "-nostdin", "-v", "error", "-i", name,
			"-map", "0:a", "-c:a", "copy", "-f", "streamhash", "-hash", "sha256", "-"))
	}
	if audioHashes("source.mov") != audioHashes("candidate.part") {
		t.Fatal("candidate must preserve the audio packets for both tracks")
	}
}
