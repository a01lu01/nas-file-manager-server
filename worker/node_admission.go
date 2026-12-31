package main

import (
	"context"
	"runtime"
	"slices"
	"strings"
	"time"
)

func (c settings) videoCodecs(ctx context.Context, program, flag string, known ...string) []string {
	call, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	out, err := c.runTool(call, c.Directory, program, 256<<10, "-hide_banner", flag)
	if err != nil {
		return nil
	}
	var found []string
	for line := range strings.SplitSeq(string(out), "\n") {
		cols := strings.Fields(line)
		if len(cols) > 1 && strings.HasPrefix(cols[0], "V") && slices.Contains(known, cols[1]) && !slices.Contains(found, cols[1]) {
			found = append(found, cols[1])
		}
	}
	return found
}

// Keep the Server's legacy preset range. The node applies its own limit when encoding.
const maxManagedProfileThreads = 512

func (w *workArea) canEncode(p selectedProfile) bool {
	if _, ok := cpuCount(w.c.CPUList); !ok || !p.Settings.valid(maxManagedProfileThreads) ||
		!validProfileName(p.Name) || !slices.Contains(w.node.tools, p.Settings.Encoder) {
		return false
	}
	exact, err := (settings{EncodingProfiles: map[string]encodingProfile{p.Name: p.Settings}}).selectProfile(p.Name)
	return err == nil && exact.profileReference == p.profileReference
}

func (w *workArea) allowedProfiles() []profileReference {
	if w.node == nil {
		return w.profileRefs()
	}
	var out []profileReference
	if w.node.managed() {
		w.node.mu.RLock()
		defer w.node.mu.RUnlock()
		for _, p := range w.node.profiles {
			if w.c.codecEnabled(p.Settings.Encoder) {
				out = append(out, p.profileReference)
			}
		}
		return out
	}
	for _, ref := range w.profileRefs() {
		if item, err := w.boundProfile(ref); err == nil && w.canEncode(item) && w.c.codecEnabled(item.Settings.Encoder) {
			out = append(out, ref)
		}
	}
	return out
}

// Device discovery must not start a hardware session. FFmpeg's encoder
// list is a build inventory, so intersect it with read-only device data.
func hardwareCandidates(ctx context.Context) []string {
	if runtime.GOOS == "darwin" {
		return []string{"h264_videotoolbox", "hevc_videotoolbox"}
	}
	var candidates []string
	probe, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	if len(readAdapters(probe)) > 0 {
		candidates = append(candidates, "h264_nvenc", "hevc_nvenc")
	}
	return append(candidates, displayEncoders()...)
}

func (w *workArea) attachControl(ctx context.Context) error {
	n, err := newControl(w, w.c.availableEncoders(ctx))
	if err != nil {
		return err
	}
	w.node = n
	if w.shared != nil && w.shared.client != nil && w.c.Shared.GPUFFmpeg != "" {
		n.nvenc = len(w.c.videoCodecs(ctx, w.c.Shared.GPUFFmpeg, "-encoders", "h264_nvenc")) > 0
	}
	if n.protocol != "legacy" {
		n.decoders = w.c.videoCodecs(ctx, w.c.FFmpeg, "-decoders", "hevc", "h264", "vp9", "av1", "mpeg4", "mjpeg", "png", "webp")
		if w.shared == nil {
			for _, enc := range w.c.videoCodecs(ctx, w.c.FFmpeg, "-encoders", hardwareCandidates(ctx)...) {
				if !slices.Contains(n.tools, enc) {
					n.tools = append(n.tools, enc)
				}
				if !slices.Contains(n.hwEncoders, enc) {
					n.hwEncoders = append(n.hwEncoders, enc)
				}
				if backend := hardwareBackendOfEncoder(enc); backend != "" {
					if backend == "nvenc" {
						n.nvenc = true
					}
					if !slices.Contains(n.hwBackends, backend) {
						n.hwBackends = append(n.hwBackends, backend)
					}
				}
			}
			if len(n.hwBackends) > 1 {
				order := []string{"videotoolbox", "nvenc", "qsv", "amf"}
				slices.SortFunc(n.hwBackends, func(a, b string) int {
					return slices.Index(order, a) - slices.Index(order, b)
				})
			}
		}
	}
	return nil
}

func claimKind(l lease) string {
	switch {
	case l.assessing():
		return "assessment"
	case l.encoding() && l.Check.Assessment != nil:
		return "automatic_encoding"
	case l.encoding():
		return "encoding"
	default:
		return "verification"
	}
}

type assignment struct {
	SourceID string           `json:"source_id,omitempty"`
	Reuse    *reuseGrant      `json:"reuse,omitempty"`
	NodeID   string           `json:"node_id"`
	Profile  *selectedProfile `json:"profile,omitempty"`
	Backends []string         `json:"backends,omitempty"`
}

func (w *workArea) assignedProfile(l lease) (selectedProfile, error) {
	if a := l.Dispatch; a != nil {
		if a.Profile == nil || a.Profile.profileReference != l.Check.Profile || w.node == nil || !w.canEncode(*a.Profile) {
			return selectedProfile{}, fault("encoding_profile_unavailable")
		}
		return *a.Profile, nil
	}
	return w.boundProfile(l.Check.Profile)
}

func (w *workArea) admit(l lease, fresh bool) error {
	n := w.node
	if n == nil {
		return nil
	}
	// Pausing intake does not abandon a previously issued lease.
	if fresh && !w.accepts(claimKind(l)) || !fresh && n.managed() && !w.mayResume(claimKind(l)) {
		return fault("task_not_allowed")
	}
	if err := w.checkLocalBudget(); err != nil {
		return err
	}
	if a := l.Dispatch; a != nil {
		if !n.managed() || !n.owns(a.NodeID) {
			return fault("node_identity_mismatch")
		}
		if a.Reuse != nil && (!l.encoding() || !hexToken(a.SourceID, 64) || !hexToken(a.Reuse.SHA, 64) || !hexToken(a.Reuse.Attempt, 32) || !hexToken(a.Reuse.Check, 32)) {
			return fault("reuse_grant_invalid")
		}
		if l.encoding() {
			// This implementation always requires CPU for verification and as
			// the safe encoder. Never silently change a GPU-only job to CPU.
			if !slices.Contains(a.Backends, "cpu") {
				return fault("backend_unavailable")
			}
			for _, name := range a.Backends {
				switch name {
				case "cpu", "nvdec-nvenc", "amf", "qsv", "videotoolbox":
				default:
					return fault("backend_unavailable")
				}
			}
		}
	} else if n.managed() {
		return fault("dispatch_required")
	}
	if l.encoding() || l.assessing() {
		p, err := w.assignedProfile(l)
		if err != nil || !w.canEncode(p) {
			return fault("encoding_profile_unavailable")
		}
		if fresh && !slices.Contains(w.allowedProfiles(), l.Check.Profile) {
			return fault("encoding_profile_changed")
		}
	}
	return nil
}

func (w *workArea) requestLease(ctx context.Context, api *apiClient, budget int64) (lease, time.Time, time.Duration, error) {
	if w.draining() {
		return lease{}, time.Time{}, time.Second, nil
	}
	if w.node == nil {
		return api.claim(ctx, budget, w.profileRefs()...)
	}
	if w.node.managed() && !api.reports {
		return lease{}, time.Time{}, 0, fault("worker_capability_missing")
	}
	client := *api
	client.kinds = ""
	client.assessments = !secondEncode(ctx) && api.assessments && w.accepts("assessment")
	client.autoEncodes = api.autoEncodes && client.assessments && w.accepts("automatic_encoding")
	verify := !secondEncode(ctx) && w.accepts("verification")
	encode := api.outputs && w.accepts("encoding")
	var refs []profileReference
	if encode || client.assessments {
		refs = w.allowedProfiles()
		if secondEncode(ctx) {
			w.node.mu.RLock()
			refs = slices.DeleteFunc(refs, func(ref profileReference) bool {
				return !slices.ContainsFunc(w.node.profiles, func(p selectedProfile) bool { return p.profileReference == ref && p.Settings.Encoder == "libx264" })
			})
			w.node.mu.RUnlock()
		}
	}
	var kinds []string
	if verify {
		kinds = append(kinds, "verification")
	}
	if len(refs) > 0 {
		if encode {
			kinds = append(kinds, "encoding")
		}
		if client.assessments {
			kinds = append(kinds, "assessment")
		}
		if client.autoEncodes {
			kinds = append(kinds, "automatic_encoding")
		}
	}
	// The legacy request implicitly opts in to verification, and sending
	// profiles also opts in to manual encodes. Never overclaim either.
	if len(kinds) == 0 || !api.filter && len(refs) > 0 && (!verify && w.node.canStart("verification") || !encode && w.node.canStart("encoding")) {
		return lease{}, time.Time{}, 5 * time.Second, nil
	}
	if secondEncode(ctx) && !w.owner().slots.primaryGPU.Load() {
		return lease{}, time.Time{}, 3 * time.Second, nil
	}
	if api.filter {
		client.kinds = strings.Join(kinds, ",")
	}
	g := w.owner().desk
	open, ask, serial := g.mode(time.Now())
	if !open {
		return lease{}, time.Time{}, 5 * time.Second, nil
	}
	targeted := ask || g.avoidReturned(time.Now())
	if targeted {
		id, err := w.queueChoice(ctx, &client, budget, kinds, refs, serial)
		if err != nil || id == "" {
			if err != nil {
				g.message("offerUnavailable")
			}
			return lease{}, time.Time{}, 8 * time.Second, err
		}
		client.preferred = id
		if w.draining() || secondEncode(ctx) && !w.owner().slots.primaryGPU.Load() {
			g.message("offerGone")
			return lease{}, time.Time{}, 3 * time.Second, nil
		}
		if ask {
			serial++
		}
		if open, stillAsk, epoch := g.mode(time.Now()); !open || stillAsk != ask || epoch != serial {
			return lease{}, time.Time{}, 3 * time.Second, nil
		}
	}
	l, deadline, retry, err := client.claim(ctx, budget, refs...)
	if l.Check.ID != "" && g != nil {
		open, current, epoch := g.mode(time.Now())
		if !open || current != ask || epoch != serial || w.draining() || !w.accepts(claimKind(l)) {
			return lease{}, time.Time{}, 0, w.decline(ctx, api, l, fault("user_paused"))
		}
	}

	if targeted && (err != nil || l.Check.ID != client.preferred) {
		g.message("offerGone")
		if l.Check.ID != "" {
			return lease{}, time.Time{}, 0, w.decline(ctx, api, l, fault("task_not_allowed"))
		}
	}

	if err == nil && l.Check.ID != "" && !slices.Contains(kinds, claimKind(l)) {
		return lease{}, time.Time{}, 0, w.decline(ctx, api, l, fault("task_not_allowed"))
	}
	return l, deadline, retry, err
}

type allowedBackendsKey struct{}

// Bind a copy of this attempt's whitelist only after authenticated capability
// discovery. Missing/empty or legacy dispatch must never mean "allow all".
func (w *workArea) assignBackend(ctx context.Context, api *apiClient, l lease) context.Context {
	var allow []string
	if a := l.Dispatch; api.reportBackend && l.encoding() && w.node.managed() && a != nil && w.node.owns(a.NodeID) && slices.Contains(a.Backends, "cpu") {
		allow = slices.Clone(a.Backends)
		if !api.videotoolbox {
			allow = slices.DeleteFunc(allow, func(b string) bool { return b == "videotoolbox" })
		}
	}
	return context.WithValue(ctx, allowedBackendsKey{}, allow)
}

func (w *workArea) gpuAllowed(ctx context.Context, backend string) bool {
	allow, _ := ctx.Value(allowedBackendsKey{}).([]string)
	n := w.node
	if ctx.Err() != nil || !n.managed() || !slices.Contains(allow, desktopReportBackendName(backend)) {
		return false
	}
	n.mu.RLock()
	defer n.mu.RUnlock()
	return n.execution && (backend != "videotoolbox" || n.videotoolbox) && n.status == "ready" && time.Now().Before(n.validUntil)
}

func (w *workArea) mayResume(kind string) bool {
	n := w.node
	n.mu.RLock()
	defer n.mu.RUnlock()
	allowed := func(k string) bool { return slices.Contains(n.kinds, k) && (w.c.local == nil || w.c.local.enables(k)) }
	return n.status == "ready" && time.Now().Before(n.validUntil) && allowed(kind) && (kind != "automatic_encoding" || allowed("assessment"))
}
