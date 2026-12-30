package config

import (
	"errors"
	"net/url"
	"slices"
	"strings"
)

// VideoSharing delegates public-link access only for explicitly listed roots.
type VideoSharing struct {
	RootIDs              []string `json:"root_ids"`
	MaxStreams           int      `json:"max_streams,omitempty"`
	EgressBytesPerSec    int64    `json:"egress_bytes_per_second,omitempty"`
	ViewerBytesPerSec    int64    `json:"viewer_bytes_per_second,omitempty"`
	RevalidateRangeCache bool     `json:"revalidate_range_cache,omitempty"`
}

const VideoShare = "video_share"
const TrainingRead = "training_read"
const TrainingProgress = "training_progress"

func (c Config) validateVideoSharing() error {
	policy := c.VideoSharing
	if policy == nil {
		return nil
	}
	if c.PublicURL == "" || c.FileMonitoring == nil || len(policy.RootIDs) == 0 || policy.MaxStreams < 0 || policy.MaxStreams > 8 ||
		!validShareEgressRate(policy.EgressBytesPerSec) || !validShareEgressRate(policy.ViewerBytesPerSec) {
		return errors.New("config_invalid_video_sharing")
	}
	seen := make(map[string]bool)
	for _, id := range policy.RootIDs {
		if seen[id] || !slices.ContainsFunc(c.FileMonitoring.Roots, func(root MonitorRoot) bool { return root.RootID == id }) {
			return errors.New("config_invalid_video_sharing")
		}
		seen[id] = true
	}
	return nil
}

func validShareEgressRate(rate int64) bool {
	return rate == 0 || rate >= 64<<10 && rate <= 1<<30
}

var ErrShareBaseURL = errors.New("config_invalid_share_base_url")

func (c Config) ShareEndpoint() string {
	if c.ShareBaseURL != "" {
		return c.ShareBaseURL
	}
	return c.PublicURL
}

func (c Config) validateShareBaseURL() error {
	if c.ShareBaseURL == "" {
		return nil
	}
	shareURL, valid := clientEndpoint(strings.TrimSuffix(c.ShareBaseURL, "/")+"/", "https")
	publicURL, err := url.Parse(c.PublicURL)
	if !valid || err != nil || c.PublicURL == "" || strings.TrimSuffix(shareURL.Path, "/") != strings.TrimSuffix(publicURL.Path, "/") {
		return ErrShareBaseURL
	}
	return nil
}
