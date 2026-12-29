package main

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"
)

func sampleCheck() inspection {
	m := inspection{Streams: []streamReport{{Type: "video", Codec: "h264", PixelFormat: "yuv420p", Width: 640, Height: 480, FrameCount: "50"}}, TrackIndexes: []int{0, 1, 2}, DecodedFrames: 50, DecodedTimeUS: 2e6}
	m.Format.Duration = "2"
	return m
}
func TestVerifyDecoderScopes(t *testing.T) {
	ctx := t.Context()
	for _, tc := range []struct {
		kind, reason string
		fail         bool
	}{
		{"valid", "", false}, {"truncated", "verify_frame_count", false}, {"short", "verify_duration", false}, {"unavailable", "verify_decode_failed", false}, {"damaged", "verify_decode_failed", true},
	} {
		var calls []int
		res, err := verifyPass(ctx, ctx, 2, func(_ context.Context, dev int) (inspection, error) {
			calls = append(calls, dev)
			data := sampleCheck()
			if dev < 0 && tc.kind != "damaged" {
				return data, nil
			}
			switch tc.kind {
			case "short":
				data.DecodedTimeUS = 1
			case "truncated":
				data.DecodedFrames--
			case "unavailable", "damaged":
				return inspection{}, fault("decode_failed")
			}
			return data, nil
		})
		expected := []int{2}
		if tc.reason != "" {
			expected = append(expected, -1)
		}
		if (err != nil) != tc.fail || res.verification.Reason != tc.reason || !slices.Equal(calls, expected) {
			t.Fatalf("%s: %v %v %v", tc.kind, res.verification, err, calls)
		}
	}
	cancelled, cancel := context.WithCancel(ctx)
	count := 0
	_, err := verifyPass(cancelled, cancelled, 0, func(context.Context, int) (inspection, error) {
		count++
		cancel()
		return inspection{}, fault("decode_failed")
	})
	if count != 1 || !errors.Is(err, context.Canceled) {
		t.Fatal(count, err)
	}
}
func TestVerifyGrantAndThreadLimit(t *testing.T) {
	w := testNodeWork(t, "managed")
	w.c.local = &localSettings{GPU: true, Device: 0, EncodeThreads: 8}
	w.node.nvenc = true
	w.node.hwBackends = []string{"nvenc"}
	w.node.hwEncoders = []string{"h264_nvenc"}
	w.node.identity.NodeID = testNode
	w.node.execution = true
	w.node.status = "ready"
	w.node.validUntil = time.Now().Add(time.Minute)
	l := sampleLease()
	l.Check.Kind = "encoding"
	l.Dispatch = &assignment{NodeID: testNode, Backends: []string{"cpu", "nvdec-nvenc"}}
	ctx := w.assignBackend(t.Context(), &apiClient{reportBackend: true}, l)
	m := sampleCheck()
	p := encodingProfile{Encoder: "libx264"}
	if w.verifyDevice(t.Context(), m, p) != -1 || w.verifyDevice(ctx, m, p) != 0 {
		t.Fatal("dispatch not respected")
	}
	w.c.local.GPU = false
	if w.verifyDevice(ctx, m, p) != -1 {
		t.Fatal("GPU disabled")
	}
	w.c.local.GPU = true
	m.Streams[0].FrameCount = ""
	if w.verifyDevice(ctx, m, p) != -1 {
		t.Fatal("ambiguous metadata")
	}
	w.c.Threads = 4
	for _, dev := range []int{-1, 1} {
		args := strings.Join(w.c.decodeArgs("trial.mov", m, dev), " ")
		if !strings.Contains(args, "-threads 4 -filter_threads 4") || !strings.Contains(args, "-map 0:0 -map 0:1 -map 0:2") || strings.Contains(args, "-threads 8") || strings.Contains(args, "-hwaccel cuda") != (dev >= 0) {
			t.Fatal(args)
		}
	}
}
