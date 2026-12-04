package main

import (
	"strings"
	"testing"
)

func TestAssessProfileAgainstProbeAndStoredBytes(t *testing.T) {
	policy := assessmentPolicy{RuleRevision: strings.Repeat("a", 64), SkipBitrateBPS: 2_000_000}
	profile := encodingProfile{Encoder: "libx264", MaxShortEdge: 1080, MaxFPS: 30}
	probe := func() inspection {
		result := inspection{Streams: []streamReport{
			{Type: "video", Codec: "h264", PixelFormat: "yuv420p", Width: 1080, Height: 1920, FrameRate: "30000/1001"},
			{Type: "audio", Codec: "aac"},
		}}
		result.Format.Duration = "10"
		return result
	}
	type example struct {
		name, outcome, reason string
		bytes                 int64
		change                func(*inspection)
	}
	for _, test := range []example{
		{"vertical at limit", "skip", "matches_profile", 1_250_000, func(*inspection) {}},
		{"high bitrate", "encode_recommended", "bitrate_above_target", 3_000_000, func(*inspection) {}},
		{"larger portrait", "encode_recommended", "picture_constraints", 1_250_000, func(p *inspection) { p.Streams[0].Width = 1200 }},
		{"over 30 frames", "encode_recommended", "picture_constraints", 1_250_000, func(p *inspection) { p.Streams[0].NominalRate = "60/1" }},
		{"other codec", "encode_recommended", "codec_differs", 1_250_000, func(p *inspection) { p.Streams[0].Codec = "hevc" }},
		{"unsupported audio", "needs_review", "profile_incompatible", 1_250_000, func(p *inspection) { p.Streams[1].Codec = "apac" }},
		{"unknown timestamps", "needs_review", "metrics_unavailable", 1_250_000, func(p *inspection) { p.Streams[0].FrameRate = "0/0" }},
	} {
		t.Run(test.name, func(t *testing.T) {
			info := probe()
			test.change(&info)
			source := evidence{Bytes: test.bytes, Version: strings.Repeat("b", 64)}
			result := assessProbe(source, info, profile, policy, "")
			if result.Outcome != test.outcome || result.Reason != test.reason || result.RuleRevision != policy.RuleRevision ||
				result.Source.SizeBytes != test.bytes || result.Source.VideoFrames != 0 {
				t.Fatal(result)
			}
		})
	}
}
