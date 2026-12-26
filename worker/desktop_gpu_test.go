package main

import (
	"context"
	"slices"
	"testing"
	"time"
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

	w.node.execution = true
	w.node.status = "ready"
	w.node.validUntil = time.Now().Add(time.Minute)
	w.node.identity.NodeID = testNode
	l := sampleLease()
	l.Check.Kind = "encoding"
	api := &apiClient{reportBackend: true, videotoolbox: true}
	for _, backends := range [][]string{nil, {}, {"cpu"}, {"cpu", "videotoolbox", "nvdec-nvenc", "qsv", "amf"}} {
		l.Dispatch = &assignment{NodeID: testNode, Backends: backends}
		for _, backend := range []string{"videotoolbox", "nvenc", "qsv", "amf"} {
			w.node.hwEncoders = []string{"h264_" + backend}
			w.node.hwBackends = []string{backend}
			for _, support := range []bool{false, true} {
				w.node.videotoolbox = support
				api.reportBackend = support
				for _, enabled := range []bool{false, true} {
					cfg := desktopGPUSettings{Enabled: enabled, Backend: backend}
					ctx := w.assignBackend(t.Context(), api, l)
					b, enc, why := w.selectDesktopGPU(ctx, p, cfg)
					want := support && enabled && slices.Contains(backends, desktopReportBackendName(backend))
					if (b == backend && enc == "h264_"+backend) != want || !want && (b != "" || enc != "") {
						t.Fatalf("cap=%t enabled=%t grant=%q backend=%s got %q/%q (%s)", support, enabled, backends, backend, b, enc, why)
					}
				}
			}
		}
	}
	ctx := w.assignBackend(t.Context(), api, l)
	w.node.videotoolbox = false
	if w.gpuAllowed(ctx, "videotoolbox") {
		t.Fatal("missing VT capability")
	}
	if w.gpuAllowed(w.assignBackend(ctx, api, lease{}), "nvenc") {
		t.Fatal("inherited permission")
	}
	cancelCtx, cancel := context.WithCancel(ctx)
	cancel()
	if w.gpuAllowed(cancelCtx, "nvenc") {
		t.Fatal("cancelled")
	}
	w.node.validUntil = time.Now()
	if w.gpuAllowed(ctx, "nvenc") {
		t.Fatal("expired")
	}
}

func TestLinuxGPUDualModeValidationAndPolicyView(t *testing.T) {
	initBaseline := func(w *workArea) {
		w.c.Rate = 24 << 20
		w.c.RangeBytes = 4 << 20
		w.c.DecodeLimitS = 14400
		w.c.FreeReserve = 1 << 30
		w.c.CacheHours = 24
	}
	// 1) 独立本机直连模式（w.shared == nil && w.node.nvenc == true）：允许开启 gpu 且不要求 Coordinate/Shared。
	wDirect := testNodeWork(t, "managed")
	initBaseline(wDirect)
	wDirect.node.nvenc = true
	wDirect.node.hwBackends = []string{"nvenc"}
	wDirect.node.hwEncoders = []string{"h264_nvenc", "hevc_nvenc"}
	if err := wDirect.loadPolicy(); err != nil {
		t.Fatal(err)
	}
	defer wDirect.policy.close()

	viewDirect := wDirect.policyView(t.Context())
	if !viewDirect.Acceleration || viewDirect.Shared || viewDirect.Coordinator {
		t.Fatalf("expected direct NVENC acceleration=true shared=false, got %+v", viewDirect)
	}
	directCfg := wDirect.defaults()
	directCfg.GPU = true
	directCfg.Coordinate = false
	directCfg.Preset = "p4"
	directCfg.CQ = 30.5
	if _, err := wDirect.validatePolicy(directCfg); err != nil {
		t.Fatalf("direct NVENC policy should validate without shared scheduler: %v", err)
	}
	// 参数生成应保留 p4 与小数 CQ 30.5。
	crf := 27
	source := inspection{
		Streams:      []streamReport{{Type: "video", Width: 1920, Height: 1080, PixelFormat: "yuv420p", ColorRange: "tv"}},
		TrackIndexes: []int{0},
	}
	args := wDirect.c.desktopGPUArgs("src.mov", source, picturePlan{width: 1920, height: 1080},
		encodingProfile{Encoder: "libx264", Preset: "fast", CRF: &crf},
		"nvenc", "h264_nvenc",
		desktopGPUSettings{Enabled: true, Backend: "nvenc", Device: 0, Quality: 31, CQ: 30.5, Preset: "p4", FallbackCPU: true},
		0, 100<<20)
	if idx := slices.Index(args, "-preset"); idx < 0 || args[idx+1] != "p4" {
		t.Fatalf("expected direct NVENC preset p4, got %v", args)
	}
	if idx := slices.Index(args, "-cq"); idx < 0 || args[idx+1] != "30.5" {
		t.Fatalf("expected direct NVENC cq 30.5, got %v", args)
	}

	// 2) 云龙调度模式（w.shared != nil）：必须保持原校验——关闭 Coordinate 时拒绝开启 GPU。
	wSched := testNodeWork(t, "managed")
	initBaseline(wSched)
	wSched.node.nvenc = true
	cq := 34.5
	wSched.c.Shared = &resourceSettings{
		NUMA0:     wSched.c.CPUList,
		NUMA1:     wSched.c.CPUList,
		GPUFFmpeg: "/usr/bin/ffmpeg",
		GPUPreset: "p5",
		GPUCQ:     &cq,
		GPUHold:   900,
	}
	wSched.shared = &sharedScheduler{client: &resourceClient{}}
	if err := wSched.loadPolicy(); err != nil {
		t.Fatal(err)
	}
	defer wSched.policy.close()

	viewSched := wSched.policyView(t.Context())
	if !viewSched.Acceleration || !viewSched.Shared || !viewSched.Coordinator {
		t.Fatalf("expected scheduled mode acceleration=true shared=true coordinator=true, got %+v", viewSched)
	}
	schedCfg := wSched.defaults()
	schedCfg.GPU = true
	schedCfg.Coordinate = false
	if _, err := wSched.validatePolicy(schedCfg); codeOf(err) != "policy_gpu" {
		t.Fatalf("scheduled mode without coordinate should fail policy_gpu, got %v", err)
	}
	schedCfg.Coordinate = true
	if _, err := wSched.validatePolicy(schedCfg); err != nil {
		t.Fatalf("scheduled mode with coordinate should validate, got %v", err)
	}

}
