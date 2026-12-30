package config

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"path"
	"strings"
)

type MediaEncodingProfile struct {
	Name     string `json:"name"`
	Revision string `json:"revision"`
}

func (p MediaEncodingProfile) Valid() bool {
	if len(p.Name) == 0 || len(p.Name) > 36 || strings.HasPrefix(p.Name, "-") || strings.HasSuffix(p.Name, "-") ||
		strings.ContainsFunc(p.Name, func(c rune) bool {
			return !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '-')
		}) {
		return false
	}
	_, err := hex.DecodeString(p.Revision)
	return err == nil && len(p.Revision) == 64 && strings.ToLower(p.Revision) == p.Revision
}

// AutomaticMedia authorizes media assessment using the exact versions found
// on a monitored mount. The prefix is relative to that configured mount.
type AutomaticMedia struct {
	Criteria           VideoCriteria        `json:"criteria,omitzero"`
	ExcludeTerms       string               `json:"exclude_terms,omitempty"`
	OutputSuffix       string               `json:"output_suffix,omitempty"`
	CompressedSuffixes string               `json:"compressed_suffixes,omitempty"`
	NoCommonSuffixes   bool                 `json:"no_common_suffixes,omitempty"`
	Extension          string               `json:"extension,omitempty"`
	Exclude            string               `json:"exclude,omitempty"`
	Dispatch           string               `json:"dispatch,omitempty"`
	Directory          string               `json:"directory"`
	MinBytes           int64                `json:"min_bytes"`
	MaxBytes           int64                `json:"max_bytes,omitempty"`
	SkipBitrateBPS     int64                `json:"skip_bitrate_bps"`
	Profile            MediaEncodingProfile `json:"profile"`
}

func (r AutomaticMedia) valid() bool {
	return r.Criteria.Valid() && (r.Dispatch == "" || r.Dispatch == "manual" || r.Dispatch == "automatic") && r.Directory != "" && !path.IsAbs(r.Directory) && path.Clean(r.Directory) == r.Directory &&
		r.Directory != ".." && !strings.HasPrefix(r.Directory, "../") && !strings.ContainsAny(r.Directory, "\\\x00") &&
		r.MinBytes > 0 && (r.MaxBytes == 0 || r.MaxBytes >= r.MinBytes) &&
		r.SkipBitrateBPS > 0 && r.Profile.Valid()
}

func (r AutomaticMedia) IncludesPath(name string) bool {
	return (r.Directory == "." || strings.HasPrefix(name, r.Directory+"/")) && RecordingExtension(name) != ""
}

func (r AutomaticMedia) Includes(name string, bytes int64) bool {
	return r.IncludesPath(name) && r.AcceptName(name) && bytes >= r.MinBytes && (r.MaxBytes == 0 || bytes <= r.MaxBytes)
}

func (r AutomaticMedia) Revision() string {
	// Rules and exact Worker settings both participate in deduplication.
	encoded, _ := json.Marshal(r)
	sum := sha256.Sum256(append([]byte("media-assessment-v1\x00"), encoded...))
	return hex.EncodeToString(sum[:])
}

func (p *FileMonitoring) AutomaticMediaFor(root string) *AutomaticMedia {
	if p != nil {
		for _, entry := range p.Roots {
			if entry.RootID == root {
				return entry.AutomaticMedia
			}
		}
	}
	return nil
}

func (r AutomaticMedia) AcceptName(name string) bool {
	return r.NameExclusion(name) == ""
}
