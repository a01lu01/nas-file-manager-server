package config

import (
	"path"
	"strings"
	"unicode"
)

const (
	DefaultCompressedSuffixes = "_压缩,-压缩,_compressed,-compressed"
	DefaultMediaSuffix        = " · NFM"
)

func validMediaWords(value *string) bool {
	return value == nil || len(*value) <= 1024 && !strings.ContainsAny(*value, "/\\") && strings.IndexFunc(*value, unicode.IsControl) < 0
}

// A plain sequence number is too ambiguous to identify a compressed file.
func numberedStem(stem string) string {
	if strings.HasSuffix(stem, ")") {
		if idx := strings.LastIndex(stem, " ("); idx >= 0 && digits(stem[idx+2:len(stem)-1]) {
			return stem[:idx]
		}
	}
	return stem
}

func digits(s string) bool {
	return s != "" && strings.IndexFunc(s, func(r rune) bool { return r < '0' || r > '9' }) < 0
}

func outputSuffix(stem, base, suffix string) bool {
	if suffix == "" {
		return false
	}
	s := strings.TrimSpace(suffix)
	if s == "" || digits(strings.Trim(s, "_- ()")) {
		return false
	}
	suffix = strings.ToLower(suffix)
	return strings.HasSuffix(stem, suffix) || strings.HasSuffix(base, suffix)
}

func (r AutomaticMedia) CommonSuffixes() string {
	if r.NoCommonSuffixes {
		return ""
	}
	if r.CompressedSuffixes == "" {
		return DefaultCompressedSuffixes
	}
	return r.CompressedSuffixes
}

// NameExclusion only affects the automatic assessment queue, never file
// registration or the user's explicit choice to process a file.
func (r AutomaticMedia) NameExclusion(name string) string {
	ext := RecordingExtension(name)
	if ext == "" || r.Extension != "" && ext != "."+r.Extension {
		return "extension"
	}
	file := path.Base(name)
	stem := strings.ToLower(file[:len(file)-len(ext)])
	base := numberedStem(stem)
	if ext == ".mp4" && (outputSuffix(stem, base, DefaultMediaSuffix) || outputSuffix(stem, base, r.OutputSuffix)) {
		return "output"
	}
	for suffix := range strings.SplitSeq(r.CommonSuffixes(), ",") {
		if outputSuffix(stem, base, strings.TrimSpace(suffix)) {
			return "output"
		}
	}
	for term := range strings.SplitSeq(r.ExcludeTerms, ",") {
		if term = strings.TrimSpace(term); term != "" && strings.Contains(stem, strings.ToLower(term)) {
			return "term"
		}
	}
	for suffix := range strings.SplitSeq(r.Exclude, ",") {
		if suffix != "" && strings.HasSuffix(stem, strings.ToLower(suffix)) {
			return "legacy"
		}
	}
	return ""
}
