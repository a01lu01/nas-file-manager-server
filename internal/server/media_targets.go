package server

import (
	"github.com/a01lu01/nas-file-manager-server/internal/store"
	"slices"
	"strings"
	"time"
)

// The registry allocates an opaque node ID on first heartbeat. A re-enrolment
// under the same principal or display name cannot inherit old assignments.
type dispatchNode struct {
	ID          string                       `json:"id"`
	Label       string                       `json:"label"`
	Online      bool                         `json:"online"`
	State       string                       `json:"state"`
	RootAllowed bool                         `json:"root_allowed"`
	Video       bool                         `json:"video"`
	HEIF        bool                         `json:"heif"`
	Profiles    []store.MediaEncodingProfile `json:"profiles,omitempty"`
}

func (s *Server) dispatchNodes(root string) []dispatchNode {
	s.fleet.mu.Lock()
	defer s.fleet.mu.Unlock()
	reg := s.fleet.registry.Load()
	out := []dispatchNode{}
	if reg == nil || root == "" {
		return out
	}
	now := time.Now().UnixMilli()
	for principal, p := range reg.Policies {
		worker, ok := s.configuredWorker(principal)
		if !ok || p.Mode != "managed" || p.ID == "" || p.Install == "" || reg.Removed[principal] {
			continue
		}
		n, seen := s.fleet.last[principal]
		b := n.Report
		opt := dispatchNode{ID: p.ID, Label: p.Label, State: p.State, RootAllowed: slices.Contains(worker.RootIDs, root),
			Online: seen && p.ID == b.NodeID && b.Protocol == p.Mode && now < n.At+int64(n.TTL)*1000,
			Video:  slices.Contains(p.Allow, "encoding"), HEIF: slices.Contains(p.Allow, "heif")}
		if opt.Label == "" {
			opt.Label = b.Name
		}
		if opt.Label == "" {
			opt.Label = principal
		}
		if reg.Draining[principal] {
			opt.State = "draining"
		} else if opt.Online && b.Intake == "paused" {
			opt.State = "paused"
		}
		if opt.Online {
			opt.HEIF = opt.HEIF && b.HEIF
			g := nodeGrant{p, n, reg.Presets}
			for _, v := range reg.Presets {
				if g.profile(v.MediaEncodingProfile) != nil {
					opt.Profiles = append(opt.Profiles, v.MediaEncodingProfile)
				}
			}
		}
		out = append(out, opt)
	}
	slices.SortFunc(out, func(a, b dispatchNode) int { return strings.Compare(a.ID, b.ID) })
	return out
}
func (s *Server) validDispatch(root string, targets []string, kind string, profile store.MediaEncodingProfile) bool {
	if len(targets) == 0 {
		return true
	}
	if len(targets) > 32 {
		return false
	}
	opts := s.dispatchNodes(root)
	slices.Sort(targets)
	for i, id := range targets {
		if i > 0 && targets[i-1] == id {
			return false
		}
		if !slices.ContainsFunc(opts, func(o dispatchNode) bool {
			if o.ID != id || !o.RootAllowed || o.State == "draining" {
				return false
			}
			if kind == "heif" {
				return o.HEIF
			}
			return o.Video && (!o.Online || slices.Contains(o.Profiles, profile))
		}) {
			return false
		}
	}
	return true
}
func targetsMatch(check store.MediaCheck, p nodePolicy) bool {
	return check.Inputs.TargetBindings == "" || (p.Mode == "managed" && p.ID != "" && slices.Contains(strings.Split(check.Inputs.TargetBindings, ","), p.ID))
}
func waitingForTarget(task store.MediaSummary, nodes []dispatchNode) bool {
	return len(task.Bindings) > 0 && task.State == "queued" && !slices.ContainsFunc(nodes, func(n dispatchNode) bool {
		if !n.RootAllowed || n.State != "ready" || !n.Online || !slices.Contains(task.Bindings, n.ID) {
			return false
		}
		if task.Kind == "heif" {
			return n.HEIF
		}
		return n.Video && slices.Contains(n.Profiles, task.Profile)
	})
}
