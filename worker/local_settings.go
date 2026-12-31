package main

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"
)

// The web console can only override these values. Paths, authentication,
// environment variables, tool binaries and the Server's presets stay outside.
const policyFile = "console-settings.json"
const taskFilterCapability = "media.worker.task_filter.v1"
const videoToolboxCapability = "media.worker.videotoolbox.v1"

var taskKinds = []string{"verification", "encoding", "assessment", "automatic_encoding", "preview", "heif"}

type desktopGPUSettings struct {
	Enabled     bool    `json:"enabled"`
	Backend     string  `json:"backend"`
	Device      int     `json:"device"`
	Quality     int     `json:"quality"`
	CQ          float64 `json:"cq,omitempty"`
	Preset      string  `json:"preset"`
	MinVRAMMiB  int     `json:"minVramMib"`
	FallbackCPU bool    `json:"fallbackCpu"`
}

type localSettings struct {
	Name          string              `json:"name"`
	Jobs          []string            `json:"jobs"`
	Hours         *gpuWindow          `json:"hours"`
	Slots         int                 `json:"slots"`
	CPUSet        string              `json:"cpuSet"`
	NUMA          string              `json:"numa"`
	Threads       int                 `json:"threads"`
	EncodeThreads int                 `json:"encodeThreads"`
	MaxLoad       int                 `json:"maxLoad"`
	Memory        int64               `json:"memory"`
	Timeout       int                 `json:"timeout"`
	X264          bool                `json:"x264"`
	X265          bool                `json:"x265"`
	Coordinate    bool                `json:"coordinate"`
	GPU           bool                `json:"gpu"`
	Device        int                 `json:"device"`
	Preset        string              `json:"preset"`
	CQ            float64             `json:"cq"`
	GPUHold       int                 `json:"gpuHold"`
	GPUFree       int                 `json:"gpuFree"`
	GPUWait       int                 `json:"gpuWait"`
	GPUHours      *gpuWindow          `json:"gpuHours"`
	Disk          string              `json:"disk"`
	Quota         int64               `json:"quota"`
	Reserve       int64               `json:"reserve"`
	CacheHours    int                 `json:"cacheHours"`
	AutoClean     bool                `json:"autoClean"`
	Reuse         bool                `json:"reuse"`
	Rate          int64               `json:"rate"`
	Range         int                 `json:"range"`
	GalleryWait   int                 `json:"galleryWait"`
	DesktopGPU    *desktopGPUSettings `json:"desktopGpu,omitempty"`
}

func (w *workArea) defaults() localSettings {
	c := w.c
	p := localSettings{
		Name: nodeLabel(), Jobs: slices.Clone(taskKinds), Slots: w.capacity(),
		Threads: c.Threads, NUMA: "auto", Memory: c.MemoryReserve, Timeout: c.DecodeLimitS,
		X264: true, X265: true, Quota: c.Quota, Reserve: c.FreeReserve, Disk: "default", CacheHours: c.CacheHours,
		Reuse: c.CacheHours > 0, AutoClean: c.CacheHours > 0, Rate: c.Rate, Range: c.RangeBytes, GalleryWait: c.GalleryWaitSeconds,
		Preset: "p5", CQ: 34.5, GPUHold: gpuMaxHold, Device: 0,
	}
	if s := c.Shared; s != nil && w.shared != nil {
		p.Coordinate = w.shared.client != nil
		p.GPU = p.Coordinate && s.GPUFFmpeg != "" && w.node.nvenc
		p.Preset = s.GPUPreset
		if s.GPUCQ != nil {
			p.CQ = *s.GPUCQ
		}
		p.GPUFree = s.GPUFreeMiB
		p.GPUHold = s.GPUHold
		p.GPUHours = s.Window
	}
	return p
}

// directNVENC 判断非云龙调度节点（如独立 Linux 媒体机）是否具备本机直连 NVENC 能力。
func (w *workArea) directNVENC() bool {
	return w.shared == nil && w.node != nil && w.node.nvenc
}

func (p localSettings) enables(kind string) bool { return slices.Contains(p.Jobs, kind) }
func (w *workArea) accepts(kind string) bool {
	if !slices.Contains(taskKinds, kind) || w.c.local != nil && !w.c.local.enables(kind) || !w.node.canStart(kind) {
		return false
	}
	return kind != "automatic_encoding" || w.accepts("assessment")
}
func (c settings) codecEnabled(name string) bool {
	p := c.local
	return p == nil || (name != "libx264" || p.X264) && (name != "libx265" || p.X265)
}

func (w *workArea) cpuBudget(mask string) int {
	if mask == "" {
		mask = w.c.CPUList
	}
	cpus, ok := cpuSet(mask)
	allowed, valid := cpuSet(w.c.CPUList)
	if !ok || !valid {
		return 0
	}
	for n := range cpus {
		if !allowed[n] {
			return 0
		}
	}
	count := len(cpus)
	if limit := localLimits().MilliCPU; w.c.Container && limit != nil {
		count = min(count, max(1, int(*limit/1000)))
	}
	return count
}

// Only a deployment-provisioned alias can select another work disk. The
// original directory always owns the node identity, credentials and history.
func (w *workArea) diskSettings(id string) (settings, error) {
	c := w.c
	if id == "default" {
		return c, nil
	}
	disk, ok := c.WorkDisks[id]
	if !ok || !validProfileName(id) || !filepath.IsAbs(disk.Mount) || invalidMountRoot(disk.Mount) ||
		filepath.Clean(disk.Mount) != disk.Mount || filepath.Clean(disk.Directory) != disk.Directory ||
		!pathWithin(disk.Mount, disk.Directory) || pathWithin(c.Directory, disk.Directory) ||
		pathWithin(disk.Directory, c.Directory) || disk.Directory == c.Directory {
		return c, fault("policy_disk")
	}
	c.Mount = disk.Mount
	c.Directory = disk.Directory
	return c, nil
}

func (w *workArea) validatePolicy(p localSettings) (settings, error) {
	c, err := w.diskSettings(p.Disk)
	if err != nil {
		return c, err
	}
	if !utf8.ValidString(p.Name) || strings.TrimSpace(p.Name) != p.Name || len(p.Name) == 0 || len(p.Name) > 120 ||
		strings.IndexFunc(p.Name, func(r rune) bool { return unicode.IsControl(r) || unicode.In(r, unicode.Cf) }) >= 0 ||
		len(p.Jobs) > len(taskKinds) || p.Jobs == nil ||
		p.enables("automatic_encoding") && !p.enables("assessment") || p.Slots < 1 || p.Slots > 2 || p.Slots == 2 && w.shared == nil {
		return c, fault("policy_jobs")
	}
	for i, k := range p.Jobs {
		if !slices.Contains(taskKinds, k) || slices.Contains(p.Jobs[:i], k) {
			return c, fault("policy_jobs")
		}
	}
	if p.Hours != nil {
		window := *p.Hours
		if prepareWindow(&window) != nil {
			return c, fault("policy_hours")
		}
		c.workWindow = &window
	}
	budget := w.cpuBudget(p.CPUSet)
	if p.Threads < 1 || p.Threads > budget || p.EncodeThreads < 0 || p.EncodeThreads > budget || p.MaxLoad < 0 || p.MaxLoad > 100 ||
		p.Memory < 0 || p.Memory > 1024*gibibyte || p.Timeout < 30 || p.Timeout > 86400 ||
		p.CPUSet != "" && (runtime.GOOS != "linux" || c.Shared != nil) ||
		p.NUMA != "auto" && (c.Shared == nil || p.NUMA != "0" && p.NUMA != "1") {
		return c, fault("policy_cpu")
	}
	if p.CPUSet != "" {
		c.CPUList = p.CPUSet
	}
	c.Threads, c.MemoryReserve, c.DecodeLimitS, c.Slots = p.Threads, p.Memory, p.Timeout, p.Slots
	if err := c.resourceCheck(localLimits()); err != nil {
		return c, err
	}
	if p.Quota <= 0 || p.Quota > 4096*gibibyte || p.Reserve < gibibyte || p.Reserve > 1<<52 ||
		p.CacheHours < 0 || p.CacheHours > 8760 || (p.Reuse || p.AutoClean) && p.CacheHours == 0 {
		return c, fault("policy_storage")
	}
	c.Quota, c.FreeReserve, c.CacheHours = p.Quota, p.Reserve, p.CacheHours
	if p.Rate < 1<<20 || p.Rate > 256<<20 || p.Range < 256<<10 || p.Range > maxRange ||
		p.GalleryWait < 0 || p.GalleryWait > 10 {
		return c, fault("policy_network")
	}
	c.Rate, c.RangeBytes, c.GalleryWaitSeconds = p.Rate, p.Range, p.GalleryWait
	gpuScheduledOK := p.Coordinate && c.Shared != nil && c.Shared.GPUFFmpeg != "" && w.node != nil && w.node.nvenc
	gpuDirectOK := w.directNVENC()
	if p.Coordinate && (w.shared == nil || w.shared.client == nil) ||
		p.GPU && !gpuScheduledOK && !gpuDirectOK ||
		p.Device < -1 || p.Device > 65535 || p.GPUWait < 0 || p.GPUWait > 300 || p.GPUHold < 1 || p.GPUHold > gpuMaxHold ||
		p.GPUFree < 0 || p.GPUFree > 8192 || p.CQ < 1 || p.CQ > 51 || len(p.Preset) != 2 || p.Preset[0] != 'p' || p.Preset[1] < '1' || p.Preset[1] > '7' {
		return c, fault("policy_gpu")
	}
	if p.GPUHours != nil {
		window := *p.GPUHours
		if prepareWindow(&window) != nil {
			return c, fault("policy_hours")
		}
		p.GPUHours = &window
	}
	if p.DesktopGPU != nil {
		g := *p.DesktopGPU
		switch g.Backend {
		case "", "auto", "videotoolbox", "nvenc", "qsv", "amf":
		default:
			return c, fault("policy_gpu")
		}
		if g.Backend == "" {
			g.Backend = "auto"
		}
		if g.Preset == "" {
			g.Preset = "balanced"
		}
		if g.Device < -1 || g.Device > 65535 || g.Quality < 1 || g.Quality > 51 ||
			g.MinVRAMMiB < 0 || g.MinVRAMMiB > 8192 ||
			(g.Preset != "fast" && g.Preset != "balanced" && g.Preset != "quality") {
			return c, fault("policy_gpu")
		}
		p.DesktopGPU = &g
	}
	if c.Shared != nil {
		s := *c.Shared
		s.GPUPreset, s.GPUCQ, s.GPUHold, s.GPUFreeMiB, s.Window = p.Preset, &p.CQ, p.GPUHold, p.GPUFree, p.GPUHours
		s.device = max(p.Device, 0)
		if !p.GPU {
			s.GPUFFmpeg = ""
		}
		c.Shared = &s
	}
	c.local = &p
	return c, nil
}

func (w *workArea) newWorkBlock(now time.Time, cpu *float64) string {
	p := w.c.local
	if p == nil {
		return ""
	}
	if len(p.Jobs) == 0 {
		return "policy_no_jobs"
	}
	if w.c.workWindow.remaining(now, time.Minute) <= 0 {
		return "policy_closed"
	}
	if p.MaxLoad > 0 && (cpu == nil || *cpu >= float64(p.MaxLoad)) {
		return "policy_load"
	}
	return ""
}

type policyRecord struct {
	Revision uint64        `json:"revision"`
	Values   localSettings `json:"values"`
	// Retain the previous execution limits across a restart if a task is
	// checkpointed. Never let lowering a quota discard its checkpoint.
	Previous *localSettings `json:"previous,omitempty"`
}
type policyStore struct {
	// Serialize writes separately. A disk scan or adapter probe never holds the
	// lock used for selecting the current limits on the heartbeat path.
	writer      sync.Mutex
	mu          sync.Mutex
	files       map[string]*workArea
	saved       policyRecord
	live        *workArea
	next        *workArea
	active      int
	damaged     bool
	maintenance bool
	installHold bool
	install     installControl
}

func (w *workArea) owner() *workArea {
	if w.parent != nil {
		return w.parent
	}
	return w
}
func (p *policyStore) close() {
	for name, disk := range p.files {
		if name != "default" {
			disk.close()
		}
	}
}

func (w *workArea) hasCheckpoint() bool {
	for _, f := range []string{"active.json", "active-2.json"} {
		if _, err := w.root.Lstat(f); !errors.Is(err, fs.ErrNotExist) {
			return true
		}
	}
	return false
}

func (w *workArea) preparePolicy(v localSettings) (*workArea, error) {
	c, err := w.validatePolicy(v)
	if err != nil {
		return nil, err
	}
	p := w.policy
	disk := p.files[v.Disk]
	if disk == nil {
		disk, err = openWorkArea(c)
		if err != nil {
			return nil, fault("policy_disk")
		}
		p.files[v.Disk] = disk
	}
	// The scheduler, cache locks, control and recorder are shared. Settings and
	// mount handles remain immutable for the entire polling / execution cycle.
	a := &workArea{parent: w, root: disk.root, lock: disk.lock, mount: disk.mount, c: c, node: w.node, board: w.board, library: w.library, shared: w.shared}
	if _, err := a.free(); err != nil {
		return nil, err
	}
	return a, nil
}

func (w *workArea) loadPolicy() error {
	p := &policyStore{files: map[string]*workArea{"default": w}}
	w.policy = p
	initial := w.defaults()
	p.saved = policyRecord{Revision: 1, Values: initial}
	baseline, err := w.preparePolicy(initial)
	if err != nil {
		p.close()
		return err
	}
	p.live = baseline
	var record policyRecord
	ok, err := readState(w.root, policyFile, &record)
	if err == nil && !ok {
		return nil
	}
	if err == nil && record.Revision > 0 && record.Revision < 1<<53 {
		next, e := w.preparePolicy(record.Values)
		if e == nil {
			if record.Previous != nil {
				old, oldErr := w.preparePolicy(*record.Previous)
				if oldErr != nil {
					p.damaged = true
					return nil
				}
				if old.hasCheckpoint() {
					p.live, p.next, p.saved = old, next, record
					return nil
				}
			}
			if record.Values.Disk == "default" || !w.hasCheckpoint() {
				p.live, p.saved = next, record
				return nil
			}
		}
	}
	// Keep the console available for recovery but don't start jobs under
	// different resource limits when an override cannot be read.
	p.damaged = true
	return nil
}

func (w *workArea) currentArea() *workArea {
	if w.policy == nil {
		return w
	}
	w.policy.mu.Lock()
	defer w.policy.mu.Unlock()
	return w.policy.live
}

func (w *workArea) activateLocked() {
	p := w.policy
	if p.next == nil || p.active != 0 || p.maintenance || p.live.hasCheckpoint() {
		return
	}
	if w.board != nil {
		w.board.mu.Lock()
		w.board.node = p.next.c.local.Name
		w.board.checkpoints = p.next.root
		w.board.protected, _ = w.board.pendingKeys()
		if p.live.root != p.next.root {
			w.board.used = -1
		}
		w.board.mu.Unlock()
	}
	p.live, p.next = p.next, nil
	// Once both slots drained, the former disk is no longer required during
	// startup. A failed compaction keeps the conservative recovery record.
	if p.saved.Previous != nil {
		compact := p.saved
		compact.Previous = nil
		if writeState(w.root, policyFile, compact) == nil {
			p.saved = compact
		}
	}
	w.sweepMu.Lock()
	w.nextSweep = time.Time{}
	w.sweepMu.Unlock()
	if w.node != nil {
		select {
		case w.node.wake <- struct{}{}:
		default:
		}
	}
}

func (w *workArea) savePolicy(revision uint64, v localSettings, reset bool) error {
	p := w.policy
	p.writer.Lock()
	defer p.writer.Unlock()
	p.mu.Lock()
	live, revisionNow, busy, damaged := p.live, p.saved.Revision, p.maintenance, p.damaged
	p.mu.Unlock()
	if revisionNow != revision || revision == 0 {
		return fault("policy_changed")
	}
	if busy {
		return fault("policy_busy")
	}
	if damaged && !reset {
		return fault("policy_damaged")
	}
	if reset {
		v = w.defaults()
	}
	if !reset && !w.hasFilter() && (w.needsVideoFilter(v) || w.needsImageFilter(v)) {
		return fault("policy_filter")
	}
	next, err := w.preparePolicy(v)
	if err != nil {
		return err
	}
	if v.Quota < live.c.Quota || live.root != next.root {
		if _, err = next.used(); err != nil {
			return err
		}
	}
	if !reset && v.GPU && v.Device >= 0 && (!live.c.local.GPU || live.c.local.Device != v.Device) {
		cards := w.samples.sample(context.Background()).Adapters
		if runtime.GOOS == "windows" && len(cards) == 0 {
			// An explicit device selection may use the legacy CLI once.
			cards = readAdapters(context.Background())
		}
		if !slices.ContainsFunc(cards, func(a adapterSample) bool { return a.Index == v.Device }) {
			return fault("policy_device")
		}
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.maintenance || p.installHold {
		return fault("policy_busy")
	}
	if next.root != p.live.root && next.hasCheckpoint() {
		return fault("policy_disk_busy")
	}
	record := policyRecord{Revision: revision + 1, Values: v}
	if p.active != 0 || p.live.hasCheckpoint() {
		record.Previous = p.live.c.local
	}
	if _, err = w.free(); err != nil {
		return err
	}
	if err = writeState(w.root, policyFile, record); err != nil {
		return fault("policy_write")
	}
	p.next, p.saved, p.damaged = next, record, false
	w.activateLocked()
	return nil
}

// saveDesktopPolicy 以 Rust desktop-config.json 作为单一真源保存桌面策略：
// 复用排空切换与原子写盘逻辑，允许离线/旧 Server 无 task_filter 以及从 damaged 状态覆盖恢复。
func (w *workArea) saveDesktopPolicy(v localSettings) error {
	p := w.policy
	p.writer.Lock()
	defer p.writer.Unlock()
	p.mu.Lock()
	live, revisionNow, busy := p.live, p.saved.Revision, p.maintenance
	p.mu.Unlock()
	if busy {
		return fault("policy_busy")
	}
	next, err := w.preparePolicy(v)
	if err != nil {
		return err
	}
	if v.Quota < live.c.Quota || live.root != next.root {
		if _, err = next.used(); err != nil {
			return err
		}
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.maintenance || p.installHold {
		return fault("policy_busy")
	}
	if next.root != p.live.root && next.hasCheckpoint() {
		return fault("policy_disk_busy")
	}
	record := policyRecord{Revision: revisionNow + 1, Values: v}
	if p.active != 0 || p.live.hasCheckpoint() {
		record.Previous = p.live.c.local
	}
	if _, err = w.free(); err != nil {
		return err
	}
	if err = writeState(w.root, policyFile, record); err != nil {
		return fault("policy_write")
	}
	p.next, p.saved, p.damaged = next, record, false
	w.activateLocked()
	return nil
}

func (w *workArea) beginSlot(checkpoint string) (*workArea, func()) {
	p := w.policy
	if p == nil {
		return w, func() {}
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	w.activateLocked()
	a := p.live
	if p.damaged || p.maintenance {
		return nil, nil
	}
	if p.installHold || p.next != nil || checkpoint == "active-2.json" && a.capacity() < 2 {
		if _, err := a.root.Lstat(checkpoint); errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
	}
	p.active++
	return a, func() {
		p.mu.Lock()
		p.active--
		w.activateLocked()
		p.mu.Unlock()
	}
}

func (w *workArea) draining() bool {
	p := w.owner().policy
	if p == nil {
		return false
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.installHold || p.live != w || p.next != nil || p.maintenance || p.damaged
}

func (w *workArea) enabledCodecs(list []string) []string {
	out := make([]string, 0, len(list))
	for _, name := range list {
		if w.c.codecEnabled(name) {
			out = append(out, name)
		}
	}
	return out
}

func (w *workArea) hasFilter() bool {
	if w.node == nil {
		return false
	}
	w.node.mu.RLock()
	defer w.node.mu.RUnlock()
	return w.node.filter
}

// Old servers can skip assessments, encoding profiles and HEIF. They cannot
// exclude verification while still supplying other video tasks, or exclude
// manual encodes while allowing assessments. Do not claim, then discard.
func (w *workArea) needsVideoFilter(p localSettings) bool {
	return !p.enables("verification") && (p.enables("encoding") || p.enables("assessment")) ||
		!p.enables("encoding") && p.enables("assessment")
}
func (w *workArea) needsImageFilter(p localSettings) bool {
	return w.heifEnabled() && !p.enables("preview") && p.enables("heif")
}
