package server

import (
	"maps"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/a01lu01/nas-file-manager-server/internal/config"
	"github.com/a01lu01/nas-file-manager-server/internal/store"
)

type nodeView struct {
	Rotatable    bool          `json:"rotatable"`
	Principal    string        `json:"principal"`
	Policy       nodePolicy    `json:"policy"`
	AllowedRoots []string      `json:"allowed_roots"`
	Snapshot     *nodeSnapshot `json:"snapshot,omitempty"`
	Online       bool          `json:"online"`
	Available    bool          `json:"available"`
}

func (s *Server) workerScope(w config.MediaVerificationWorker) []string {
	roots := slices.Clone(w.RootIDs)
	if w.FollowMediaWatches && s.config.FileMonitoring != nil {
		for _, r := range s.config.FileMonitoring.Roots {
			if r.ManagedWatch && !slices.Contains(roots, r.RootID) {
				roots = append(roots, r.RootID)
			}
		}
	}
	return roots
}

func (s *Server) workerRoots(id string) []string {
	roots := []string{}
	if m := s.config.MediaVerification; m != nil {
		for _, w := range m.Workers {
			if w.PrincipalID == id {
				return s.workerScope(w)
			}
			roots = append(roots, s.workerScope(w)...)
		}
	}
	slices.Sort(roots)
	return slices.Compact(roots)
}

func (s *Server) mediaCenter(w http.ResponseWriter, r *http.Request) {
	if !s.settingsAccess(w, r) {
		return
	}
	tasks, err := s.store.MediaQueue(r.Context(), r.URL.Query().Get("id"))
	if err != nil {
		fail(w, r, "storage_failure")
		return
	}
	f := &s.fleet
	f.mu.Lock()
	if r.URL.Query().Get("watch") == "1" {
		// Any number of foreground clients share the same sampling window.
		f.viewUntil = time.Now().Add(15 * time.Second).UnixMilli()
	}
	c := f.registry.Load()
	ids := slices.Collect(maps.Keys(c.Policies))
	if m := s.config.MediaVerification; m != nil {
		for _, worker := range m.Workers {
			ids = append(ids, worker.PrincipalID)
		}
	}
	slices.Sort(ids)
	nodes := []nodeView{}
	for _, id := range slices.Compact(ids) {
		worker, ok := s.configuredWorker(id)
		if !ok {
			continue
		}
		p, ok := c.Policies[id]
		if !ok {
			p = defaultPolicy(worker)
			if p.Mode == "" {
				p.Mode = "legacy"
			}
		}
		p.Roots = worker.RootIDs
		v := nodeView{Rotatable: c.Secrets[id] != "", Principal: id, Policy: p, AllowedRoots: s.workerRoots(id)}
		if b, ok := f.last[id]; ok {
			v.Snapshot = &b
			v.Online = time.Now().UnixMilli() < b.At+int64(b.TTL)*1000
			credential, found := s.credential(id)
			v.Available = v.Online && found && credential.Enabled && b.Report.FreeSlots > 0 && p.State == "ready" && b.Report.Intake != "paused" && b.Report.Budget != nil && *b.Report.Budget > 0 && len(worker.RootIDs) > 0 && len(p.Allow) > 0
		}
		nodes = append(nodes, v)
	}
	f.mu.Unlock()
	w.Header().Set("Cache-Control", "no-store")
	hasRules := false
	rules := map[string]config.AutomaticMedia{}
	assess := map[string]bool{}
	active := map[string][]map[string]any{}
	if m := s.config.FileMonitoring; m != nil {
		for _, entry := range m.Roots {
			if entry.AutomaticMedia != nil {
				hasRules = true
				rules[entry.RootID] = *entry.AutomaticMedia
				if scope, ok := s.mediaAssessmentScope(entry.RootID); ok {
					for _, item := range append([]store.MediaAssessmentScope{scope}, scope.Variants...) {
						active[entry.RootID] = append(active[entry.RootID], map[string]any{"rule": item.Rule, "manual": item.ManualOnly, "history": !item.NoHistory, "early": item.Early})
					}
				}
				assess[entry.RootID] = s.mediaFilters.Assess(entry.RootID)
				if opt := s.mediaFilters.Options().Resolve(entry.RootID, entry.AutomaticMedia.Directory); opt.Mode != nil {
					assess[entry.RootID] = *opt.Mode == "assess"
				}
			}
		}
	}
	roots := s.workerRoots("")
	prefixes := make(map[string]string)
	for _, root := range roots {
		if prefix := s.recordingRules(root).ManagedPrefix; prefix != "" && prefix != "." {
			prefixes[root] = prefix
		}
	}
	raw, err := s.store.ReadSettings(r.Context())
	if err != nil {
		fail(w, r, "storage_failure")
		return
	}
	send(w, 200, map[string]any{"server_instance": s.store.InstanceID, "public_url": s.config.PublicURL, "effective_rules": active, "rules": rules, "assess_manual": assess, "needs_restart": config.KeyHash(raw) != s.settingsRevision, "has_rules": hasRules, "revision": c.Revision, "nodes": nodes, "tasks": tasks, "presets": c.Presets, "roots": roots, "watch_prefixes": prefixes, "transfers": s.mediaLimit(), "max_transfers": cap(s.mediaReaders), "active_transfers": len(s.mediaReaders), "output_enabled": s.mediaOutput != nil})
}

type mediaChange struct {
	Op        string     `json:"op"`
	Revision  string     `json:"revision"`
	ID        string     `json:"id"`
	Policy    nodePolicy `json:"policy"`
	Profile   nodePreset `json:"profile"`
	Priority  int        `json:"priority"`
	Transfers int        `json:"transfers"`
}

func validSubset(list, allowed []string) bool {
	for i, item := range list {
		if slices.Contains(list[:i], item) || !slices.Contains(allowed, item) {
			return false
		}
	}
	return true
}
func (s *Server) manageMedia(w http.ResponseWriter, r *http.Request) {
	if !s.settingsAccess(w, r) {
		return
	}
	var in mediaChange
	if !decode(w, r, &in) {
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	if slices.Contains([]string{"priority", "cancel", "retry"}, in.Op) {
		if err := s.store.PrioritizeMedia(r.Context(), in.ID, in.Op, in.Priority, time.Now().UnixMilli()); err != nil {
			mediaCheckFailure(w, r, err)
			return
		}
		send(w, 200, map[string]bool{"ok": true})
		return
	}
	f := &s.fleet
	f.mu.Lock()
	reply, code := s.applyMediaChange(r, in)
	f.mu.Unlock()
	if code != "" {
		fail(w, r, code)
		return
	}
	send(w, 200, reply)
}
func (s *Server) applyMediaChange(r *http.Request, in mediaChange) (map[string]string, string) {
	f := &s.fleet
	current := f.registry.Load()
	if in.Revision != current.Revision {
		return nil, "conflict"
	}
	c := *current
	c.Policies = maps.Clone(c.Policies)
	c.Secrets = maps.Clone(c.Secrets)
	c.Presets = slices.Clone(c.Presets)
	key := ""
	switch in.Op {
	case "preset":
		if !in.Profile.normalize() {
			return nil, "invalid_request"
		}
		if !slices.ContainsFunc(c.Presets, func(p nodePreset) bool { return p.MediaEncodingProfile == in.Profile.MediaEncodingProfile }) {
			if len(c.Presets) >= 16 {
				return nil, "conflict"
			}
			c.Presets = append(c.Presets, in.Profile)
		}
	case "transfers":
		if in.Transfers < 1 || in.Transfers > cap(s.mediaReaders) {
			return nil, "invalid_request"
		}
		c.Transfers = in.Transfers
	case "register", "policy", "rotate":
		var old nodePolicy
		if in.Op == "register" {
			if len(c.Policies) >= 128 {
				return nil, "conflict"
			}
			in.ID = "node-" + store.ID()[:18]
			if _, ok := s.credential(in.ID); ok {
				return nil, "conflict"
			}
		} else {
			worker, ok := s.configuredWorker(in.ID)
			if !ok || !nodeProtocol(worker) {
				return nil, "permission_denied"
			}
			old, ok = c.Policies[in.ID]
			if !ok {
				old = defaultPolicy(worker)
			}
		}
		if in.Op != "rotate" {
			p := in.Policy

			if in.Op == "register" && p.Mode == "" {
				p.Mode = "managed"
			}
			if in.Op == "policy" {
				p.Mode = old.Mode
			}
			p.Install, p.ID = old.Install, old.ID
			if p.Allow == nil {
				p.Allow = []string{}
			}
			if slices.Contains(p.Allow, "automatic_encoding") && !slices.Contains(p.Allow, "assessment") {
				return nil, "invalid_request"
			}
			p.Label = strings.TrimSpace(p.Label)
			if !slices.Contains([]string{"managed", "observe"}, p.Mode) || !slices.Contains([]string{"ready", "paused", "disabled"}, p.State) || len(p.Roots) < 1 || len(p.Roots) > 160 || len(p.Label) > 128 || !validSubset(p.Roots, s.workerRoots(in.ID)) || !validSubset(p.Allow, nodeKinds) {
				return nil, "invalid_request"
			}
			p.Pinned = in.Op == "register" || !validSubset(s.workerRoots(in.ID), p.Roots)
			c.Policies[in.ID] = p
		}
		if in.Op != "policy" {
			// Existing file-based credentials rotate by the established reload route.
			if in.Op == "rotate" && c.Secrets[in.ID] == "" {
				return nil, "permission_denied"
			}
			key = "nfm." + in.ID + "." + store.ID() + store.ID()
			c.Secrets[in.ID] = config.KeyHash(key)
		}
	default:
		return nil, "invalid_request"
	}
	if !s.saveFleet(r.Context(), &c) {
		return nil, "storage_failure"
	}
	if in.Op == "rotate" {
		delete(f.last, in.ID)
	}
	return map[string]string{"revision": c.Revision, "id": in.ID, "key": key, "server_instance": s.store.InstanceID, "public_url": s.config.PublicURL, "label": c.Policies[in.ID].Label}, ""
}
func (s *Server) mediaLimit() int {
	if c := s.fleet.registry.Load(); c != nil && c.Transfers > 0 {
		return min(c.Transfers, cap(s.mediaReaders))
	}
	return cap(s.mediaReaders)
}
