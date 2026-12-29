//go:build linux

package main

import (
	"context"
	"os"
	"testing"
	"time"
)

// Explicit opt-in, offline test. Only read the fixture. All outputs live in
// a fresh test-owned directory on a dedicated work mount.
func TestDirectNVIDIAFixture(t *testing.T) {
	src, mount := os.Getenv("NFM_TEST_NV_SOURCE"), os.Getenv("NFM_TEST_NV_MOUNT")
	if src == "" || mount == "" {
		t.Skip("requires opt-in local NVIDIA fixture")
	}
	if os.Getenv("NFM_VERIFY_DECODER") == "cpu" {
		old := updateChannel
		updateChannel = "internal"
		defer func() { updateChannel = old }()
	}
	cfg := settings{Directory: t.TempDir(), Mount: mount, Quota: 8 * gibibyte, FreeReserve: gibibyte, Threads: 12, CPUList: localLimits().CPUs, FFmpeg: "/usr/bin/ffmpeg", FFprobe: "/usr/bin/ffprobe", DecodeLimitS: 600, NodeProtocol: "managed"}
	w, err := openWorkArea(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer w.close()
	if err = w.attachControl(t.Context()); err != nil {
		t.Fatal(err)
	}
	n := w.node
	n.identity.NodeID = testNode
	n.execution = true
	n.status = "ready"
	n.validUntil = time.Now().Add(12 * time.Minute)
	n.kinds = taskKinds
	if !w.directNVENC() {
		t.Fatal("no local NVENC candidate")
	}
	w.c.local = &localSettings{GPU: true, CQ: 34.5, Preset: "p5", Device: 0, Jobs: taskKinds}
	crf := 27
	profile := selectedProfile{Settings: encodingProfile{Encoder: "libx264", Preset: "fast", CRF: &crf, MaxFPS: 30, MaxShortEdge: 1080, KeyframeSeconds: 2}}
	if os.Getenv("NFM_TEST_NV_SCALE") == "1" {
		profile.Settings.MaxShortEdge = 720
	}
	l := sampleLease()
	l.Check.Kind = "encoding"
	l.Dispatch = &assignment{NodeID: testNode, Backends: []string{"cpu", "nvdec-nvenc"}}
	ctx, cancel := context.WithTimeout(t.Context(), 11*time.Minute)
	defer cancel()
	ctx = w.assignBackend(ctx, &apiClient{reportBackend: true}, l)
	before, digest, err := digestTrialFile(ctx, src)
	if err != nil {
		t.Fatal(err)
	}
	result, err := w.encodeInto(ctx, w.root, src, "video/mp4", before, digest, profile)
	if err != nil {
		t.Fatal(err)
	}
	e := result.Execution
	t.Logf("source_verify=%+v output_verify=%+v", e.OriginalCheck, e.OutputCheck)
	if os.Getenv("NFM_VERIFY_DECODER") == "cpu" && (e.OriginalCheck.Decoder != "CPU" || e.OutputCheck.Decoder != "CPU") {
		t.Fatal("CPU override inactive")
	}
	if os.Getenv("NFM_TEST_REQUIRE_NV_CHECK") == "1" && (e.OriginalCheck.Decoder != "NVDEC" || e.OutputCheck.Decoder != "NVDEC") {
		t.Error("NVDEC verification not active")
	}
	t.Logf("decoder=%s filter=%s encoder=%s fallback=%s retry=%s issue=%s frames=%d->%d duration=%s->%s bytes=%d->%d encode_ms=%d total_ms=%d samples=%d warnings=%v", e.Decoder, e.Filter, e.Encoder, e.Fallback, e.Retry, e.FirstIssue, result.Source.DecodedFrames, result.Candidate.DecodedFrames, result.Source.Format.Duration, result.Candidate.Format.Duration, result.SourceBytes, result.OutputBytes, result.EncodeMS, result.TotalMS, len(result.Quality), result.Observations)
	if e.Decoder != "NVDEC" || e.Encoder != "h264_nvenc" || e.Retry != "" || len(result.Quality) == 0 || len(result.Observations) != 0 {
		t.Fatal("unexpected hardware pipeline")
	}
	for _, q := range result.Quality {
		if q.PSNR != nil {
			t.Logf("psnr=%.2f", *q.PSNR)
		}
	}
}
