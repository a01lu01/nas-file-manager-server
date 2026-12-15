package config

import (
	"errors"
	"path"
	"slices"
	"strings"
	"unicode"
)

// VideoRegistration enables metadata-only discovery for one monitored root.
type VideoRegistration struct {
	// Derived only from a successfully mounted administrative media watch.
	ManagedPrefix         string                 `json:"-"`
	InheritSuffixes       bool                   `json:"inherit_suffixes,omitempty"`
	OutputSuffixes        []string               `json:"output_suffixes,omitempty"`
	OutputDirectories     []VideoOutputDirectory `json:"output_directories,omitempty"`
	AutomaticReplacements []VideoOutputDirectory `json:"automatic_replacements,omitempty"`
}

type VideoOutputDirectory struct {
	SourceDirectory string `json:"source_directory"`
	OutputDirectory string `json:"output_directory"`
}

func (p *FileMonitoring) VideoRegistrationFor(root string) *VideoRegistration {
	if p != nil {
		for _, definition := range p.Roots {
			if definition.RootID == root {
				return definition.VideoRegistration
			}
		}
	}
	return nil
}

func (p *VideoRegistration) Managed(name string) bool {
	if p == nil || p.ManagedPrefix == "" || path.Clean(name) != name || !validVideoDirectory(path.Dir(name)) {
		return false
	}
	return p.ManagedPrefix == "." || strings.HasPrefix(name, p.ManagedPrefix+"/")
}

func (p *VideoRegistration) Automatic() bool {
	return p != nil && (len(p.AutomaticReplacements) > 0 || p.ManagedPrefix != "")
}

func DefaultRecordingSuffixes() []string { return []string{"_压缩", "-压缩", "-1", "_1"} }

func ValidateRecordingSuffixes(values []string) error {
	if len(values) > 16 {
		return errors.New("config_invalid_video_output_suffix")
	}
	return (&VideoRegistration{OutputSuffixes: values}).validate()
}

func (p *VideoRegistration) validate() error {
	if p == nil {
		return nil
	}
	if len(p.OutputDirectories) > 16 || len(p.AutomaticReplacements) > 16 ||
		p.Automatic() && len(p.OutputSuffixes) > 16 {
		return errors.New("config_invalid_video_registration")
	}
	seen := make(map[string]bool, len(p.OutputSuffixes))
	for _, suffix := range p.OutputSuffixes {
		if len(suffix) > 128 || strings.TrimSpace(suffix) == "" || strings.ContainsAny(suffix, "/\\") || strings.ContainsFunc(suffix, unicode.IsControl) || seen[suffix] {
			return errors.New("config_invalid_video_output_suffix")
		}
		seen[suffix] = true
	}
	outputs := make(map[string]bool, len(p.OutputDirectories))
	for _, rule := range p.OutputDirectories {
		if !validVideoDirectory(rule.SourceDirectory) || !validVideoDirectory(rule.OutputDirectory) ||
			strings.EqualFold(rule.SourceDirectory, rule.OutputDirectory) || outputs[strings.ToLower(rule.OutputDirectory)] {
			return errors.New("config_invalid_video_output_directory")
		}
		outputs[strings.ToLower(rule.OutputDirectory)] = true
	}
	clear(outputs)
	for _, rule := range p.AutomaticReplacements {
		output := strings.ToLower(rule.OutputDirectory)
		if !validVideoDirectory(rule.SourceDirectory) || !validVideoDirectory(rule.OutputDirectory) || outputs[output] {
			return errors.New("config_invalid_automatic_video_replacement")
		}
		outputs[output] = true
	}
	return nil
}

func validVideoDirectory(name string) bool {
	if name != "." && (name == "" || !validPrefix(name) || strings.ContainsFunc(name, unicode.IsControl)) {
		return false
	}
	for _, part := range strings.Split(name, "/") {
		switch lower := strings.ToLower(part); {
		case lower == ".nfm-internal", strings.HasPrefix(lower, ".nfm-upload-"), strings.HasPrefix(lower, ".nfm-internal-"):
			return false
		}
	}
	return true
}

// RecordingExtension accepts regular MOV/MP4 names, including mixed case extensions.
func RecordingExtension(name string) string {
	base := path.Base(name)
	extension := path.Ext(base)
	if len(base) == len(extension) {
		return ""
	}
	switch extension = strings.ToLower(extension); extension {
	case ".mov", ".mp4":
		return extension
	default:
		return ""
	}
}

func RecordingMediaType(name string) string {
	switch RecordingExtension(name) {
	case ".mp4":
		return "video/mp4"
	case ".mov":
		return "video/quicktime"
	default:
		return ""
	}
}

// SourceStems returns exact relative stems, including the configured source
// directory for this output. Each suffix applies once to the original basename.
func (p *VideoRegistration) SourceStems(output string) []string {
	if p == nil || RecordingExtension(output) != ".mp4" {
		return nil
	}
	base := path.Base(output)
	stem := strings.TrimSuffix(base, path.Ext(base))
	outputDir := path.Dir(output)
	if p.ManagedPrefix != "" && !p.Managed(output) {
		return nil
	}
	sourceDirs := []string{outputDir}
	for _, rule := range p.OutputDirectories {
		if rule.OutputDirectory == outputDir && (p.ManagedPrefix == "" || p.Managed(path.Join(rule.SourceDirectory, "probe"))) {
			sourceDirs = append(sourceDirs, rule.SourceDirectory)
			break
		}
	}
	var stems []string
	for _, directory := range sourceDirs {
		stems = append(stems, p.sourceStems(directory, stem)...)
	}
	return stems
}

func recordingStem(directory, basename string) string {
	if directory == "." {
		return basename
	}
	return directory + "/" + basename
}

func (p *VideoRegistration) sourceStems(directory, stem string) []string {
	stems := []string{recordingStem(directory, stem)}
	for _, suffix := range p.OutputSuffixes {
		if source, found := strings.CutSuffix(stem, suffix); found && source != "" {
			stems = append(stems, recordingStem(directory, source))
		}
	}
	return stems
}

func (p *VideoRegistration) AutomaticOutputStems(source string) (sameDirectory, mapped []string) {
	if p == nil || RecordingExtension(source) == "" {
		return nil, nil
	}
	stem := strings.TrimSuffix(path.Base(source), path.Ext(source))
	if p.ManagedPrefix != "" {
		if !p.Managed(source) {
			return nil, nil
		}
		base := recordingStem(path.Dir(source), stem)
		sameDirectory = []string{base}
		for _, suffix := range p.OutputSuffixes {
			sameDirectory = append(sameDirectory, base+suffix)
		}
	}
	for _, rule := range p.AutomaticReplacements {
		if rule.SourceDirectory != path.Dir(source) {
			continue
		}
		base := recordingStem(rule.OutputDirectory, stem)
		names := []string{base}
		for _, suffix := range p.OutputSuffixes {
			names = append(names, base+suffix)
		}
		if rule.SourceDirectory == rule.OutputDirectory {
			sameDirectory = names
		} else {
			mapped = append(mapped, names...)
		}
	}
	return sameDirectory, mapped
}

func (p *VideoRegistration) AutomaticSourceStems(output string) []string {
	if p == nil || RecordingExtension(output) != ".mp4" {
		return nil
	}
	var stems []string
	stem := strings.TrimSuffix(path.Base(output), path.Ext(output))
	if p.ManagedPrefix != "" {
		if !p.Managed(output) {
			return nil
		}
		stems = p.sourceStems(path.Dir(output), stem)
	}
	for _, rule := range p.AutomaticReplacements {
		if rule.OutputDirectory == path.Dir(output) && (len(stems) == 0 || rule.SourceDirectory != rule.OutputDirectory) {
			stems = append(stems, p.sourceStems(rule.SourceDirectory, stem)...)
		}
	}
	return stems
}

func (c Config) validateAutomaticReplacements(root MonitorRoot) error {
	if root.VideoRegistration == nil || len(root.VideoRegistration.AutomaticReplacements) == 0 {
		return nil
	}
	invalid := errors.New("config_invalid_automatic_video_replacement")
	if !root.OnDemand || len(root.WatchDirectories) == 0 || c.VideoSharing == nil || !slices.Contains(c.VideoSharing.RootIDs, root.RootID) {
		return invalid
	}
	watched := func(directory string) bool {
		return slices.ContainsFunc(root.WatchDirectories, func(watch WatchDirectory) bool {
			return watch.Prefix == "." || directory == watch.Prefix || strings.HasPrefix(directory, watch.Prefix+"/")
		})
	}
	for _, rule := range root.VideoRegistration.AutomaticReplacements {
		if !watched(rule.SourceDirectory) || !watched(rule.OutputDirectory) {
			return invalid
		}
	}
	return nil
}
