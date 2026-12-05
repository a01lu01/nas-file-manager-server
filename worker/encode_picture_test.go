package main

import "testing"

func TestPicturePlanCapsShortEdgeAndKeepsDisplayAspect(t *testing.T) {
	for _, tc := range []struct {
		name                      string
		width, height, outW, outH int
		aspect, outputAspect      string
	}{
		{"wide", 3840, 2160, 1920, 1080, "1:1", "1:1"},
		{"portrait", 2160, 3840, 1080, 1920, "1:1", "1:1"},
		{"small", 960, 540, 960, 540, "1:1", "1:1"},
		{"even rounding", 1440, 2380, 1080, 1784, "1:1", "3568:3570"},
		{"non-square pixels", 960, 1440, 720, 1080, "2:1", "2:1"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			input := streamReport{Width: tc.width, Height: tc.height, Ratio: tc.aspect}
			plan, err := planPicture(input, encodingProfile{MaxShortEdge: 1080, MaxFPS: 30})
			if err != nil || plan.width != tc.outW || plan.height != tc.outH || plan.maxFPS != 30 {
				t.Fatal(plan, err)
			}
			output := streamReport{Width: tc.outW, Height: tc.outH, Ratio: tc.outputAspect}
			if !plan.matchesGeometry(input, output) {
				t.Fatal("display aspect should be preserved", plan, input, output)
			}
			output.Width -= 2
			if plan.matchesGeometry(input, output) {
				t.Fatal("unexpected dimensions must be detected")
			}
		})
	}
}

func TestPicturePlanValidatesIntentionalFrameDrops(t *testing.T) {
	input := inspection{DecodedFrames: 240, Streams: []streamReport{{Type: "video", FrameRate: "60/1"}}}
	output := inspection{DecodedFrames: 120, Streams: []streamReport{{Type: "video", Duration: "3.983333"}}}
	limit := picturePlan{maxFPS: 30}
	if !limit.matchesFrameCount(input, output) || (picturePlan{}).matchesFrameCount(input, output) {
		t.Fatal("drop requires an active cap")
	}
	output.DecodedFrames = 125
	if limit.matchesFrameCount(input, output) {
		t.Fatal("unexpected extra frames")
	}
	input.DecodedFrames = 96
	input.Streams[0].FrameRate = "24/1"
	output.Streams[0].Duration = "4"
	output.DecodedFrames = 96
	if !limit.matchesFrameCount(input, output) {
		t.Fatal("a low input frame rate should be preserved")
	}
	output.DecodedFrames = 95
	if limit.matchesFrameCount(input, output) {
		t.Fatal("unexpected frame loss on a low input frame rate")
	}
}
