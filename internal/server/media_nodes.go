package server

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"log/slog"
	"maps"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/a01lu01/nas-file-manager-server/internal/config"
	"github.com/a01lu01/nas-file-manager-server/internal/store"
)

// Mirror the independent build 6 wire types. The worker fixture checks
// strict JSON decoding and preset digests across module boundaries.
type nodeIdentity struct {
	Installation string `json:"installation_id"`
	Instance     string `json:"server_instance,omitempty"`
	NodeID       string `json:"node_id,omitempty"`
}
type adapterSample struct {
	Index  int    `json:"index"`
	Name   string `json:"name"`
	Load   *int   `json:"load"`
	Used   *int64 `json:"used"`
	Total  *int64 `json:"total"`
	Encode *int   `json:"encode"`
	Decode *int   `json:"decode"`
}
type processLimits struct {
	CPUs      string `json:"cpus,omitempty"`
	MilliCPU  *int64 `json:"milliCpu,omitempty"`
	Memory    *int64 `json:"memoryBytes,omitempty"`
	Remaining *int64 `json:"remainingBytes,omitempty"`
}
type hostSample struct {
	Limits    processLimits   `json:"limits"`
	SampledAt int64           `json:"sampledAt"`
	Adapters  []adapterSample `json:"adapters,omitempty"`
	CPU       *float64        `json:"cpu"`
	RAM       int64           `json:"ram"`
	Available int64           `json:"available"`
}
type nodeJob struct {
	ID    string `json:"task_id"`
	Kind  string `json:"kind"`
	Phase string `json:"phase"`
	Done  int64  `json:"done"`
	Total int64  `json:"total"`
}
type nodeReport struct {
	nodeIdentity
	Name             string                        `json:"name"`
	Version          string                        `json:"version"`
	Build            string                        `json:"build"`
	OS               string                        `json:"os"`
	Arch             string                        `json:"arch"`
	Protocol         string                        `json:"protocol"`
	Intake           string                        `json:"intake"`
	Resources        hostSample                    `json:"system"`
	Running          []nodeJob                     `json:"running"`
	Slots            int                           `json:"slots"`
	FreeSlots        int                           `json:"free_slots"`
	Available        *int64                        `json:"disk_free_bytes"`
	Used             *int64                        `json:"work_used_bytes"`
	Budget           *int64                        `json:"work_available_bytes"`
	Quota            int64                         `json:"quota_bytes"`
	Reserve          int64                         `json:"reserve_bytes"`
	Rate             int64                         `json:"transfer_bytes_per_second"`
	Threads          int                           `json:"decode_threads"`
	CPUSet           string                        `json:"cpu_set"`
	MemoryReserve    int64                         `json:"memory_reserve_bytes"`
	Tool             string                        `json:"ffmpeg"`
	Encoders         []string                      `json:"encoders"`
	Decoders         []string                      `json:"decoders"`
	HEIF             bool                          `json:"heif"`
	NVENC            bool                          `json:"nvenc"`
	HardwareBackends []string                      `json:"hardware_backends,omitempty"`
	GPUWindow        int64                         `json:"gpu_window_seconds"`
	Profiles         []config.MediaEncodingProfile `json:"profiles"`
	Rejected         []config.MediaEncodingProfile `json:"rejected,omitempty"`
	Warnings         []string                      `json:"warnings,omitempty"`
}
type nodeReply struct {
	NodeID       string       `json:"node_id"`
	Instance     string       `json:"server_instance"`
	Installation string       `json:"installation_id"`
	State        string       `json:"state"`
	Interval     int          `json:"report_seconds"`
	TTL          int          `json:"valid_seconds"`
	Kinds        []string     `json:"allow"`
	Profiles     []nodePreset `json:"profiles"`
}
type encodingProfile struct {
	Encoder         string `json:"encoder"`
	Preset          string `json:"preset"`
	CRF             *int   `json:"crf"`
	Threads         int    `json:"threads,omitempty"`
	MaxShortEdge    int    `json:"max_short_edge,omitempty"`
	MaxFPS          int    `json:"max_fps,omitempty"`
	KeyframeSeconds int    `json:"keyframe_interval_seconds,omitempty"`
}

type nodePreset struct {
	config.MediaEncodingProfile
	Settings encodingProfile `json:"settings"`
}

func (p *nodePreset) normalize() bool {
	v := p.Settings
	if v.CRF == nil || *v.CRF < 0 || *v.CRF > 51 || v.Threads < 0 || v.Threads > 512 || v.MaxShortEdge < 0 || v.MaxShortEdge > 8192 || v.MaxShortEdge%2 != 0 || v.MaxFPS < 0 || v.MaxFPS > 240 || v.KeyframeSeconds < 0 || v.KeyframeSeconds > 60 || (v.Encoder != "libx264" && v.Encoder != "libx265") || !slices.Contains(strings.Fields("ultrafast superfast veryfast faster fast medium slow slower veryslow placebo"), v.Preset) {
		return false
	}
	b, _ := json.Marshal(v)
	if v.MaxFPS > 0 {
		b = append([]byte("frame-interval-selection-v1\n"), b...)
	}
	hash := sha256.Sum256(b)
	rev := hex.EncodeToString(hash[:])
	if p.Revision != "" && p.Revision != rev {
		return false
	}
	p.Revision = rev
	return p.Valid()
}

const registryKey = "media_node_registry_v1"

// Remember the TTL negotiated with each report. Opening the dashboard
// must not retroactively shorten the validity of an idle node's snapshot.
func nodeInterval(b nodeReport, watching bool) int {
	if watching {
		return 5
	}
	if len(b.Running) > 0 {
		return 10
	}
	return 30
}

var nodeKinds = []string{"verification", "encoding", "assessment", "automatic_encoding", "preview", "heif"}

type nodePolicy struct {
	Pinned  bool     `json:"pinned_roots,omitempty"`
	ID      string   `json:"node_id,omitempty"`
	Install string   `json:"installation_id,omitempty"`
	Label   string   `json:"label,omitempty"`
	State   string   `json:"state"`
	Roots   []string `json:"roots"`
	Allow   []string `json:"allow"`
	GPU     bool     `json:"gpu"`
	Mode    string   `json:"mode"`
}
type nodeRegistry struct {
	// Static worker credentials are reread at startup. Retain their revocation
	// independently of the removed policy. Dynamic secrets are deleted.
	Removed   map[string]bool `json:",omitempty"`
	Draining  map[string]bool `json:",omitempty"`
	Policies  map[string]nodePolicy
	Secrets   map[string]string // only SHA-256 digests, never returned to clients
	Presets   []nodePreset
	Revision  string
	Transfers int
}
type nodeSnapshot struct {
	Report nodeReport `json:"report"`
	At     int64      `json:"received_ms"`
	TTL    int        `json:"valid_seconds"`
}
type nodeFleet struct {
	// A removal takes the write lock before mu, spanning lease count and registry
	// commit. Only the actual claim takes a read lock, never a long poll.
	intake    sync.RWMutex
	viewUntil int64
	mu        sync.Mutex
	registry  atomic.Pointer[nodeRegistry]
	raw       string
	last      map[string]nodeSnapshot
	recent    []nodeLocality
}

func (s *Server) loadFleet() error {
	raw, err := s.store.ReadMetadata(context.Background(), registryKey)
	if err != nil {
		return err
	}
	c := nodeRegistry{Policies: map[string]nodePolicy{}, Secrets: map[string]string{}, Presets: []nodePreset{}, Revision: "initial"}
	if raw != "" {
		if err = json.Unmarshal([]byte(raw), &c); err != nil || c.Policies == nil || c.Secrets == nil || c.Revision == "" {
			return errors.New("invalid_registry")
		}
	}
	s.fleet.raw = raw
	s.fleet.registry.Store(&c)
	s.fleet.last = make(map[string]nodeSnapshot)
	return nil
}

// Called with mu held. Publish only after a successful compare-and-swap.
func (s *Server) saveFleet(ctx context.Context, c *nodeRegistry) bool {
	c.Revision = store.ID()
	b, err := json.Marshal(c)
	if err != nil {
		return false
	}
	ok, err := s.store.WriteMetadata(ctx, registryKey, s.fleet.raw, string(b))
	if !ok || err != nil {
		return false
	}
	s.fleet.raw = string(b)
	s.fleet.registry.Store(c)
	return true
}
func (s *Server) credential(id string) (config.Principal, bool) {
	p, ok := s.auth.Load().principals[id]
	if c := s.fleet.registry.Load(); c != nil {
		if c.Removed[id] && p.Kind == "worker" {
			return config.Principal{}, false
		}
		if hash := c.Secrets[id]; hash != "" {
			if ok {
				return p, ok
			}
			p = config.Principal{ID: id, Kind: "worker", Enabled: true}
			p.KeySHA256 = hash
			return p, true
		}
	}
	return p, ok
}
func nodeProtocol(w config.MediaVerificationWorker) bool {
	return w.NodeProtocol == "managed" || w.NodeProtocol == "observe"
}
func defaultPolicy(w config.MediaVerificationWorker) nodePolicy {
	return nodePolicy{State: "ready", Roots: w.RootIDs, Allow: nodeKinds, Mode: w.NodeProtocol}
}
func (s *Server) configuredWorker(id string) (config.MediaVerificationWorker, bool) {
	var zero config.MediaVerificationWorker
	if s.config.MediaVerification == nil {
		return zero, false
	}
	c := s.fleet.registry.Load()
	if c.Removed[id] {
		return zero, false
	}
	var w config.MediaVerificationWorker
	var roots []string
	for _, v := range s.config.MediaVerification.Workers {
		v.RootIDs = s.workerScope(v)
		if v.PrincipalID == id {
			w = v
		}
		roots = append(roots, v.RootIDs...)
	}
	p, ok := c.Policies[id]
	if !ok {
		return w, w.PrincipalID != ""
	}
	if w.PrincipalID == "" {
		if c.Secrets[id] == "" || !strings.HasPrefix(id, "node-") {
			return zero, false
		}
		w.PrincipalID = id
	} else {
		roots = w.RootIDs
	}
	if c.Secrets[id] == "" && w.NodeProtocol != p.Mode {
		return zero, false
	}
	w.NodeProtocol = p.Mode
	// A dedicated installation can follow new watches. An explicitly narrowed
	// policy must never regain the removed roots, including after a restart.
	if w.FollowMediaWatches && !p.Pinned {
		for _, base := range s.config.MediaVerification.Workers {
			if base.PrincipalID == id && validSubset(base.RootIDs, p.Roots) {
				return w, true
			}
		}
	}
	w.RootIDs = nil
	for _, r := range p.Roots {
		if slices.Contains(roots, r) {
			w.RootIDs = append(w.RootIDs, r)
		}
	}
	return w, true
}
func validInstallation(v string) bool {
	_, err := hex.DecodeString(v)
	return err == nil && len(v) == 32 && strings.ToLower(v) == v
}
func (s *Server) nodeHeartbeat(w http.ResponseWriter, r *http.Request) {
	a, ok := s.authenticate(w, r)
	if !ok {
		return
	}
	var b nodeReport
	if !decode(w, r, &b) {
		return
	}
	if len(b.Encoders) > 32 || len(b.Decoders) > 32 || len(b.Warnings) > 32 || len(b.HardwareBackends) > 8 || slices.ContainsFunc(b.HardwareBackends, func(name string) bool { return !slices.Contains([]string{"nvenc", "amf", "qsv", "videotoolbox"}, name) }) || !validInstallation(b.Installation) || b.Slots < 1 || b.Slots > 2 || b.FreeSlots < 0 || b.FreeSlots > b.Slots || len(b.Running) > 4 || len(b.Name) > 160 || len(b.Profiles) > 16 || len(b.Rejected) > 16 || !slices.Contains([]string{"paused", "auto", "manual"}, b.Intake) || len(b.Resources.Adapters) > 32 || slices.ContainsFunc(b.Profiles, func(p config.MediaEncodingProfile) bool { return !p.Valid() }) {
		fail(w, r, "invalid_request")
		return
	}
	f := &s.fleet
	f.mu.Lock()
	worker, ok := s.configuredWorker(a.principal.ID)
	actual, enabled := s.credential(a.principal.ID)
	ok = ok && enabled && actual.Enabled && actual.Kind == "worker" && a.token == "" && hex.EncodeToString(a.hash[:]) == actual.KeySHA256
	if !ok || !nodeProtocol(worker) || worker.NodeProtocol != b.Protocol || b.Instance != s.store.InstanceID {
		f.mu.Unlock()
		fail(w, r, "permission_denied")
		return
	}
	c := f.registry.Load()
	id := worker.PrincipalID
	p, ok := c.Policies[id]
	if !ok {
		p = defaultPolicy(worker)
	}
	if p.Install != "" && p.Install != b.Installation || b.NodeID != "" && b.NodeID != p.ID {
		f.mu.Unlock()
		fail(w, r, "permission_denied")
		return
	}
	if p.ID == "" {
		for _, other := range c.Policies {
			if other.Install == b.Installation {
				f.mu.Unlock()
				fail(w, r, "permission_denied")
				return
			}
		}
		p.ID = store.ID()
		p.Install = b.Installation
		next := *c
		next.Policies = maps.Clone(c.Policies)
		next.Policies[id] = p
		if !s.saveFleet(r.Context(), &next) {
			f.mu.Unlock()
			fail(w, r, "storage_failure")
			return
		}
	}
	b.NodeID = p.ID
	now := time.Now().UnixMilli()
	interval := nodeInterval(b, now < f.viewUntil)
	_, seen := f.last[id]
	f.last[id] = nodeSnapshot{Report: b, At: now, TTL: 3 * interval}
	f.mu.Unlock()
	if !seen {
		// Only the first accepted heartbeat. Never log client-supplied strings.
		build, err := strconv.ParseUint(b.Build, 10, 16)
		if err != nil {
			build = 0
		}
		slog.Info("media_node_connected", "managed", worker.NodeProtocol == "managed", "build", build)
	}
	profiles := []nodePreset{}
	if p.Mode == "managed" && (slices.Contains(p.Allow, "encoding") || slices.Contains(p.Allow, "assessment") || slices.Contains(p.Allow, "automatic_encoding")) {
		profiles = c.Presets
	}
	send(w, 200, nodeReply{NodeID: p.ID, Installation: b.Installation, Instance: b.Instance, State: p.State, Interval: interval, TTL: 3 * interval, Kinds: p.Allow, Profiles: profiles})
}

type nodeGrant struct {
	policy   nodePolicy
	snapshot nodeSnapshot
	profiles []nodePreset
}

func (s *Server) admission(worker config.MediaVerificationWorker, at time.Time) (nodeGrant, bool) {
	if s.fleet.registry.Load().Draining[worker.PrincipalID] || s.fleet.registry.Load().Removed[worker.PrincipalID] {
		return nodeGrant{}, false
	}
	if !nodeProtocol(worker) {
		return nodeGrant{}, true
	}
	s.fleet.mu.Lock()
	defer s.fleet.mu.Unlock()
	c := s.fleet.registry.Load()
	p := c.Policies[worker.PrincipalID]
	n, ok := s.fleet.last[worker.PrincipalID]
	b := n.Report
	if !ok || p.State != "ready" || p.ID != b.NodeID || p.Mode != b.Protocol || at.UnixMilli() >= n.At+int64(n.TTL)*1000 || b.Intake == "paused" || len(worker.RootIDs) == 0 || len(p.Allow) == 0 || b.Budget == nil || *b.Budget <= 0 || b.FreeSlots <= 0 {
		return nodeGrant{}, false
	}
	return nodeGrant{p, n, c.Presets}, true
}
func (g nodeGrant) allow(kind string) bool {
	return g.policy.ID == "" || slices.Contains(g.policy.Allow, kind)
}
func (g nodeGrant) profile(ref config.MediaEncodingProfile) *nodePreset {
	for _, p := range g.profiles {
		if p.MediaEncodingProfile == ref && slices.Contains(g.snapshot.Report.Profiles, ref) && !slices.Contains(g.snapshot.Report.Rejected, ref) && slices.Contains(g.snapshot.Report.Encoders, p.Settings.Encoder) {
			return &p
		}
	}
	return nil
}
func (s *Server) sourceID(check store.MediaCheck) string {
	b, _ := json.Marshal([]any{s.store.InstanceID, check.RootID, check.Inputs.Source.RootRevision, check.Inputs.Source.ReadIdentity, check.Inputs.Source.Identity, check.Inputs.Source.ReadRevision, check.Inputs.Source.ReadVersion, check.Inputs.Source.SizeBytes})
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}
func (g nodeGrant) dispatch(ctx context.Context, s *Server, check store.MediaCheck) map[string]any {
	out := map[string]any{"source_id": s.sourceID(check), "node_id": g.policy.ID}
	if check.Kind != store.MediaKindVerify {
		out["profile"] = g.profile(check.Inputs.Profile)
	}
	if check.Kind == store.MediaKindEncode {
		backends := []string{"cpu"}
		if g.policy.GPU && g.snapshot.Report.GPUWindow > 0 {
			if g.snapshot.Report.NVENC || slices.Contains(g.snapshot.Report.HardwareBackends, "nvenc") {
				backends = append(backends, "nvdec-nvenc")
			}
			for _, backend := range []string{"amf", "qsv", "videotoolbox"} {
				if slices.Contains(g.snapshot.Report.HardwareBackends, backend) {
					backends = append(backends, backend)
				}
			}
		}
		out["backends"] = backends
		if reuse := s.store.MediaReuse(ctx, check); reuse != nil {
			out["reuse"] = reuse
		}
	}
	return out
}

// mediaQueueSummary 返回当前节点有权领取且预设匹配的只读排队摘要，严禁返回文件名或 NAS 路径。
func (s *Server) mediaQueueSummary(w http.ResponseWriter, r *http.Request) {
	_, worker, ok := s.mediaWorkerAccess(w, r)
	if !ok {
		return
	}
	if worker.NodeProtocol != "managed" {
		fail(w, r, "permission_denied")
		return
	}
	kinds, ok := readWorkerKinds(w, r)
	if !ok {
		return
	}
	now := time.Now()
	s.fleet.mu.Lock()
	c := s.fleet.registry.Load()
	p := c.Policies[worker.PrincipalID]
	n, seen := s.fleet.last[worker.PrincipalID]
	s.fleet.mu.Unlock()
	b := n.Report
	if c.Draining[worker.PrincipalID] || !seen || p.State != "ready" || p.ID != b.NodeID || p.Mode != b.Protocol || now.UnixMilli() >= n.At+int64(n.TTL)*1000 || len(worker.RootIDs) == 0 || len(p.Allow) == 0 {
		send(w, http.StatusOK, map[string]any{"items": []any{}})
		return
	}
	grant := nodeGrant{policy: p, snapshot: n, profiles: c.Presets}
	budget := int64(-1)
	if b.Budget != nil {
		budget = *b.Budget
	}
	if headerBudget, valid := workerBudget(r); valid && headerBudget >= 0 {
		if budget < 0 || headerBudget < budget {
			budget = headerBudget
		}
	}
	checks, err := s.store.ListClaimableMediaChecks(r.Context(), now.UnixMilli(), func(candidate store.MediaCheck) bool {
		kind := workerCheckKind(candidate)
		if !targetsMatch(candidate, p) || !s.withinMediaTask(candidate) || !kinds.allows(grant, kind) || !slices.Contains(worker.RootIDs, candidate.RootID) || !fitsMediaBudget(candidate, budget) {
			return false
		}
		if candidate.Kind == store.MediaKindEncode && (s.mediaOutput == nil || grant.profile(candidate.Inputs.Profile) == nil) {
			return false
		}
		if candidate.Inputs.Assessment != nil {
			return grant.allow("assessment") && grant.profile(candidate.Inputs.Profile) != nil
		}
		_, allowed := s.mediaOwner(candidate)
		return allowed
	}, 50)
	if err != nil {
		mediaCheckFailure(w, r, err)
		return
	}
	type queueSummaryItem struct {
		ID                  string                     `json:"id"`
		Kind                string                     `json:"kind"`
		SourceSizeBytes     int64                      `json:"source_size_bytes"`
		Profile             store.MediaEncodingProfile `json:"profile,omitzero"`
		LocalReuseAvailable bool                       `json:"local_reuse_available"`
		CreatedMS           int64                      `json:"created_ms"`
	}
	items := make([]queueSummaryItem, 0, len(checks))
	for _, check := range checks {
		kind := workerCheckKind(check)
		probe := check
		probe.WorkerID = worker.PrincipalID
		reusable := check.Kind == store.MediaKindEncode && s.store.MediaReuse(r.Context(), probe) != nil
		items = append(items, queueSummaryItem{
			ID:                  check.ID,
			Kind:                kind,
			SourceSizeBytes:     check.Inputs.Source.SizeBytes,
			Profile:             check.Inputs.Profile,
			LocalReuseAvailable: reusable,
			CreatedMS:           check.CreatedMS,
		})
	}
	send(w, http.StatusOK, map[string]any{"items": items})
}

func (s *Server) yieldMediaCheck(w http.ResponseWriter, r *http.Request) {
	_, worker, ok := s.mediaWorkerAccess(w, r)
	if !ok {
		return
	}
	if worker.NodeProtocol != "managed" {
		fail(w, r, "permission_denied")
		return
	}
	var v struct {
		Attempt string `json:"attempt_id"`
		Reason  string `json:"reason"`
	}
	if !decode(w, r, &v) {
		return
	}
	if !validInstallation(v.Attempt) || len(v.Reason) > 80 {
		fail(w, r, "invalid_request")
		return
	}
	now := time.Now().UnixMilli()
	switch v.Reason {
	case "source_changed", "not_found", "precondition_failed":
		if err := s.store.InvalidateMediaCheckSource(r.Context(), r.PathValue("id"), worker.PrincipalID, v.Attempt, v.Reason, now); err != nil {
			mediaCheckFailure(w, r, err)
			return
		}
	case "host_busy", "system_sleep", "user_paused":
		if err := s.store.YieldMediaCheckWithReason(r.Context(), r.PathValue("id"), worker.PrincipalID, v.Attempt, v.Reason, now); err != nil {
			mediaCheckFailure(w, r, err)
			return
		}
	default:
		// 兼容旧版客户端不传 reason 或传自定义预检原因的既有语义
		if err := s.store.YieldMediaCheckWithReason(r.Context(), r.PathValue("id"), worker.PrincipalID, v.Attempt, "", now); err != nil {
			mediaCheckFailure(w, r, err)
			return
		}
	}
	w.WriteHeader(http.StatusNoContent)
}

type nodeLocality struct {
	source, worker, owner string
	at                    int64
}

func (s *Server) rememberInput(c store.MediaCheck) {
	if c.Report == nil || c.Report.Outcome != "decoded" && c.Report.Outcome != "encode_recommended" {
		return
	}
	f := &s.fleet
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.registry.Load().Policies[c.WorkerID].Mode != "managed" {
		return
	}
	if len(f.recent) >= 128 {
		f.recent = f.recent[1:]
	}
	f.recent = append(f.recent, nodeLocality{s.sourceID(c), c.WorkerID, c.Owner, c.Report.ReceivedMS})
}

// Give the previous verifier a short head start. Never delay a retry, reserve
// work indefinitely, or treat this in-memory hint as proof of a reusable copy.
// Take a snapshot before entering the store's single-connection transaction.
func (s *Server) preferredInputs(requester string, now time.Time) func(store.MediaCheck) bool {
	f := &s.fleet
	f.mu.Lock()
	recent := slices.Clone(f.recent)
	f.mu.Unlock()
	ready := map[string]nodeGrant{}
	for _, v := range recent {
		if _, known := ready[v.worker]; known || now.UnixMilli()-v.at > 24*60*60*1000 {
			continue
		}
		w, exists := s.configuredWorker(v.worker)
		cred, found := s.credential(v.worker)
		if exists && found && cred.Enabled && w.NodeProtocol == "managed" {
			if g, ok := s.admission(w, now); ok {
				g.policy.Roots = w.RootIDs
				ready[v.worker] = g
			}
		}
	}
	return func(c store.MediaCheck) bool {
		if c.Kind != store.MediaKindEncode || c.Attempts != 0 || now.UnixMilli()-c.CreatedMS >= 6000 || len(ready) == 0 {
			return false
		}
		id := s.sourceID(c)
		for i := len(recent) - 1; i >= 0; i-- {
			v := recent[i]
			if v.owner != c.Owner || v.source != id {
				continue
			}
			g, ok := ready[v.worker]
			if !ok || !slices.Contains(g.policy.Roots, c.RootID) || !fitsMediaBudget(c, *g.snapshot.Report.Budget) || g.profile(c.Inputs.Profile) == nil {
				continue
			}
			if c.Inputs.Assessment != nil {
				if g.snapshot.Report.Intake != "auto" || !g.allow("assessment") || !g.allow("automatic_encoding") {
					continue
				}
			} else if !g.allow("encoding") {
				continue
			}
			return requester != v.worker
		}
		return false
	}
}
