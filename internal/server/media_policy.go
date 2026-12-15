package server

import (
	"reflect"
	"slices"

	"github.com/a01lu01/nas-file-manager-server/internal/config"
)

func (s *Server) planAllowed(plan, old *config.MediaPlan, c config.Config) bool {
	validate := func(o config.MediaOptions, base *config.AutomaticMedia) bool {
		r := *base
		o.Apply(&r)
		if config.Flag(o.Notify) {
			if (o.To == nil || *o.To == "") && (c.MediaVerification == nil || c.MediaVerification.ReviewMailTo == "") {
				return false
			}
			if c.Administration == nil || c.Administration.Accounts == nil || c.Administration.Accounts.WelcomeMail == nil {
				return false
			}
		}
		if r.Criteria == (config.VideoCriteria{}) && o.Profile == nil {
			return true
		}
		if registry := s.fleet.registry.Load(); registry != nil {
			for _, p := range registry.Presets {
				if p.MediaEncodingProfile == r.Profile {
					return (r.Criteria.Triggers&2 == 0 || p.Settings.MaxShortEdge > 0) && (r.Criteria.Triggers&4 == 0 || p.Settings.MaxFPS > 0)
				}
			}
		}
		return r.Criteria == (config.VideoCriteria{}) && base.Profile == r.Profile
	}
	for _, v := range plan.Folders {
		base := c.FileMonitoring.AutomaticMediaFor(v.Root)
		if base == nil || !config.InsideMedia(base.Directory, v.Directory) {
			if old != nil && slices.ContainsFunc(old.Folders, func(f config.FolderPlan) bool { return reflect.DeepEqual(f, v) }) {
				continue
			}
			return false
		}
		if !validate(plan.Resolve(v.Root, v.Directory), base) {
			return false
		}
	}
	if m := c.FileMonitoring; m != nil {
		for _, r := range m.Roots {
			if r.AutomaticMedia != nil && !validate(plan.Resolve(r.RootID, r.AutomaticMedia.Directory), r.AutomaticMedia) {
				return false
			}
		}
	}
	return true
}
func (s *Server) stampFolders(next *config.Settings, resolved config.Config, now int64) {
	old, plan := s.mediaFilters.Options(), next.MediaFilters.Options()
	for _, p := range []*config.MediaPlan{old, plan} {
		if p == nil {
			continue
		}
		for _, v := range p.Folders {
			prev, cur := s.config.FileMonitoring.AutomaticMediaFor(v.Root), resolved.FileMonitoring.AutomaticMediaFor(v.Root)
			if cur == nil {
				continue
			}
			if prev != nil {
				a, b := *prev, *cur
				x, y := old.Resolve(v.Root, v.Directory), plan.Resolve(v.Root, v.Directory)
				x.Apply(&a)
				y.Apply(&b)
				if a == b && reflect.DeepEqual(x.Mode, y.Mode) {
					continue
				}
			}
			next.MediaSince[v.Root+"/"+v.Directory] = now
		}
	}
}
