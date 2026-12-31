package main

import (
	"context"
	"encoding/json"
	"net/http"
	"runtime"
	"slices"
	"time"
)

// Proposed wire boundary. No requests to this route unless explicitly
// opted in AND the authenticated capabilities response advertises it.
const nodeCapability = "media.worker.node.v1"
const nodeRoute = apiPrefix + "/media-worker/node/heartbeat"

type nodeJob struct {
	ID    string `json:"task_id"`
	Kind  string `json:"kind"`
	Phase string `json:"phase"`
	Done  int64  `json:"done"`
	Total int64  `json:"total"`
}

type nodeReport struct {
	nodeIdentity
	Name             string             `json:"name"`
	Version          string             `json:"version"`
	Build            string             `json:"build"`
	OS               string             `json:"os"`
	Arch             string             `json:"arch"`
	Protocol         string             `json:"protocol"`
	Intake           string             `json:"intake"`
	Resources        hostSample         `json:"system"`
	Running          []nodeJob          `json:"running"`
	Slots            int                `json:"slots"`
	FreeSlots        int                `json:"free_slots"`
	Available        *int64             `json:"disk_free_bytes"`
	Used             *int64             `json:"work_used_bytes"`
	Budget           *int64             `json:"work_available_bytes"`
	Quota            int64              `json:"quota_bytes"`
	Reserve          int64              `json:"reserve_bytes"`
	Rate             int64              `json:"transfer_bytes_per_second"`
	Threads          int                `json:"decode_threads"`
	CPUSet           string             `json:"cpu_set"`
	MemoryReserve    int64              `json:"memory_reserve_bytes"`
	Tool             string             `json:"ffmpeg"`
	Encoders         []string           `json:"encoders"`
	Decoders         []string           `json:"decoders"`
	HEIF             bool               `json:"heif"`
	NVENC            bool               `json:"nvenc"`
	HardwareBackends []string           `json:"hardware_backends,omitempty"`
	GPUWindow        int64              `json:"gpu_window_seconds"`
	Profiles         []profileReference `json:"profiles"`
	Rejected         []profileReference `json:"rejected,omitempty"`
	Warnings         []string           `json:"warnings,omitempty"`
}

type nodeReply struct {
	NodeID       string            `json:"node_id"`
	Instance     string            `json:"server_instance"`
	Installation string            `json:"installation_id"`
	State        string            `json:"state"`
	Interval     int               `json:"report_seconds"`
	TTL          int               `json:"valid_seconds"`
	Kinds        []string          `json:"allow"`
	Profiles     []selectedProfile `json:"profiles"`
}

func (w *workArea) pulse(ctx context.Context) nodeReport {
	w = w.currentArea()
	n := w.node
	n.mu.RLock()
	b := nodeReport{
		nodeIdentity: n.identity, Name: nodeLabel(), Version: version, Build: buildNumber,
		OS: runtime.GOOS, Arch: runtime.GOARCH, Protocol: n.protocol, Intake: n.intake.Mode,
		Slots: w.capacity(), Quota: w.c.Quota, Reserve: w.c.FreeReserve, Rate: w.c.Rate,
		Threads: w.c.Threads, CPUSet: w.c.CPUList, MemoryReserve: w.c.MemoryReserve,
		Tool: canonicalToolVersion(w.c.ToolVersion), Encoders: slices.Clone(n.tools), Decoders: slices.Clone(n.decoders),
		HEIF: w.c.HEIFFmpeg != "", NVENC: n.nvenc,
		Rejected: slices.Clone(n.blocked), Running: []nodeJob{},
	}
	hwBackends := slices.Clone(n.hwBackends)
	hasVideoToolboxCap := n.videotoolbox
	canReport := n.execution && n.managed()
	n.mu.RUnlock()
	if p := w.c.local; p != nil {
		b.HEIF = b.HEIF && p.enables("heif")
		b.Encoders = w.enabledCodecs(b.Encoders)
		if w.shared != nil {
			b.NVENC = b.NVENC && p.GPU
		}
	}
	if w.shared == nil {
		p := w.c.local
		if !canReport || p == nil || ((p.DesktopGPU != nil && !p.DesktopGPU.Enabled) || (p.DesktopGPU == nil && !p.GPU)) {
			b.HardwareBackends = nil
			b.NVENC = false
			b.GPUWindow = 0
		} else {
			selected := make([]string, 0, len(hwBackends))
			preferred := ""
			if p != nil && p.DesktopGPU != nil && p.DesktopGPU.Backend != "" && p.DesktopGPU.Backend != "auto" {
				preferred = p.DesktopGPU.Backend
			}
			for _, name := range hwBackends {
				if preferred != "" && name != preferred {
					continue
				}
				// 未检测到 Server 端 media.worker.videotoolbox.v1 能力位时不上报 videotoolbox，避免旧版 Server 400 拒收心跳。
				if name == "videotoolbox" && !hasVideoToolboxCap {
					continue
				}
				selected = append(selected, name)
			}
			if len(selected) > 0 {
				b.HardwareBackends = selected
			}
			b.NVENC = slices.Contains(selected, "nvenc")
			if len(selected) > 0 {
				if p != nil && p.GPUHours != nil {
					b.GPUWindow = int64(p.GPUHours.remaining(time.Now(), 24*time.Hour).Seconds())
				} else {
					b.GPUWindow = 86400
				}
			}
		}
	} else if !canReport || w.c.local == nil || !w.c.local.GPU || !w.c.local.Coordinate {
		b.NVENC = false
	} else if b.NVENC && w.c.Shared != nil {
		b.GPUWindow = int64(w.c.Shared.holdBudget(time.Now()).Seconds())
	}
	b.Resources = w.owner().samples.sample(ctx)
	b.Profiles = w.allowedProfiles()
	if w.board != nil {
		view := w.board.snapshot(0)
		b.Name = view.Node
		if view.Used >= 0 {
			b.Used = &view.Used
		}
		for _, a := range view.Running {
			b.Running = append(b.Running, nodeJob{a.ID, a.Kind, a.Phase, a.Done, a.Total})
		}
		b.Warnings = view.Warnings
	}
	b.FreeSlots = max(0, b.Slots-len(b.Running))
	if w.dualNVENC() && !w.canAddEncode(b.Resources.Adapters, b.Resources.Available, w.hasFilter()) {
		b.FreeSlots = max(0, 1-len(b.Running))
	}
	if free, err := w.free(); err == nil {
		b.Available = &free
		// Never scan task directories or wait on the reservation lock to report load.
		if b.Used != nil {
			left := max(0, min(b.Quota-*b.Used, free-b.Reserve)-taskOverhead)
			if w.parallelSlots() {
				// A conservative bound is sufficient for a heartbeat. The
				// claim uses exact pending bytes under the reservation lock.
				left = max(0, left-w.owner().slots.promised.Load())
			}
			b.Budget = &left
		}
	} else {
		b.Warnings = append(b.Warnings, safeReason(err))
		b.FreeSlots = 0
	}
	if open, _, _ := w.owner().desk.mode(time.Now()); !open {
		b.FreeSlots = 0
	}
	if reason := w.newWorkBlock(time.Now(), b.Resources.CPU); reason != "" {
		b.FreeSlots = 0
		b.Warnings = append(b.Warnings, reason)
	}
	if p := w.owner().policy; p != nil {
		p.mu.Lock()
		if p.installHold || p.next != nil || p.maintenance || p.damaged {
			b.FreeSlots = 0
		}
		if p.damaged {
			b.Warnings = append(b.Warnings, "policy_damaged")
		}
		p.mu.Unlock()
	}
	if b.Intake == "paused" || b.Budget == nil || *b.Budget <= 0 {
		b.FreeSlots = 0
	}
	if err := w.checkLocalBudget(); err != nil {
		b.FreeSlots = 0
		b.Warnings = append(b.Warnings, safeReason(err))
	}
	return b
}

func (w *workArea) acceptReply(start time.Time, id string, r nodeReply) error {
	n := w.node
	n.mu.RLock()
	identity := n.identity
	n.mu.RUnlock()
	if r.Instance != id || r.Installation != identity.Installation || !hexToken(r.NodeID, 32) || identity.NodeID != "" && (identity.NodeID != r.NodeID || identity.Instance != id) {
		return fault("node_identity_mismatch")
	}
	if r.State == "disabled" {
		return fault("node_disabled")
	}
	if (r.State != "ready" && r.State != "paused") ||
		r.Interval < 5 || r.Interval > 60 || r.TTL < r.Interval*2 || r.TTL > r.Interval*5 ||
		len(r.Profiles) > profileLimit || len(r.Kinds) > 6 {
		return fault("node_reply_invalid")
	}
	validUntil := start.Add(time.Duration(r.TTL) * time.Second)
	if !time.Now().Before(validUntil) {
		return fault("node_reply_expired")
	}
	allowed := []string{"verification", "assessment", "encoding", "automatic_encoding", "preview", "heif"}
	for _, k := range r.Kinds {
		if !slices.Contains(allowed, k) {
			return fault("node_reply_invalid")
		}
	}
	var profiles []selectedProfile
	var blocked []profileReference
	for _, p := range r.Profiles {
		if !validProfileName(p.Name) || !hexToken(p.Revision, 64) {
			return fault("node_reply_invalid")
		}
		if !w.canEncode(p) {
			blocked = append(blocked, p.profileReference)
			continue
		}
		profiles = append(profiles, p)
	}
	if identity.NodeID == "" {
		identity.Instance, identity.NodeID = id, r.NodeID
		if err := writeState(n.root, identityFile, identity); err != nil {
			return fault("node_identity_storage")
		}
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	n.identity, n.status, n.reason = identity, r.State, ""
	n.seen, n.interval, n.validUntil = time.Now(), r.Interval, validUntil
	n.profiles, n.blocked, n.kinds = profiles, blocked, slices.Clone(r.Kinds)
	return nil
}

func (w *workArea) heartbeat(ctx context.Context, api *apiClient) error {
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	n := w.node
	n.mu.RLock()
	bound := n.identity.Instance
	n.mu.RUnlock()
	id, err := api.discoverInstance(ctx, bound)
	if err != nil {
		return err
	}
	n.mu.Lock()
	n.filter = api.filter
	n.videotoolbox = api.videotoolbox
	n.execution = api.reportBackend
	n.mu.Unlock()
	if !api.nodes {
		if bound != "" || n.managed() {
			return fault("node_protocol_required")
		}
		// Only a successful, authenticated old capability list permits observation
		// mode to retain the legacy route. Never downgrade after registration.
		n.mu.Lock()
		if n.status == "disabled" {
			n.mu.Unlock()
			return fault("node_disabled")
		}
		n.status, n.reason, n.interval = "legacy", "", 30
		n.mu.Unlock()
		return nil
	}
	payload := w.pulse(ctx)
	payload.Instance = id
	body, err := json.Marshal(payload)
	if err != nil || len(body) > maxJSONBytes {
		return fault("node_report_invalid")
	}
	start := time.Now()
	resp, err := api.request(ctx, http.MethodPost, nodeRoute, body)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return serverFault(resp)
	}
	var reply nodeReply
	if decodeLimited(resp.Body, &reply) != nil {
		return fault("node_reply_invalid")
	}
	return w.acceptReply(start, id, reply)
}

func (w *workArea) beat(ctx context.Context, api *apiClient) time.Duration {
	if err := w.heartbeat(ctx, api); err != nil {
		w.node.fail(err)
		return 5 * time.Second
	}
	return time.Duration(w.node.state(time.Now()).Interval) * time.Second
}

// Use independent connection pools for telemetry and renewals. Image long
// polls and concurrent input/output transfers must not exhaust either pool.
func (c *apiClient) separate() *apiClient {
	other := *c
	client := *c.http
	if tr, ok := client.Transport.(*http.Transport); ok {
		client.Transport = tr.Clone()
	}
	other.http = &client
	return &other
}

func (w *workArea) startReporting(ctx context.Context, api *apiClient) func() {
	if w.node.protocol == "legacy" {
		return func() {}
	}
	client := api.separate()
	life, cancel := context.WithCancel(ctx)
	wait := w.beat(life, client)
	done := make(chan struct{})
	go func() {
		defer close(done)
		defer client.http.CloseIdleConnections()
		for pause(life, wait) == nil {
			wait = w.beat(life, client)
		}
	}()
	return func() { cancel(); <-done }
}
