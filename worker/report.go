package main

import (
	"context"
	"encoding/json"
	"math"
	"net/http"
	"slices"
	"strconv"
)

type reportInput struct {
	Version     string `json:"version"`
	SizeBytes   int64  `json:"size_bytes"`
	TransferSHA string `json:"transfer_sha256"`
	DiskSHA     string `json:"disk_sha256"`
	VideoTracks int    `json:"video_tracks"`
	AudioTracks int    `json:"audio_tracks"`
	Subtitles   int    `json:"subtitle_tracks"`
	DurationMS  int64  `json:"duration_ms"`
	DecodedMS   int64  `json:"decoded_ms"`
	VideoFrames int64  `json:"decoded_video_frames"`
}

func reportMediaInput(report inputReport) reportInput {
	info, item := report.Media, report.Bytes
	out := reportInput{Version: item.Version, SizeBytes: item.Bytes, TransferSHA: item.TransferSHA256,
		DiskSHA: item.DiskSHA256, DecodedMS: info.DecodedTimeUS / 1000, VideoFrames: info.DecodedFrames}
	if seconds, err := strconv.ParseFloat(info.Format.Duration, 64); err == nil && seconds > 0 && seconds*1000 < math.MaxInt64 {
		out.DurationMS = int64(math.Round(seconds * 1000))
	}
	for _, track := range info.Streams {
		switch track.Type {
		case "video":
			if track.Disposition.AttachedPicture == 0 {
				out.VideoTracks++
			}
		case "audio":
			out.AudioTracks++
		case "subtitle":
			out.Subtitles++
		}
	}
	return out
}

type reportPayload struct {
	Backend       string      `json:"execution_backend,omitempty"`
	SchemaVersion int         `json:"schema_version"`
	ToolVersion   string      `json:"tool_version"`
	Source        reportInput `json:"source"`
	Candidate     reportInput `json:"candidate,omitzero"`
	FailedInput   string      `json:"failed_input,omitempty"`
	FailureCode   string      `json:"failure_code,omitempty"`
	LayoutDiffers bool        `json:"layout_differs,omitempty"`
	FramesDiffer  bool        `json:"frames_differ,omitempty"`
}

func (c *apiClient) submitReport(ctx context.Context, report checkReport) (string, error) {
	payload := reportPayload{SchemaVersion: report.SchemaVersion, ToolVersion: canonicalToolVersion(report.ToolVersion),
		Source: reportMediaInput(report.Source), Candidate: reportMediaInput(report.Candidate),
		FailedInput: report.FailedInput, FailureCode: report.FailureCode,
		LayoutDiffers: slices.Contains(report.Observations, "media_layout_differs"),
		FramesDiffer:  slices.Contains(report.Observations, "frame_count_differs")}
	// Optional telemetry only. Do not change strict legacy payloads or infer
	// the execution path from a GPU permission, requested profile or CPU fallback.
	if c.registered != "" && c.reportBackend {
		switch report.Execution.Backend {
		case "cpu", "nvdec-nvenc", "amf", "qsv":
			payload.Backend = report.Execution.Backend
		case "videotoolbox":
			if c.videotoolbox {
				payload.Backend = report.Execution.Backend
			}
		}
	}
	bodyInput := struct {
		Attempt    string            `json:"attempt_id"`
		Report     *reportPayload    `json:"report,omitempty"`
		Assessment *assessmentResult `json:"assessment,omitempty"`
	}{Attempt: report.AttemptID, Assessment: report.Assessment}
	if report.Assessment == nil {
		bodyInput.Report = &payload
	}
	body, err := json.Marshal(bodyInput)
	if err != nil {
		return "", err
	}
	resp, err := c.request(ctx, http.MethodPost, checksPath+"/"+report.CheckID+"/report", body)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", serverFault(resp)
	}
	var received struct {
		ID       string `json:"id"`
		State    string `json:"state"`
		Revision int64  `json:"mapping_revision"`
		Report   struct {
			Outcome string `json:"outcome"`
		} `json:"report"`
	}
	if err := decodeLimited(resp.Body, &received); err != nil || received.ID != report.CheckID ||
		received.Revision != report.Revision || received.State != "reported" {
		return "", fault("report_receipt_invalid")
	}
	if report.Assessment != nil {
		if received.Report.Outcome != report.Assessment.Outcome {
			return "", fault("report_receipt_invalid")
		}
		return received.Report.Outcome, nil
	}
	switch received.Report.Outcome {
	case "decoded", "needs_review", "input_failed":
		return received.Report.Outcome, nil
	default:
		return "", fault("report_receipt_invalid")
	}
}

func deterministicMediaFailure(err error) string {
	if err == nil {
		return ""
	}
	code := codeOf(err)
	switch code {
	case "probe_failed", "probe_container_unsupported", "probe_invalid", "video_track_missing", "audio_codec_unsupported", "decode_failed", "decode_incomplete", "trial_profile_unsupported":
		return code
	default:
		return ""
	}
}
