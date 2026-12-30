package main

import (
	"context"
	"math"
	"os"
	"strconv"
	"strings"
)

type assessmentPolicy struct {
	Criteria       VideoCriteria `json:"criteria,omitzero"`
	Early          bool          `json:"early,omitempty"`
	RuleRevision   string        `json:"rule_revision"`
	SkipBitrateBPS int64         `json:"skip_bitrate_bps"`
}

type assessmentResult struct {
	Partial       bool        `json:"partial,omitempty"`
	RangeRequests int         `json:"range_requests,omitempty"`
	RangeBytes    int64       `json:"range_bytes,omitempty"`
	ProbeFallback string      `json:"probe_fallback,omitempty"`
	RuleRevision  string      `json:"rule_revision"`
	Source        reportInput `json:"source"`
	Outcome       string      `json:"outcome"`
	Reason        string      `json:"reason"`
	Codec         string      `json:"codec,omitempty"`
	Width         int         `json:"width,omitempty"`
	Height        int         `json:"height,omitempty"`
	FPSMilli      int         `json:"fps_milli,omitempty"`
	BitrateBPS    int64       `json:"bitrate_bps,omitempty"`
}

func assessedFPS(value string) int {
	numerator, denominator, ok := strings.Cut(value, "/")
	if !ok {
		return 0
	}
	n, firstErr := strconv.ParseFloat(numerator, 64)
	d, secondErr := strconv.ParseFloat(denominator, 64)
	rate := n / d
	if firstErr != nil || secondErr != nil || n <= 0 || d <= 0 || !(rate > 0 && rate <= 1000) {
		return 0
	}
	return int(math.Round(1000 * rate))
}

func assessProbe(source evidence, info inspection, profile encodingProfile, policy assessmentPolicy, failure string) assessmentResult {
	result := assessmentResult{RuleRevision: policy.RuleRevision, Outcome: "needs_review"}
	if failure != "" {
		// A failed probe may have returned partial or out-of-budget tracks.
		result.Source = reportMediaInput(inputReport{Bytes: source})
		result.Reason = failure
		return result
	}
	result.Source = reportMediaInput(inputReport{source, info})
	if !trialCompatible(info) {
		result.Reason = "profile_incompatible"
		return result
	}
	video := videoStream(info)
	picture, err := planPicture(video, profile)
	if err != nil {
		result.Reason = "profile_incompatible"
		return result
	}
	rate := max(assessedFPS(video.FrameRate), assessedFPS(video.NominalRate))
	average := float64(source.Bytes) * 8000 / float64(result.Source.DurationMS)
	if result.Source.DurationMS < 1 || rate < 1 || video.Width > 32768 || video.Height > 32768 || !(average >= 1 && average < math.MaxInt64) {
		result.Reason = "metrics_unavailable"
		return result
	}
	result.Codec, result.Width, result.Height = video.Codec, video.Width, video.Height
	result.FPSMilli, result.BitrateBPS = rate, int64(math.Round(average))
	targetCodec := "h264"
	if profile.Encoder == "libx265" {
		targetCodec = "hevc"
	}
	if policy.Criteria != (VideoCriteria{}) {
		result.Outcome, result.Reason = policy.Criteria.Decision(result.Source.DurationMS, result.BitrateBPS, policy.SkipBitrateBPS, result.Codec, profile.MaxShortEdge > 0 && min(video.Width, video.Height) > profile.MaxShortEdge, profile.MaxFPS > 0 && rate > profile.MaxFPS*1000, video.Codec != targetCodec)
		return result
	}
	result.Outcome = "encode_recommended"
	switch {
	case picture.resize || (profile.MaxFPS > 0 && rate > profile.MaxFPS*1000):
		result.Reason = "picture_constraints"
	case video.Codec != targetCodec:
		result.Reason = "codec_differs"
	case result.BitrateBPS > policy.SkipBitrateBPS:
		result.Reason = "bitrate_above_target"
	default:
		result.Outcome, result.Reason = "skip", "matches_profile"
	}
	return result
}

func (w *workArea) assessRecording(ctx context.Context, dir *os.Root, task lease, source evidence) (checkReport, error) {
	profile, err := w.assignedProfile(task)
	if err != nil || profile.profileReference != task.Check.Profile {
		return checkReport{}, fault("encoding_profile_unavailable")
	}
	tools, release, err := w.cpuTools(ctx)
	if err != nil {
		return checkReport{}, err
	}
	defer release()
	stage(ctx, "assess")
	probe, err := tools.probe(ctx, dir.Name(), "source.media", task.Source.MediaType)
	failure := deterministicMediaFailure(err)
	if err != nil && failure == "" {
		return checkReport{}, err
	}
	result := assessProbe(source, probe, profile.Settings, *task.Check.Assessment, failure)
	return checkReport{Status: "assessed_locally", Assessment: &result}, nil
}
