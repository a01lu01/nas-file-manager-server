package main

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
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

func safeProbeEnv() []string {
	keep := []string{
		"PATH", "PATHEXT", "SYSTEMROOT", "SYSTEMDRIVE", "WINDIR", "COMSPEC",
		"PROGRAMDATA", "LOCALAPPDATA", "APPDATA", "USERPROFILE",
		"HOME", "XDG_CACHE_HOME", "LD_LIBRARY_PATH", "CUDA_VISIBLE_DEVICES",
	}
	env := []string{"LC_ALL=C"}
	for _, key := range keep {
		if val, ok := os.LookupEnv(key); ok && val != "" {
			env = append(env, key+"="+val)
		}
	}
	return env
}

func trimProbeDiagnostic(raw string) string {
	fields := strings.Fields(raw)
	if len(fields) == 0 {
		return ""
	}
	joined := strings.Join(fields, " ")
	if len(joined) > 220 {
		return joined[:220] + "..."
	}
	return joined
}

// 对硬件编码器执行 1 秒合成帧短试编码验证（256x256 满足 NVIDIA NVENC 最小宽度限制），
// 避免驱动列出编码器名但实际不可用导致线上批量失败；失败时输出精简可读的诊断日志。
func (c settings) probeHardwareEncoder(ctx context.Context, program, encoder string) bool {
	call, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	args := []string{
		"-hide_banner", "-nostdin", "-v", "error",
		"-f", "lavfi", "-i", "testsrc2=s=256x256:r=10:d=1",
		"-frames:v", "10", "-pix_fmt", "yuv420p",
		"-c:v", encoder, "-f", "null", "-",
	}
	_, err := c.runTool(call, c.Directory, program, 64<<10, args...)
	if err == nil {
		return true
	}
	diagCtx, diagCancel := context.WithTimeout(ctx, 4*time.Second)
	defer diagCancel()
	cmd := exec.CommandContext(diagCtx, program, args...)
	cmd.Dir = c.Directory
	cmd.Env = safeProbeEnv()
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	_ = cmd.Run()
	detail := trimProbeDiagnostic(stderr.String())
	if detail == "" {
		detail = codeOf(err)
	}
	fmt.Fprintf(os.Stderr, "hw_encoder_probe_failed encoder=%s detail=%s\n", encoder, detail)
	return false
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
			var candidates []string
			switch runtime.GOOS {
			case "darwin":
				candidates = []string{"h264_videotoolbox", "hevc_videotoolbox"}
			case "windows":
				candidates = []string{"h264_nvenc", "hevc_nvenc", "h264_qsv", "hevc_qsv", "h264_amf", "hevc_amf"}
			default:
				candidates = []string{"h264_nvenc", "hevc_nvenc", "h264_qsv", "hevc_qsv"}
			}
			for _, enc := range w.c.videoCodecs(ctx, w.c.FFmpeg, "-encoders", candidates...) {
				if !w.c.probeHardwareEncoder(ctx, w.c.FFmpeg, enc) {
					continue
				}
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
	if (fresh || n.managed()) && !w.accepts(claimKind(l)) {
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
	client.assessments = api.assessments && w.accepts("assessment")
	client.autoEncodes = api.autoEncodes && client.assessments && w.accepts("automatic_encoding")
	verify := w.accepts("verification")
	encode := api.outputs && w.accepts("encoding")
	var refs []profileReference
	if encode || client.assessments {
		refs = w.allowedProfiles()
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
	if api.filter {
		client.kinds = strings.Join(kinds, ",")
	}
	l, deadline, retry, err := client.claim(ctx, budget, refs...)
	if err == nil && l.Check.ID != "" && !slices.Contains(kinds, claimKind(l)) {
		return lease{}, time.Time{}, 0, w.decline(ctx, api, l, fault("task_not_allowed"))
	}
	return l, deadline, retry, err
}

type cpuOnlyKey struct{}
type allowedBackendsKey struct{}

func assignBackend(ctx context.Context, l lease) context.Context {
	if l.Dispatch != nil {
		if !slices.Contains(l.Dispatch.Backends, "nvdec-nvenc") {
			ctx = context.WithValue(ctx, cpuOnlyKey{}, true)
		}
		if len(l.Dispatch.Backends) > 0 {
			ctx = context.WithValue(ctx, allowedBackendsKey{}, slices.Clone(l.Dispatch.Backends))
		}
	}
	return ctx
}
