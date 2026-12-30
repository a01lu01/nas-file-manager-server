package config

import (
	"errors"
	"slices"
	"strings"
)

// Only a deployment can enable the policy, choose the eligible NAS groups and
// opt existing read-only roots into becoming writable when explicitly selected.
// Dynamically discovered DSM shares are resolved by the server, never by label.
type StoragePolicy struct {
	Groups []string `json:"groups,omitempty"`
	Roots  []string `json:"roots,omitempty"`
}

// A watch refers to a saved volume source; the editable display path is not
// part of its identity. Directory is relative to the mounted location.
type StorageWatch struct {
	PausedMediaDirectory string      `json:"paused_media_directory,omitempty"`
	MediaRules           []MediaRule `json:"media_rules,omitempty"`
	VolumeID             string      `json:"volume_id"`
	RootID               string      `json:"root_id"`
	LocationDirectory    string      `json:"location_directory"`
	Directory            string      `json:"directory"`
	Jobs                 bool        `json:"jobs"`
	Finalize             bool        `json:"finalize"`
	MediaDirectory       string      `json:"media_directory,omitempty"`
	Media                bool        `json:"media"`
	// Negative flags preserve opt-in scopes from versions before 0.3.3.
	DisableMonitoring bool `json:"disable_monitoring,omitempty"`
	DisableEncoding   bool `json:"disable_encoding,omitempty"`
	DisableHEIF       bool `json:"disable_heif,omitempty"`
}

// These exceptions narrow the permitted media actions without another bind.
type MediaRule struct {
	Directory       string `json:"directory"`
	DisableHEIF     bool   `json:"disable_heif"`
	DisableEncoding bool   `json:"disable_encoding"`
}

func (c Config) validateStoragePolicy() error {
	p := c.Administration.StorageWatches
	if p == nil {
		return nil
	}
	invalid := errors.New("invalid_storage_policy")
	if c.NAS == nil || len(c.Administration.Users) == 0 || c.ClientDiscovery == nil {
		return invalid
	}
	for _, g := range p.Groups {
		if strings.TrimSpace(g) != g || g == "" || len(g) > 256 || strings.ContainsAny(g, "\x00\r\n") {
			return invalid
		}
	}
	for _, id := range p.Roots {
		if !slices.ContainsFunc(c.Roots, func(root Root) bool { return root.ID == id && root.SMB != nil && root.Backend == "nas_smb" }) {
			return invalid
		}
	}
	return nil
}
