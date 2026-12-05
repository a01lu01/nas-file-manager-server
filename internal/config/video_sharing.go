package config

import (
	"errors"
	"net/url"
	"slices"
	"strings"
)

// VideoSharing delegates public-link access only for explicitly listed roots.
type VideoSharing struct {
	RootIDs    []string `json:"root_ids"`
	MaxStreams int      `json:"max_streams,omitempty"`
}

const VideoShare = "video_share"

func (c Config) validateVideoSharing() error {
	policy := c.VideoSharing
	if policy == nil {
		return nil
	}
	if c.PublicURL == "" || c.FileMonitoring == nil || len(policy.RootIDs) == 0 || policy.MaxStreams < 0 || policy.MaxStreams > 8 {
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
