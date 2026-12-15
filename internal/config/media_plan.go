package config

import (
	"net/mail"
	"path"
	"sort"
	"strings"
)

// These are administrator preferences, never a source of filesystem authority.
type MediaOptions struct {
	Mode             *string               `json:"mode,omitempty"`
	Profile          *MediaEncodingProfile `json:"profile,omitempty"`
	Size             *MediaFilter          `json:"size,omitempty"`
	Extension        *string               `json:"extension,omitempty"`
	Exclude          *string               `json:"exclude,omitempty"`
	Criteria         *VideoCriteria        `json:"criteria,omitempty"`
	History          *bool                 `json:"history,omitempty"`
	Early            *bool                 `json:"early,omitempty"`
	Saving           *bool                 `json:"saving,omitempty"`
	Minimum          *int                  `json:"minimum,omitempty"`
	Naming           *bool                 `json:"naming,omitempty"`
	Destination      *string               `json:"destination,omitempty"`
	Suffix           *string               `json:"suffix,omitempty"`
	Cleanup          *bool                 `json:"cleanup,omitempty"`
	Hours            *int                  `json:"hours,omitempty"`
	Notify           *bool                 `json:"notify,omitempty"`
	To               *string               `json:"to,omitempty"`
	NotifyOnlyIssues *bool                 `json:"notify_only_issues,omitempty"`
}
type FolderPlan struct {
	Root      string       `json:"root"`
	Directory string       `json:"directory"`
	Options   MediaOptions `json:"options"`
}
type MediaPlan struct {
	CleanupEpoch string       `json:"cleanup_epoch,omitempty"`
	Global       MediaOptions `json:"global"`
	Folders      []FolderPlan `json:"folders,omitempty"`
	Aggregate    *bool        `json:"aggregate,omitempty"`
	Adaptive     bool         `json:"adaptive,omitempty"`
	Ceiling      int          `json:"ceiling,omitempty"`
	Floor        int          `json:"floor,omitempty"`
	Busy         int          `json:"busy,omitempty"`
	Cool         int          `json:"cool,omitempty"`
}

func Flag(b *bool) bool { return b != nil && *b }
func InsideMedia(dir, name string) bool {
	return dir == "." || dir == name || strings.HasPrefix(name, dir+"/")
}
func CleanMediaPath(dir string) bool {
	if dir == "" || len(dir) > 2048 || path.IsAbs(dir) || path.Clean(dir) != dir || dir == ".." || strings.HasPrefix(dir, "../") || strings.ContainsAny(dir, "\\\x00\r\n") {
		return false
	}
	for _, part := range strings.Split(dir, "/") {
		if strings.EqualFold(part, "@eaDir") || strings.EqualFold(part, "#recycle") || strings.HasPrefix(part, ".nfm-") {
			return false
		}
	}
	return true
}
func (o MediaOptions) valid() bool {
	if o.Mode != nil && *o.Mode != "manual" && *o.Mode != "assess" && *o.Mode != "automatic" || o.Profile != nil && !o.Profile.Valid() || o.Size != nil && !o.Size.valid() || o.Criteria != nil && !o.Criteria.Valid() {
		return false
	}
	if o.Extension != nil && *o.Extension != "" && *o.Extension != "mp4" && *o.Extension != "mov" {
		return false
	}
	if o.Exclude != nil && (len(*o.Exclude) > 256 || strings.ContainsAny(*o.Exclude, "/\\\r\n\x00")) {
		return false
	}
	if o.Destination != nil && *o.Destination != "" && !CleanMediaPath(*o.Destination) || o.Suffix != nil && (len(*o.Suffix) > 80 || strings.ContainsAny(*o.Suffix, "/\\\x00\r\n")) {
		return false
	}
	if o.Suffix != nil && (strings.HasSuffix(strings.ToLower(*o.Suffix), ".mp4") || strings.HasSuffix(strings.ToLower(*o.Suffix), ".mov")) {
		return false
	}
	if o.To != nil && *o.To != "" {
		addr, err := mail.ParseAddress(*o.To)
		if err != nil || addr.Address != *o.To || len(*o.To) > 254 || strings.ContainsAny(*o.To, "\r\n\x00") {
			return false
		}
	}
	return (o.Hours == nil || *o.Hours > 0 && *o.Hours <= 8760) && (o.Minimum == nil || *o.Minimum >= 0 && *o.Minimum <= 100)
}
func (p *MediaPlan) valid() bool {
	if p == nil {
		return true
	}
	if !p.Global.valid() || len(p.Folders) > 128 || p.Adaptive && (p.Floor < 1 || p.Ceiling < p.Floor || p.Ceiling > 4096 || p.Busy < 1 || p.Busy > 256 || p.Cool < 1 || p.Cool > 600) {
		return false
	}
	seen := map[[2]string]bool{}
	for _, v := range p.Folders {
		key := [2]string{v.Root, v.Directory}
		if seen[key] || v.Root == "" || len(v.Root) > 256 || !CleanMediaPath(v.Directory) || !v.Options.valid() {
			return false
		}
		seen[key] = true
	}
	return true
}
func (o MediaOptions) Apply(r *AutomaticMedia) {
	if o.Mode != nil {
		r.Dispatch = *o.Mode
		if r.Dispatch == "assess" {
			r.Dispatch = "manual"
		}
	}
	if o.Profile != nil {
		r.Profile = *o.Profile
	}
	if o.Size != nil {
		o.Size.apply(r)
	}
	if o.Extension != nil {
		r.Extension = *o.Extension
	}
	if o.Exclude != nil {
		r.Exclude = *o.Exclude
	}
	if o.Criteria != nil {
		r.Criteria = *o.Criteria
	}
}
func (p *MediaPlan) Resolve(root, name string) MediaOptions {
	if p == nil {
		return MediaOptions{}
	}
	v := p.Global
	var match []FolderPlan
	for _, f := range p.Folders {
		if f.Root == root && InsideMedia(f.Directory, name) {
			match = append(match, f)
		}
	}
	sort.Slice(match, func(i, j int) bool {
		return match[i].Directory == "." && match[j].Directory != "." || match[j].Directory != "." && len(match[i].Directory) < len(match[j].Directory)
	})
	for _, f := range match {
		v.merge(f.Options)
	}
	return v
}
func (o *MediaOptions) merge(v MediaOptions) {
	if v.Mode != nil {
		o.Mode = v.Mode
	}
	if v.Profile != nil {
		o.Profile = v.Profile
	}
	if v.Extension != nil {
		o.Extension = v.Extension
	}
	if v.Exclude != nil {
		o.Exclude = v.Exclude
	}
	if v.Criteria != nil {
		o.Criteria = v.Criteria
	}
	if v.History != nil {
		o.History = v.History
	}
	if v.Early != nil {
		o.Early = v.Early
	}
	if v.Saving != nil {
		o.Saving = v.Saving
	}
	if v.Minimum != nil {
		o.Minimum = v.Minimum
	}
	if v.Naming != nil {
		o.Naming = v.Naming
	}
	if v.Destination != nil {
		o.Destination = v.Destination
	}
	if v.Suffix != nil {
		o.Suffix = v.Suffix
	}
	if v.Cleanup != nil {
		o.Cleanup = v.Cleanup
	}
	if v.Hours != nil {
		o.Hours = v.Hours
	}
	if v.Notify != nil {
		o.Notify = v.Notify
	}
	if v.To != nil {
		o.To = v.To
	}
	if v.NotifyOnlyIssues != nil {
		o.NotifyOnlyIssues = v.NotifyOnlyIssues
	}

	if v.Size != nil {
		var cur MediaFilter
		if o.Size != nil {
			cur = *o.Size
		}
		if v.Size.MinBytes != nil {
			cur.MinBytes = v.Size.MinBytes
		}
		if v.Size.MaxBytes != nil {
			cur.MaxBytes = v.Size.MaxBytes
		}
		if v.Size.SkipBitrateBPS != nil {
			cur.SkipBitrateBPS = v.Size.SkipBitrateBPS
		}
		o.Size = &cur
	}
}
func (f *MediaFilters) Options() *MediaPlan {
	if f == nil {
		return nil
	}
	return f.Plan
}
