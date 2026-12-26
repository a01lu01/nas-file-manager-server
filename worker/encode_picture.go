package main

import (
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
)

type picturePlan struct {
	nv            nvencPlan
	width, height int
	resize        bool
	maxFPS        int
}

func videoStream(media inspection) streamReport {
	index := slices.IndexFunc(media.Streams, func(stream streamReport) bool { return stream.Type == "video" })
	if index < 0 {
		return streamReport{}
	}
	return media.Streams[index]
}

func fraction(value, separator string) float64 {
	left, right, ok := strings.Cut(value, separator)
	if !ok {
		return 0
	}
	a, aErr := strconv.ParseUint(left, 10, 32)
	b, bErr := strconv.ParseUint(right, 10, 32)
	if aErr != nil || bErr != nil || b == 0 {
		return 0
	}
	return float64(a) / float64(b)
}

func pixelAspect(track streamReport) float64 {
	if ratio := fraction(track.Ratio, ":"); ratio > 0 {
		return ratio
	}
	return 1
}

func planPicture(track streamReport, profile encodingProfile) (picturePlan, error) {
	plan := picturePlan{width: track.Width, height: track.Height, maxFPS: profile.MaxFPS}
	if profile.MaxShortEdge == 0 {
		return plan, nil
	}
	width, height := float64(track.Width), float64(track.Height)
	// Rotation swaps the displayed sides and is kept as metadata. Limit both
	// the stored short edge and the displayed short edge for non-square pixels.
	short := max(min(width, height), min(width*pixelAspect(track), height))
	if limit := float64(profile.MaxShortEdge); short > limit {
		scale := limit / short
		plan.width = int(width*scale+1e-9) / 2 * 2
		plan.height = int(height*scale+1e-9) / 2 * 2
		plan.resize = true
	}
	if plan.width < 2 || plan.height < 2 {
		return picturePlan{}, fault("trial_profile_unsupported")
	}
	return plan, nil
}

func (p picturePlan) scaleFilter() string {
	if p.resize {
		return fmt.Sprintf("scale=%d:%d", p.width, p.height)
	}
	return ""
}

func (p picturePlan) filter() string {
	var filters []string
	if p.maxFPS > 0 {
		// Keep one source frame per interval, preserving its original PTS.
		// Put the interval boundary between nominal frame times so small
		// clock fluctuations do not cause sustained frame skipping.
		filters = append(filters, fmt.Sprintf(`select=isnan(prev_selected_pts)+gt(floor((pts-start_pts)*TB*%[1]d+0.25)\,floor((prev_selected_pts-start_pts)*TB*%[1]d+0.25))`, p.maxFPS))
	}
	if scale := p.scaleFilter(); scale != "" {
		filters = append(filters, scale)
	}
	return strings.Join(filters, ",")
}

func (p picturePlan) matchesGeometry(source, candidate streamReport) bool {
	if !p.resize {
		return source.Width == candidate.Width && source.Height == candidate.Height &&
			pixelAspect(source) == pixelAspect(candidate)
	}
	if candidate.Width != p.width || candidate.Height != p.height {
		return false
	}
	// The scale filter adjusts SAR when even-sized rounding changes the
	// stored ratio. Compare display aspect, including anamorphic sources.
	before := float64(source.Width) * pixelAspect(source) / float64(source.Height)
	after := float64(candidate.Width) * pixelAspect(candidate) / float64(candidate.Height)
	return math.Abs(after/before-1) <= 0.001
}

func (p picturePlan) matchesFrameCount(source, candidate inspection) bool {
	if p.maxFPS == 0 {
		return source.DecodedFrames == candidate.DecodedFrames
	}
	track := videoStream(candidate)
	duration, err := strconv.ParseFloat(track.Duration, 64)
	// A container can round the duration at the final sample boundary.
	if err != nil || !(duration > 0) || math.IsInf(duration, 0) || candidate.DecodedFrames < 1 ||
		candidate.DecodedFrames > source.DecodedFrames ||
		float64(candidate.DecodedFrames) > math.Ceil(duration*float64(p.maxFPS)+0.001) {
		return false
	}
	input := videoStream(source)
	inputRate := max(fraction(input.FrameRate, "/"), fraction(input.NominalRate, "/"))
	return candidate.DecodedFrames == source.DecodedFrames || inputRate > float64(p.maxFPS)
}
