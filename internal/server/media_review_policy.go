package server

import (
	"context"
	"github.com/a01lu01/nas-file-manager-server/internal/config"
	"github.com/a01lu01/nas-file-manager-server/internal/store"
	"path"
	"reflect"
)

func cleanupEpoch(next, old *config.MediaPlan) string {
	type policy struct {
		Enabled *bool
		Hours   *int
	}
	rules := func(plan *config.MediaPlan) map[[2]string]policy {
		m := map[[2]string]policy{}
		if plan != nil {
			put := func(k [2]string, v config.MediaOptions) {
				if v.Cleanup != nil || v.Hours != nil {
					m[k] = policy{v.Cleanup, v.Hours}
				}
			}
			put([2]string{}, plan.Global)
			for _, v := range plan.Folders {
				put([2]string{v.Root, v.Directory}, v.Options)
			}
		}
		return m
	}
	if !reflect.DeepEqual(rules(next), rules(old)) {
		return store.ID()
	}
	if old != nil {
		return old.CleanupEpoch
	}
	return ""
}
func (s *Server) canScheduleCleanup(ctx context.Context, args jobRequest) bool {
	plan := s.mediaFilters.Options()
	if plan == nil {
		return args.CleanupEpoch == ""
	}
	if plan.CleanupEpoch != args.CleanupEpoch {
		return false
	}
	opt := plan.Resolve(args.RootID, args.Source)
	raw, err := s.store.ReadSettings(ctx)
	return err == nil && config.KeyHash(raw) == s.settingsRevision && (opt.Cleanup == nil || *opt.Cleanup) && (opt.Hours == nil || args.RetainHours >= *opt.Hours)
}

func belowMinimum(opt config.MediaOptions, source, output int64) bool {
	if !config.Flag(opt.Saving) {
		return false
	}
	if source <= 0 || output <= 0 {
		return true
	}
	percent := int64(15)
	if opt.Minimum != nil {
		percent = int64(*opt.Minimum)
	}
	// Floor the allowed output, not the displayed percentage. Avoid int64 overflow.
	keep := 100 - percent
	return output > source/100*keep+source%100*keep/100
}
func suggestedOutput(opt config.MediaOptions, name string) (string, string) {
	suffix, dir := config.DefaultMediaSuffix, path.Dir(name)
	if config.Flag(opt.Naming) {
		if opt.Destination != nil && *opt.Destination != "" {
			dir = *opt.Destination
		}
		if opt.Suffix != nil && *opt.Suffix != "" {
			suffix = *opt.Suffix
		}
	}
	if opt.ResolvedSaveMode() == "directory" && opt.ValidSaveTarget() {
		dir = *opt.SaveDirectory
	}
	return mediaJPEGOrMP4Name(name, suffix, ".mp4"), dir
}

type mediaMetrics struct {
	Codec    string `json:"codec,omitempty"`
	Width    int    `json:"width,omitempty"`
	Height   int    `json:"height,omitempty"`
	FPS      int    `json:"fps,omitempty"`
	Bitrate  int64  `json:"bps,omitempty"`
	Duration int64  `json:"duration_ms,omitempty"`
	Reason   string `json:"reason"`
	Requests int    `json:"requests,omitempty"`
	Bytes    int64  `json:"bytes,omitempty"`
	Fallback string `json:"fallback,omitempty"`
}

func (v *automaticMediaView) fillPolicy(c store.MediaCheck, opt config.MediaOptions) {
	if a := c.Inputs.Assessment; a != nil {
		v.Folder = a.Folder
	}
	v.ProposedName, v.ProposedParent = suggestedOutput(opt, v.Path)
	if opt.Cleanup != nil {
		n := 0
		if *opt.Cleanup {
			n = 24
			if opt.Hours != nil {
				n = *opt.Hours
			}
		}
		v.Retention = &n
	}
	if c.Report != nil && c.Report.Assessment != nil {
		a := c.Report.Assessment
		v.Metrics = &mediaMetrics{a.Codec, a.Width, a.Height, a.FPSMilli, a.BitrateBPS, a.Source.DurationMS, a.Reason, a.RangeRequests, a.RangeBytes, a.ProbeFallback}
	}
}
func (s *Server) reviewRecipient(opt config.MediaOptions, issue bool) string {
	if s.config.SMTPSettings() == nil || opt.Notify != nil && !*opt.Notify || config.Flag(opt.NotifyOnlyIssues) && !issue {
		return ""
	}
	if opt.To != nil && *opt.To != "" && config.Flag(opt.Notify) {
		return *opt.To
	}
	if s.config.MediaVerification != nil {
		return s.config.MediaVerification.ReviewMailTo
	}
	return ""
}
func (s *Server) reviewOptions(ctx context.Context, c store.MediaCheck) (config.MediaOptions, string, bool) {
	if c.Inputs.Assessment == nil || !s.mediaRootConfigured(c.RootID) {
		return config.MediaOptions{}, "", false
	}
	src := c.Inputs.Source
	item, e := s.store.GetMonitorCandidate(ctx, c.RootID, src.RootRevision, c.Inputs.Assessment.CandidateID)
	if e != nil || item.Version != src.Version || item.Identity != src.Identity || !s.mediaPathsAllowed(c.RootID, item.Path) {
		return config.MediaOptions{}, "", false
	}
	return s.mediaFilters.Options().Resolve(c.RootID, item.Path), item.Path, true
}
func (s *Server) mailDestination(ctx context.Context, c store.MediaCheck) string {
	opt, _, ok := s.reviewOptions(ctx, c)
	if !ok || c.Report == nil {
		return ""
	}
	return s.reviewRecipient(opt, c.Report.Outcome != "decoded" || belowMinimum(opt, c.Inputs.Source.SizeBytes, c.Report.Evidence.Candidate.SizeBytes))
}
