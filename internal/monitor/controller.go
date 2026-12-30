package monitor

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"path"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/a01lu01/nas-file-manager-server/internal/config"
	"github.com/a01lu01/nas-file-manager-server/internal/files"
	"github.com/a01lu01/nas-file-manager-server/internal/store"
)

type Controller struct {
	total    atomic.Int64
	pressure atomic.Int64
	roots    map[string]*rootMonitor
	cancel   context.CancelFunc
	workers  sync.WaitGroup
	once     sync.Once
}

const StateOnDemand = "on_demand"

type watchedDirectory struct {
	name, identity string
	modTimeNS      int64
}
type pendingFile struct {
	lastSignal   time.Time
	nextProbe    time.Time
	stableSince  time.Time
	version      string
	closed       bool
	writeClosed  bool
	promotion    uploadPromotion
	scan         bool
	signal       string
	activeWriter bool
	waiting      bool
}

type rootMonitor struct {
	discovery historyWalk
	recovery
	total               *atomic.Int64
	root                *files.Root
	onDemand            bool
	mounts              []*watchMount
	source              eventSource
	policy              config.FileMonitoring
	store               *store.Store
	watches             map[int]watchedDirectory
	registrationSteps   int
	coverageGap         string
	registration        directoryWalk
	scanner             directoryWalk
	pending             map[string]*pendingFile
	removed             map[string]bool
	changes             map[string]store.MonitorCandidate
	state               store.MonitorState
	resume              chan struct{}
	snapshotMu          sync.RWMutex
	snapshot            store.MonitorState
	committed           chan struct{}
	lastFlush           time.Time
	dirty               bool
	paused              bool
	scanEntries         int
	hardGap             bool
	disabled            bool
	history             []store.MonitorChange
	moves               map[uint32]pendingMove
	historyEpoch        uint64
	historySequence     uint64
	historySeenSequence uint64
	historyGapPending   bool
	rescans             map[string]bool
	directorySnapshot   map[string]string
	metricBase          sourceMetrics
	legacyOverflow      int64
	uploadOutputs       map[string]bool
	uploadClosures      map[string]uploadClosure
	uploadGeneration    uint64
	uploadSince         time.Time
}

func newRootMonitor(root *files.Root, source eventSource, policy config.FileMonitoring, db *store.Store) *rootMonitor {
	state := store.MonitorState{RootID: root.Config.ID, Revision: root.Revision, RunID: store.ID(), State: "initializing"}
	monitor := newEventMonitor(state, source, policy, db)
	monitor.root = root
	return monitor
}

func newEventMonitor(state store.MonitorState, source eventSource, policy config.FileMonitoring, db *store.Store) *rootMonitor {
	policy.Defaults()
	m := &rootMonitor{
		source: source, policy: policy, store: db,
		watches: map[int]watchedDirectory{}, registrationSteps: 32,
		pending: map[string]*pendingFile{}, removed: map[string]bool{},
		changes: map[string]store.MonitorCandidate{}, resume: make(chan struct{}, 1),
		moves: map[uint32]pendingMove{}, rescans: map[string]bool{},
		directorySnapshot: map[string]string{}, historyEpoch: source.Metrics().Epoch,
		state: state, committed: make(chan struct{}),
	}
	if registration := policy.VideoRegistrationFor(state.RootID); registration.Automatic() {
		m.uploadOutputs = make(map[string]bool, len(registration.AutomaticReplacements))
		for _, rule := range registration.AutomaticReplacements {
			m.uploadOutputs[rule.OutputDirectory] = true
		}
	}
	if m.uploadOutputs != nil || policy.AutomaticMediaFor(state.RootID) != nil {
		m.uploadClosures = make(map[string]uploadClosure)
	}
	return m
}

func New(policy *config.FileMonitoring, db *store.Store) (*Controller, error) {
	return newController(policy, db, newSource)
}

func newController(policy *config.FileMonitoring, db *store.Store, factory func() (eventSource, error)) (*Controller, error) {
	ctx, cancel := context.WithCancel(context.Background())
	c := &Controller{roots: map[string]*rootMonitor{}, cancel: cancel}
	if policy == nil {
		return c, nil
	}
	settings := *policy
	settings.Defaults()
	activeRoots := 0
	for _, root := range settings.Roots {
		if !root.OnDemand || len(root.WatchDirectories) > 0 {
			activeRoots++
		}
	}
	pool := make(chan struct{}, 3)
	for _, definition := range settings.Roots {
		m, err := openMonitor(definition, settings, db, factory)
		if err != nil {
			c.Close()
			return nil, err
		}
		m.total = &c.total
		m.pressure = &c.pressure
		m.pool = pool
		m.state.StartedMS = time.Now().UnixMilli()
		m.registrationSteps = max(1, min(32, 256/max(1, activeRoots)))
		c.roots[definition.RootID] = m
		if m.source == nil {
			continue
		}
		previous, err := db.LoadMonitorState(ctx, definition.RootID)
		if err == nil {
			if previous.Revision == m.state.Revision {
				if previous.RecoveryRequired || previous.ScanPaused || previous.ReconciliationPending {
					m.state.TaskNumber = previous.TaskNumber
				}
				m.state.PreviousComplete = previous.PreviousComplete
				if previous.State == "watching" && previous.WatchCount > 0 {
					m.state.PreviousComplete = previous.WatchCount
				}
				if m.onDemand && (previous.RecoveryRequired || previous.ScanPaused || previous.GapCode == "scan_budget" || previous.GapCode == "event_overflow") {
					m.gap("event_overflow", true)
					m.paused = previous.ScanPaused || previous.GapCode == "scan_budget"
					if m.paused {
						m.state.GapCode = "scan_budget"
					}
				}
			}
			m.state.GapCount += previous.GapCount
			m.state.OverflowCount = previous.OverflowCount
			m.state.DroppedCount = previous.DroppedCount
			m.state.HistoryDroppedCount = previous.HistoryDroppedCount
			m.metricBase = sourceMetrics{Coalesced: previous.CoalescedCount, QueueDropped: previous.QueueDroppedCount, KernelOverflows: previous.KernelOverflowCount}
			m.legacyOverflow = max(0, previous.OverflowCount-previous.QueueDroppedCount-previous.KernelOverflowCount)
			// Scoped watchers rebuild coverage on restart. Only a known event
			// gap triggers reconciliation within their configured directories.
			if m.onDemand {
				m.state.GapCount++
			} else {
				m.gap("restart_gap", true)
			}
			m.recordHistoryGap("restart_gap", sourceEvent{})
		} else if !errors.Is(err, store.ErrNotFound) {
			m.gap("storage_failure", false)
		}
		m.restoreIndex(ctx)
		if len(m.seed) == 0 || m.seedNeedsWalk {
			m.startWalk(&m.registration, ".")
		}
		m.publish()
		c.workers.Go(func() { m.run(ctx) })
	}
	return c, nil
}

func (c *Controller) Close() {
	if c == nil {
		return
	}
	c.once.Do(func() { c.cancel(); c.workers.Wait() })
}

// Total includes legacy and managed roots, including roots shared by multiple scopes.
func (c *Controller) Total() int64 {
	if c == nil {
		return 0
	}
	return c.total.Load()
}

func (c *Controller) Status(root string) (store.MonitorState, bool) {
	if c == nil {
		return store.MonitorState{}, false
	}
	m, ok := c.roots[root]
	if !ok {
		return store.MonitorState{}, false
	}
	m.snapshotMu.RLock()
	defer m.snapshotMu.RUnlock()
	return m.snapshot, true
}

// Commits signals the next persisted observation batch for a monitored root.
func (c *Controller) Commits(root string) <-chan struct{} {
	m := c.roots[root]
	if m == nil {
		return nil
	}
	m.snapshotMu.RLock()
	defer m.snapshotMu.RUnlock()
	return m.committed
}

func (c *Controller) Resume(root string) bool {
	m, ok := c.roots[root]
	if !ok || m.resume == nil {
		return false
	}
	select {
	case m.resume <- struct{}{}:
	default:
	}
	return true
}

// Current resolves the local object associated with a retained observation.
// The HTTP layer separately verifies the caller's NAS read permission.
func (c *Controller) Current(item store.MonitorCandidate) (files.Info, error) {
	m, ok := c.roots[item.RootID]
	if !ok || m.state.Revision != item.Revision || !observablePath(item.Path) {
		return files.Info{}, files.ErrChanged
	}
	return m.stat(item.Path)
}

func observablePath(name string) bool {
	if name == "." {
		return true
	}
	if _, err := files.Path(name, false); err != nil {
		return false
	}
	for _, part := range strings.Split(name, "/") {
		if part == files.InternalDirectory || strings.EqualFold(part, "@eaDir") || strings.EqualFold(part, "#recycle") {
			return false
		}
	}
	return true
}

func (m *rootMonitor) gap(code string, reconcile bool) {
	m.gapAt(code, ".", reconcile)
}

func (m *rootMonitor) gapAt(code, scope string, reconcile bool) {
	if m.uploadClosures != nil {
		m.uploadGeneration++
		m.uploadSince = time.Now()
		clear(m.uploadClosures)
	}
	if !m.state.ReconciliationPending || m.state.GapCode != code {
		m.state.GapCount++
	}
	m.state.ReconciliationPending = true
	m.state.GapCode = code
	m.dirty = true
	if !reconcile {
		// A later directory creation or scan must not hide a persistent hole.
		if m.coverageGap == "" || code == "root_changed" || code == "watch_system_limit" || code == "watch_total_limit" {
			m.coverageGap = code
		}
		m.hardGap = true
		return
	}
	if m.scanner.active() {
		m.queueRescan(scope)
		return
	}
	m.startWalk(&m.scanner, scope)
}

func (m *rootMonitor) addWatch(name string, file files.File, identity string, modTimeNS int64) {
	if _, ok := m.directorySnapshot[identity]; ok {
		return
	}
	if len(m.watches) >= m.policy.MaxDirectories {
		m.gap("watch_limit", false)
		return
	}
	if m.total != nil {
		if m.total.Add(1) > int64(m.policy.MaxTotalDirectories) {
			m.total.Add(-1)
			m.gap("watch_total_limit", false)
			return
		}
		defer func() {
			if _, ok := m.directorySnapshot[identity]; !ok {
				m.total.Add(-1)
			}
		}()
	}
	watch, err := m.source.Add(file)
	if err != nil {
		code := "watch_registration_failed"
		if errors.Is(err, syscall.ENOSPC) {
			code = "watch_system_limit"
		} else if errors.Is(err, os.ErrPermission) {
			code = "watch_denied"
		}
		m.gap(code, false)
		return
	}
	// A rename between the bounded open and registration invalidates this name.
	var confirmedID string
	if root, relative := m.mountFor(name); root != nil {
		confirmedID, err = root.LstatDirectoryIdentity(relative)
	} else {
		var confirmed files.Info
		confirmed, err = m.stat(name)
		confirmedID = confirmed.Identity
	}
	if err != nil || confirmedID != identity {
		m.source.Remove(watch)
		m.gap("registration_window", true)
		return
	}
	if m.state.FirstWatchMS == 0 {
		m.state.FirstWatchMS = time.Now().UnixMilli()
	}
	m.indexDirty = true
	m.watches[watch] = watchedDirectory{name: name, identity: identity, modTimeNS: modTimeNS}
	// One writer per root. Other goroutines resolve identities under snapshotMu.
	m.snapshotMu.Lock()
	m.directorySnapshot[identity] = name
	m.snapshotMu.Unlock()
	m.dirty = true
}

func (m *rootMonitor) refreshDirectoryModTime(watch int, name string) {
	entry, ok := m.watches[watch]
	if !ok {
		return
	}
	if info, err := m.stat(name); err == nil && info.Identity == entry.identity {
		entry.modTimeNS = info.ModTimeNS
		m.watches[watch] = entry
		m.indexDirty = true
	}
}

func (m *rootMonitor) removeWatches(name string) {
	for watch, directory := range m.watches {
		if name == "." || directory.name == name || strings.HasPrefix(directory.name, name+"/") {
			m.source.Remove(watch)
			m.snapshotMu.Lock()
			delete(m.directorySnapshot, directory.identity)
			m.snapshotMu.Unlock()
			delete(m.watches, watch)
			m.indexDirty = true
			if m.total != nil {
				m.total.Add(-1)
			}
			m.dirty = true
		}
	}
}

func (m *rootMonitor) handle(event sourceEvent) {
	if event.Kind&overflowEvent != 0 {
		scope := "."
		if directory, ok := m.watches[event.Watch]; ok && event.Scoped {
			scope = directory.name
		}
		m.gapAt("event_overflow", scope, true)
		if event.HistoryLost {
			m.clearMoves()
			m.historyEpoch = max(m.historyEpoch, event.Epoch)
			for _, entry := range m.pending {
				if entry.activeWriter {
					entry.activeWriter = false
					entry.closed = false
					entry.writeClosed = false
					entry.scan = true
					entry.waiting = false
					entry.lastSignal = time.Now()
					entry.nextProbe = entry.lastSignal.Add(200 * time.Millisecond)
				}
			}
			m.recordHistoryGap("event_overflow", event)
		}
		return
	}
	directory, ok := m.watches[event.Watch]
	if !ok || m.disabled {
		return
	}
	if event.Kind&invalidEvent != 0 {
		m.removeWatches(directory.name)
		m.registration.cancelScope(directory.name)
		m.scanner.cancelScope(directory.name)
		if directory.name == "." || m.invalidateMount(directory.name) {
			m.disabled = directory.name == "."
			m.state.ErrorCode = "root_changed"
			m.gap("root_changed", false)
			m.recordHistoryGap("root_changed", event)
		}
		return
	}
	name := path.Join(directory.name, event.Name)
	if event.Name == "" || !observablePath(name) {
		return
	}
	promotion := m.observeHistory(event, directory, name)
	m.observeUploadClosure(event, directory, name)
	if event.Kind&removeEvent != 0 {
		// A move to a recycle bin may never get a visible destination.
		// Keep the exact old observation until the pairing window closes.
		move, ok := m.moves[event.Cookie]
		if event.Kind&moveFromEvent != 0 && ok && move.name == name && !move.directory &&
			config.RecordingExtension(name) != "" && m.policy.VideoRegistrationFor(m.state.RootID).Managed(name) {
			move.deferRemoval = true
			m.moves[event.Cookie] = move
		} else {
			m.queueRemoval(name, event.Kind&directoryEvent != 0)
		}
		delete(m.pending, name)
		if event.Kind&directoryEvent != 0 {
			m.refreshDirectoryModTime(event.Watch, directory.name)
			m.removeWatches(name)
			m.registration.cancelScope(name)
			m.scanner.cancelScope(name)
			for scope := range m.rescans {
				if withinScope(name, scope) {
					delete(m.rescans, scope)
				}
			}
			for queued := range m.pending {
				if withinScope(name, queued) {
					delete(m.pending, queued)
				}
			}
		}
		return
	}
	if event.Kind&directoryEvent != 0 {
		if event.Kind&(createEvent|moveEvent) != 0 {
			m.refreshDirectoryModTime(event.Watch, directory.name)
			if !m.registration.add(name, m.policy.MaxDirectories) {
				m.gap("watch_queue_limit", false)
			}
			if !m.scanner.add(name, m.policy.MaxDirectories) {
				m.gap("scan_limit", false)
			}
			if !m.state.ReconciliationPending || m.state.GapCode != "registration_window" {
				m.state.GapCount++
			}
			m.state.ReconciliationPending = true
			m.state.GapCode = "registration_window"
			m.dirty = true
			m.recordHistoryGap("registration_window", event)
		}
		return
	}
	m.enqueue(name, event.Kind, false)
	if entry := m.pending[name]; entry != nil && promotion.identity != "" {
		entry.promotion = promotion
	}
}

func (m *rootMonitor) queueRemoval(name string, descendants bool) {
	if _, exists := m.removed[name]; !exists && len(m.removed) >= m.policy.MaxPending {
		m.state.DroppedCount++
		m.gap("pending_limit", true)
		return
	}
	m.removed[name] = m.removed[name] || descendants
}

func (m *rootMonitor) enqueue(name string, kind eventKind, scan bool) {
	if !observablePath(name) {
		return
	}
	entry := m.pending[name]
	if entry == nil {
		if len(m.pending) >= m.policy.MaxPending {
			m.state.DroppedCount++
			m.gap("pending_limit", true)
			return
		}
		entry = &pendingFile{}
		m.pending[name] = entry
	}
	now := time.Now()
	wasWaiting := entry.waiting
	entry.waiting = false
	entry.lastSignal = now
	entry.scan = entry.scan || scan
	if !scan && kind&(createEvent|writeEvent|moveEvent) != 0 {
		entry.promotion = uploadPromotion{}
	}
	if kind&metadataEvent != 0 {
		entry.scan = true
		entry.signal = "metadata"
	}
	if kind&writeEvent != 0 {
		entry.closed = false
		entry.writeClosed = false
		entry.activeWriter = true
		entry.signal = "changed"
	}
	if kind&closeEvent != 0 {
		entry.closed = true
		entry.writeClosed = true
		entry.activeWriter = false
		entry.signal = "closed"
	}
	if kind&moveEvent != 0 {
		if !scan {
			entry.closed = true
			entry.writeClosed = false
			entry.activeWriter = false
		}
		entry.signal = "moved"
	}
	if scan {
		entry.signal = "reconciled"
	}
	if entry.nextProbe.IsZero() || wasWaiting {
		entry.nextProbe = now.Add(200 * time.Millisecond)
	}
	m.dirty = true
}

func CandidateID(root, revision, identity string) string {
	sum := sha256.Sum256([]byte(root + "\x00" + revision + "\x00" + identity))
	return hex.EncodeToString(sum[:])
}

func temporaryName(name string) bool {
	value := strings.ToLower(name)
	for _, suffix := range []string{".uploading", ".part", ".tmp", ".download", ".crdownload"} {
		if strings.HasSuffix(value, suffix) {
			return true
		}
	}
	return false
}

func (m *rootMonitor) probe(name string, entry *pendingFile, now time.Time) {
	info, err := m.stat(name)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			m.queueRemoval(name, false)
		}
		delete(m.pending, name)
		return
	}
	if info.Directory {
		delete(m.pending, name)
		return
	}
	if info.Version != entry.version {
		entry.version = info.Version
		entry.stableSince = now
	}
	if entry.promotion.identity != "" && !entry.promotion.matches(m.uploadGeneration, info) {
		entry.promotion = uploadPromotion{}
	}
	item := store.MonitorCandidate{ID: CandidateID(m.state.RootID, m.state.Revision, info.Identity), RootID: m.state.RootID, Revision: m.state.Revision, Path: name, Identity: info.Identity, Version: info.Version, SizeBytes: info.Size, ModifiedMS: info.ModifiedMS, ObservedMS: now.UnixMilli(), StableSinceMS: entry.stableSince.UnixMilli(), State: "writing", Signal: entry.signal, WriteClosed: entry.writeClosed || entry.promotion.identity != ""}
	if _, exists := m.changes[item.ID]; !exists && len(m.changes) >= m.policy.MaxPending {
		entry.nextProbe = now.Add(100 * time.Millisecond)
		return
	}
	quiet := time.Duration(m.policy.QuietSeconds) * time.Second
	stable := now.Sub(entry.stableSince) >= quiet && now.Sub(entry.lastSignal) >= quiet
	if temporaryName(name) {
		item.ErrorCode = "temporary_name"
		delete(m.pending, name)
	} else if stable && !entry.activeWriter && (entry.closed || entry.scan) {
		item.State = "awaiting_verification"
		item.ErrorCode = "completion_unknown"
		delete(m.pending, name)
	} else if entry.activeWriter {
		entry.waiting = true
	} else {
		entry.nextProbe = now.Add(time.Second)
	}
	m.change(item)
}

func (m *rootMonitor) change(item store.MonitorCandidate) {
	if _, exists := m.changes[item.ID]; !exists && len(m.changes) >= m.policy.MaxPending {
		m.state.DroppedCount++
		m.gap("pending_limit", true)
		return
	}
	m.changes[item.ID] = item
	m.dirty = true
}

func (m *rootMonitor) processRemoved() {
	for name, descendants := range m.removed {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		items, err := m.store.MonitorCandidatesAt(ctx, m.state.RootID, m.state.Revision, name, descendants, m.policy.MaxPending)
		cancel()
		if err != nil {
			m.state.ErrorCode = "storage_failure"
			return
		}
		for id, item := range m.changes {
			if item.Path == name || descendants && strings.HasPrefix(item.Path, name+"/") {
				items = append(items, item)
				delete(m.changes, id)
			}
		}
		if len(items) >= m.policy.MaxPending {
			m.gap("removal_window", true)
		}
		for _, item := range items {
			if updated, ok := m.changes[item.ID]; ok && updated.Path != item.Path {
				continue
			}
			if info, err := m.stat(item.Path); err == nil && info.Identity == item.Identity {
				continue
			}
			item.State = "missing"
			item.Signal = "removed"
			item.ErrorCode = ""
			item.ObservedMS = time.Now().UnixMilli()
			m.change(item)
		}
		delete(m.removed, name)
		m.dirty = true
		return
	}
}

func (m *rootMonitor) publish() {
	m.updateMetrics()
	previous := m.state.State
	if m.coverageGap != "" {
		m.state.GapCode = m.coverageGap
	}
	m.state.ScanPaused = m.paused
	m.state.RecoveryRequired = m.scanner.active() || m.paused || len(m.rescans) > 0
	m.state.WaitingDirectories = len(m.registration.queued) + len(m.seed)
	m.state.RunDropped = m.state.QueueDroppedCount - m.metricBase.QueueDropped
	m.state.RunOverflows = m.state.KernelOverflowCount - m.metricBase.KernelOverflows
	if !m.registration.active() && len(m.seed) == 0 && !m.hardGap && !m.disabled && len(m.watches) > 0 {
		if m.state.VerifiedMS == 0 {
			m.state.VerifiedMS = time.Now().UnixMilli()
			m.dirty = true
		}
		if m.state.RegisteredMS == 0 {
			m.state.RegisteredMS = m.state.VerifiedMS
		}
		m.state.PreviousComplete = len(m.watches)
	}
	m.state.WatchCount = len(m.watches)
	m.state.PendingCount = len(m.pending)
	m.state.UpdatedMS = time.Now().UnixMilli()
	if m.disabled || m.hardGap || m.paused {
		m.state.State = "degraded"
	} else if m.registration.active() || len(m.seed) > 0 {
		m.state.State = "initializing"
	} else if m.scanner.active() {
		m.state.State = "reconciling"
	} else {
		m.state.State = "watching"
	}
	// A registration/reconciliation round keeps its number through pause,
	// resume, repeated publication and any pending follow-up directories.
	if m.state.State == "watching" && !m.state.ReconciliationPending && !m.state.RecoveryRequired {
		m.state.TaskNumber = ""
	} else if m.state.TaskNumber == "" && m.store != nil {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		n, err := m.store.NewScanNumber(ctx, m.state.UpdatedMS)
		cancel()
		if err == nil {
			m.state.TaskNumber = n
			m.dirty = true
		}
	}
	if previous != m.state.State {
		m.dirty = true
	}
	m.snapshotMu.Lock()
	m.snapshot = m.state
	m.snapshotMu.Unlock()
}

func (m *rootMonitor) flush() {
	items := make([]store.MonitorCandidate, 0, 128)
	for _, item := range m.changes {
		items = append(items, item)
		if len(items) == 64 {
			break
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	count := min(128-len(items), len(m.history))
	state := m.state
	if state.ErrorCode == "storage_failure" {
		state.ErrorCode = ""
	}
	dropped, err := m.store.SaveMonitorMeasured(ctx, &state, items, m.history[:count], m.policy)
	cancel()
	if err != nil {
		m.lastFlush = time.Now()
		if state.ErrorCode == "" {
			m.state.ErrorCode = "storage_failure"
		}
		return
	}
	m.state.ErrorCode = state.ErrorCode
	m.state.SaveWaitUS, m.state.SaveWorkUS, m.state.SaveCommitUS = state.SaveWaitUS, state.SaveWorkUS, state.SaveCommitUS
	for _, item := range items {
		delete(m.changes, item.ID)
	}
	remaining := copy(m.history, m.history[count:])
	clear(m.history[remaining:])
	m.history = m.history[:remaining]
	if dropped > 0 {
		m.state.DroppedCount += dropped
		m.state.ReconciliationPending = true
		m.state.GapCode = "candidate_limit"
		m.hardGap = true
	}
	m.snapshotMu.Lock()
	close(m.committed)
	m.committed = make(chan struct{})
	m.snapshotMu.Unlock()
	m.lastFlush = time.Now()
	m.dirty = len(m.changes) > 0 || len(m.history) > 0 || m.historyGapPending
}

func (m *rootMonitor) run(ctx context.Context) {
	defer m.closeMounts()
	defer m.discovery.close()
	defer m.source.Close()
	defer m.registration.close()
	defer m.scanner.close()
	period := m.interval()
	ticker := time.NewTicker(period)
	defer ticker.Stop()
	events := m.source.Events()
	for {
		select {
		case <-ctx.Done():
			m.publish()
			m.saveIndex(context.Background(), true)
			m.state.State = "stopped"
			m.state.UpdatedMS = time.Now().UnixMilli()
			deadline := time.Now().Add(6 * time.Second)
			for time.Now().Before(deadline) {
				previous := len(m.changes) + len(m.history)
				m.flush()
				if len(m.changes)+len(m.history) == 0 || len(m.changes)+len(m.history) == previous {
					break
				}
			}
			return
		case event, ok := <-events:
			if !ok {
				events = nil
				m.disabled = true
				m.state.ErrorCode = "source_unavailable"
				m.gap("source_unavailable", false)
				m.recordHistoryGap("source_unavailable", sourceEvent{})
			} else {
				m.handle(event)
			}
		case <-m.resume:
			if m.paused {
				m.paused = false
				m.scanEntries = 0
			} else if m.state.ReconciliationPending && !m.scanner.active() {
				m.startWalk(&m.scanner, ".")
				m.scanEntries = 0
			}
		case now := <-ticker.C:
			if !m.disabled {
				m.expireMoves(now)
				if m.historyGapPending && len(m.history) < m.policy.MaxPending {
					m.historyGapPending = false
					m.recordHistoryGap("history_limit", sourceEvent{})
				}
				m.registerBatch(ctx)
				if next := m.interval(); next != period {
					period = next
					ticker.Reset(next)
				}
				if m.scanner.active() && !m.paused {
					budget := min(32, m.policy.ScanEntryBudget-m.scanEntries, m.policy.MaxPending-len(m.pending), m.policy.MaxPending-len(m.changes))
					count := 0
					if budget > 0 {
						count = m.scanner.step(m, true, budget)
					}
					m.scanEntries += count
					m.state.ScannedEntries += int64(count)
					if m.scanEntries >= m.policy.ScanEntryBudget && m.scanner.active() {
						m.paused = true
						m.state.ReconciliationPending = true
						m.state.GapCode = "scan_budget"
					}
				}
				m.finishReconciliation()
				count := 0
				for name, entry := range m.pending {
					if !entry.waiting && !now.Before(entry.nextProbe) {
						m.probe(name, entry, now)
						count++
						if count == 8 {
							break
						}
					}
				}
				m.processRemoved()
			}
			m.publish()
			interval := 2 * time.Second
			if len(m.history)+len(m.changes) >= 128 {
				interval = 500 * time.Millisecond
			}
			if len(m.changes) == 0 && len(m.history) == 0 && (m.registration.active() || len(m.seed) > 0) && !m.hardGap {
				interval = 5 * time.Second
			}
			if m.state.VerifiedMS > m.lastFlush.UnixMilli() {
				interval = 0
			}
			if m.dirty && now.Sub(m.lastFlush) >= interval {
				m.flush()
			}
			m.saveIndex(ctx, false)
		}
	}
}
