package main

import (
	"context"
	"slices"
	"testing"
)

func TestDesktopGPUHelpersAndArgs(t *testing.T) {
	if hardwareBackendOfEncoder("h264_videotoolbox") != "videotoolbox" ||
		hardwareBackendOfEncoder("hevc_nvenc") != "nvenc" ||
		hardwareBackendOfEncoder("h264_qsv") != "qsv" ||
		hardwareBackendOfEncoder("hevc_amf") != "amf" ||
		hardwareBackendOfEncoder("libx264") != "" {
		t.Fatal("unexpected backend mapping")
	}
	if videoToolboxQuality(1) != 95 || videoToolboxQuality(51) != 25 || videoToolboxQuality(26) <= videoToolboxQuality(35) {
		t.Fatalf("unexpected videotoolbox quality curve: q1=%d q26=%d q35=%d q51=%d",
			videoToolboxQuality(1), videoToolboxQuality(26), videoToolboxQuality(35), videoToolboxQuality(51))
	}

	c := settings{Threads: 4}
	source := inspection{
		Streams:      []streamReport{{Type: "video", Width: 1920, Height: 1080, PixelFormat: "yuv420p", ColorRange: "tv"}},
		TrackIndexes: []int{0},
	}
	picture := picturePlan{width: 1920, height: 1080}
	crf := 27

	cases := []struct {
		backend, encoder, profileEnc, wantFlag, wantVal string
	}{
		{"videotoolbox", "h264_videotoolbox", "libx264", "-allow_sw", "0"},
		{"videotoolbox", "hevc_videotoolbox", "libx265", "-tag:v", "hvc1"},
		{"nvenc", "h264_nvenc", "libx264", "-rc", "vbr"},
		{"qsv", "hevc_qsv", "libx265", "-global_quality", "24"},
		{"amf", "hevc_amf", "libx265", "-qp_i", "24"},
	}
	for _, tc := range cases {
		p := encodingProfile{Encoder: tc.profileEnc, Preset: "fast", CRF: &crf}
		cfg := desktopGPUSettings{Enabled: true, Backend: tc.backend, Device: 0, Quality: 24, Preset: "balanced", FallbackCPU: true}
		args := c.desktopGPUArgs("src.mov", source, picture, p, tc.backend, tc.encoder, cfg, 0, 100<<20)
		idx := slices.Index(args, tc.wantFlag)
		if idx < 0 || idx+1 >= len(args) || args[idx+1] != tc.wantVal {
			t.Errorf("%s/%s missing %s %s in %v", tc.backend, tc.encoder, tc.wantFlag, tc.wantVal, args)
		}
		if !slices.Contains(args, "-write_tmcd") || !slices.Contains(args, "+faststart") {
			t.Errorf("%s/%s missing safety mux flags in %v", tc.backend, tc.encoder, args)
		}
	}
}

func TestSelectDesktopGPUCapabilityAndFallback(t *testing.T) {
	w := testNodeWork(t, "managed")
	w.node.hwBackends = []string{"videotoolbox", "nvenc"}
	w.node.hwEncoders = []string{"h264_videotoolbox", "h264_nvenc"}
	crf := 27
	p := encodingProfile{Encoder: "libx264", Preset: "fast", CRF: &crf}

	// 旧 Server 未宣告 videotoolbox 能力位：即使 dispatch 仅列 cpu，仍允许本机用户开启的 VideoToolbox。
	ctxCPUOnly := context.WithValue(context.WithValue(t.Context(), cpuOnlyKey{}, true), allowedBackendsKey{}, []string{"cpu"})
	b, enc, why := w.selectDesktopGPU(ctxCPUOnly, p, desktopGPUSettings{Enabled: true, Backend: "auto", Quality: 26, Preset: "balanced"})
	if b != "videotoolbox" || enc != "h264_videotoolbox" || why != "" {
		t.Fatalf("expected local videotoolbox on legacy server, got b=%q enc=%q why=%q", b, enc, why)
	}

	// 新 Server 已宣告 videotoolbox 能力位但未放行该后端：严格遵守派发白名单。
	w.node.videotoolbox = true
	b, enc, why = w.selectDesktopGPU(ctxCPUOnly, p, desktopGPUSettings{Enabled: true, Backend: "videotoolbox", Quality: 26, Preset: "balanced"})
	if b != "" || enc != "" || why != "gpu_backend_not_allowed" {
		t.Fatalf("expected gpu_backend_not_allowed when server omits videotoolbox, got b=%q enc=%q why=%q", b, enc, why)
	}

	// 放行 videotoolbox 后允许执行。
	ctxVT := context.WithValue(t.Context(), allowedBackendsKey{}, []string{"cpu", "videotoolbox"})
	b, enc, why = w.selectDesktopGPU(ctxVT, p, desktopGPUSettings{Enabled: true, Backend: "videotoolbox", Quality: 26, Preset: "balanced"})
	if b != "videotoolbox" || enc != "h264_videotoolbox" || why != "" {
		t.Fatalf("expected videotoolbox allowed, got b=%q enc=%q why=%q", b, enc, why)
	}

	// 明确指定缺失后端返回 gpu_tool_unavailable。
	b, enc, why = w.selectDesktopGPU(ctxVT, p, desktopGPUSettings{Enabled: true, Backend: "amf", Quality: 26, Preset: "balanced"})
	if b != "" || enc != "" || why != "gpu_tool_unavailable" {
		t.Fatalf("expected gpu_tool_unavailable for missing amf, got b=%q enc=%q why=%q", b, enc, why)
	}
}
