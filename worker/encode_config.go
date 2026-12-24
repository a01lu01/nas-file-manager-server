package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"slices"
	"strings"
)

type encodingProfile struct {
	Encoder         string `json:"encoder"`
	Preset          string `json:"preset"`
	CRF             *int   `json:"crf"`
	Threads         int    `json:"threads,omitempty"`
	MaxShortEdge    int    `json:"max_short_edge,omitempty"`
	MaxFPS          int    `json:"max_fps,omitempty"`
	KeyframeSeconds int    `json:"keyframe_interval_seconds,omitempty"`
}

func (p *encodingProfile) UnmarshalJSON(data []byte) error {
	// Reject unsupported profile options so a typo cannot quietly select different settings.
	type profileJSON encodingProfile
	var value profileJSON
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&value); err != nil {
		return err
	}
	*p = encodingProfile(value)
	return nil
}

func validProfileName(name string) bool {
	return len(name) > 0 && len(name) <= 36 &&
		strings.IndexFunc(name, func(c rune) bool {
			return !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '-')
		}) < 0 && name[0] != '-' && name[len(name)-1] != '-'
}

func (p encodingProfile) valid(cpus int) bool {
	if p.Encoder != "libx264" && p.Encoder != "libx265" {
		return false
	}
	return slices.Contains([]string{"ultrafast", "superfast", "veryfast", "faster", "fast", "medium", "slow", "slower", "veryslow", "placebo"}, p.Preset) &&
		p.CRF != nil && *p.CRF >= 0 && *p.CRF <= 51 && p.Threads >= 0 && p.Threads <= cpus &&
		p.MaxShortEdge >= 0 && p.MaxShortEdge <= 8192 && p.MaxShortEdge%2 == 0 &&
		p.MaxFPS >= 0 && p.MaxFPS <= 240 && p.KeyframeSeconds >= 0 && p.KeyframeSeconds <= 60
}

func (c settings) effectiveEncodeThreads(requested int) int {
	limit := max(c.Threads, 1)
	if c.local != nil && c.local.EncodeThreads > 0 {
		limit = c.local.EncodeThreads
		if requested == 0 {
			return limit
		}
	}
	if requested > 0 {
		return min(requested, limit)
	}
	if c.Shared != nil {
		return min(sharedEncodeThreadDefault, limit)
	}
	return limit
}

type profileReference struct {
	Name     string `json:"name"`
	Revision string `json:"revision"`
}

type selectedProfile struct {
	profileReference
	Settings encodingProfile `json:"settings"`
}

func (c settings) selectProfile(name string) (selectedProfile, error) {
	if name == "" {
		return selectedProfile{}, fault("encoding_profile_required")
	}
	p, ok := c.EncodingProfiles[name]
	if !ok {
		return selectedProfile{}, fault("encoding_profile_unavailable")
	}
	// Fixed field order and normalized threads let scheduled tasks pin exact settings.
	data, err := json.Marshal(p)
	if err != nil {
		return selectedProfile{}, err
	}
	if p.MaxFPS > 0 {
		// A worker using the earlier frame spacing rule must not claim jobs
		// configured for the timestamp interval rule.
		data = append([]byte("frame-interval-selection-v1\n"), data...)
	}
	revision := sha256.Sum256(data)
	return selectedProfile{profileReference{name, hex.EncodeToString(revision[:])}, p}, nil
}

func (c settings) profileReferences() []profileReference {
	result := []profileReference{}
	for name := range c.EncodingProfiles {
		p, err := c.selectProfile(name)
		if err == nil {
			result = append(result, p.profileReference)
		}
	}
	slices.SortFunc(result, func(a, b profileReference) int { return strings.Compare(a.Name, b.Name) })
	return result
}
