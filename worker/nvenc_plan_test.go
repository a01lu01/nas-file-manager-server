package main

import (
	"slices"
	"testing"
)

func TestNVIDIAClockRequiresExactPackets(t *testing.T) {
	for _, test := range []struct {
		clock       string
		pts         []int64
		cap         int
		base, scale string
	}{
		{"1/25000", []int64{0, 1000, 2000, 3000}, 30, "1:25", "25000"},
		{"1/90000", []int64{0, 3003, 6006}, 30, "1001:30000", "90000"},
		{"1/24000", []int64{0, 1001, 2002}, 0, "1001:24000", "24000"},
		{"1/25000", []int64{1, 1001, 2001}, 30, "", ""},
		{"1/25000", []int64{0, 1000, 2020, 3000}, 30, "", ""},
		{"1/25000", []int64{0, 500, 1000}, 30, "", ""},
		{"1/25000", []int64{0, 0, 0}, 30, "", ""},
		{"1/0", []int64{0, 1}, 0, "", ""},
		{"bogus", nil, 0, "", ""},
	} {
		b, s := exactFrameClock(test.clock, test.pts, int64(len(test.pts)), test.cap)
		if b != test.base || s != test.scale {
			t.Errorf("%v got %s %s", test, b, s)
		}
	}
	if b, _ := exactFrameClock("1/25000", []int64{0, 1000}, 3, 30); b != "" {
		t.Fatal("incomplete proof")
	}
	if timelineMatches("1/25000", []int64{0, 1000, 2000}, "1/25000", []int64{0, 1998, 2000}, 30) {
		t.Fatal("accepted 39.92ms shift")
	}
}

func TestNVIDIADevicePathAndRetry(t *testing.T) {
	track := streamReport{Type: "video", Codec: "h264", PixelFormat: "yuv420p", Width: 1920, Height: 1080}
	src := inspection{Streams: []streamReport{track}, TrackIndexes: []int{0}}
	p := picturePlan{width: 1280, height: 720, maxFPS: 30, resize: true}
	args := func() []string {
		return (settings{Threads: 8}).desktopGPUArgs("input", src, p, encodingProfile{Encoder: "libx264"}, "nvenc", "h264_nvenc", desktopGPUSettings{Preset: "p5", CQ: 34.5}, 1, 2048)
	}
	check := func(k, v string) {
		t.Helper()
		a := args()
		i := slices.Index(a, k)
		if i < 0 || a[i+1] != v {
			t.Fatalf("expected %s %s in %v", k, v, a)
		}
	}
	p.planNVENC(track, 3, "1/25000", []int64{0, 1000, 2000})
	for k, v := range map[string]string{"-hwaccel": "cuda", "-hwaccel_device": "1", "-gpu": "1", "-pix_fmt": "cuda", "-vf": "scale_cuda=1280:720:format=nv12", "-enc_time_base:v": "1:25", "-video_track_timescale": "25000", "-c:a": "copy", "-write_tmcd": "0"} {
		check(k, v)
	}
	if !p.compatibleRetry("gpu_encode_failed", true) || p.compatibleRetry("gpu_timeline_differs", true) {
		t.Fatal("retry limit")
	}
	check("-hwaccel", "none")
	check("-vf", "scale=1280:720")
	check("-c:v", "h264_nvenc")
	p.planNVENC(track, 3, "1/25000", []int64{0, 1000, 2100})
	check("-hwaccel", "none")
	check("-enc_time_base:v", "demux")
	check("-vf", p.filter())
	for _, why := range []string{"gpu_timeline_unavailable", "gpu_memory_unavailable", "gpu_backend_not_allowed", "gpu_lease_lost", "gpu_time_budget", "gpu_busy", "gpu_layout_differs", "gpu_validation_failed"} {
		if p.compatibleRetry(why, true) {
			t.Fatal(why)
		}
	}
	if !p.compatibleRetry("gpu_timeline_differs", true) || p.compatibleRetry("gpu_timebase_differs", true) {
		t.Fatal("unbounded retry")
	}
	check("-bf", "0")
}
