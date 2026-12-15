package config

import "errors"

// Nil means inherit. A zero maximum must be an explicit administrator choice.
type MediaFilter struct {
	MinBytes       *int64 `json:"min_bytes,omitempty"`
	MaxBytes       *int64 `json:"max_bytes,omitempty"`
	SkipBitrateBPS *int64 `json:"skip_bitrate_bps,omitempty"`
	AssessManual   *bool  `json:"assess_manual,omitempty"`
}
type MediaFilters struct {
	Plan          *MediaPlan             `json:"plan,omitempty"`
	Default       MediaFilter            `json:"default"`
	Roots         map[string]MediaFilter `json:"roots,omitempty"`
	CapacityBytes *int64                 `json:"capacity_bytes,omitempty"`
	RetainHours   *int                   `json:"retain_hours,omitempty"`
}

func (f MediaFilter) valid() bool {
	const maxValue = 1<<53 - 1
	return (f.MinBytes == nil || *f.MinBytes > 0 && *f.MinBytes <= maxValue) &&
		(f.MaxBytes == nil || *f.MaxBytes >= 0 && *f.MaxBytes <= maxValue) &&
		(f.SkipBitrateBPS == nil || *f.SkipBitrateBPS > 0 && *f.SkipBitrateBPS <= maxValue) &&
		(f.MinBytes == nil || f.MaxBytes == nil || *f.MaxBytes == 0 || *f.MinBytes <= *f.MaxBytes)
}
func (f MediaFilter) apply(rule *AutomaticMedia) {
	if f.MinBytes != nil {
		rule.MinBytes = *f.MinBytes
	}
	if f.MaxBytes != nil {
		rule.MaxBytes = *f.MaxBytes
	}
	if f.SkipBitrateBPS != nil {
		rule.SkipBitrateBPS = *f.SkipBitrateBPS
	}
}
func (f *MediaFilters) Assess(id string) bool {
	if f == nil {
		return false
	}
	value := f.Default.AssessManual
	if v := f.Roots[id].AssessManual; v != nil {
		value = v
	}
	return value != nil && *value
}
func (c *Config) ApplyMediaFilters(f *MediaFilters) error {
	if f == nil {
		return nil
	}
	invalid := errors.New("invalid_media_filters")
	if !f.Plan.valid() || !f.Default.valid() || len(f.Roots) > 1024 || f.RetainHours != nil && (*f.RetainHours < 1 || *f.RetainHours > 8760) {
		return invalid
	}
	for k, v := range f.Roots {
		if k == "" || len(k) > 256 || !v.valid() {
			return invalid
		}
	}
	if f.CapacityBytes != nil {
		if *f.CapacityBytes < 1 || *f.CapacityBytes > 1<<53-1 || c.MediaVerification == nil || c.MediaVerification.OutputStorage == nil {
			return invalid
		}
		c.MediaVerification.OutputStorage.CapacityBytes = *f.CapacityBytes
	}
	if c.FileMonitoring != nil {
		for _, entry := range c.FileMonitoring.Roots {
			if r := entry.AutomaticMedia; r != nil {
				f.Default.apply(r)
				f.Roots[entry.RootID].apply(r)
				if f.Plan != nil {
					opt := f.Plan.Resolve(entry.RootID, r.Directory)
					opt.Apply(r)
					for _, v := range f.Plan.Folders {
						if v.Root != entry.RootID || !InsideMedia(r.Directory, v.Directory) {
							continue
						}
						child := *r
						child.Directory = v.Directory
						f.Plan.Resolve(v.Root, v.Directory).Apply(&child)
						if !child.valid() {
							return invalid
						}
					}
				}
				if !r.valid() {
					return invalid
				}
			}
		}
	}
	return nil
}
