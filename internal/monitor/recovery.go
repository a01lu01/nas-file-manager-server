package monitor

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"sort"
	"strings"
	"sync/atomic"
	"time"
)

// A hint cannot grant access or establish coverage. Only live descriptors count.
type checkpointEntry struct{ Name, Identity string }
type checkpoint struct {
	Scope   string
	Saved   int64
	Entries []checkpointEntry
}
type recovery struct {
	pool       chan struct{}
	pressure   *atomic.Int64
	seed       []checkpointEntry
	indexDirty bool
	lastIndex  time.Time
}

func (c *Controller) Foreground() func() {
	if c == nil {
		return func() {}
	}
	c.pressure.Add(1)
	return func() { c.pressure.Add(-1) }
}

// A writer that has been probed and left open will wake on its next event.
// Keep tracking it without stalling directory registration in the meantime.
func (m *rootMonitor) probesPending() bool {
	for _, entry := range m.pending {
		if !entry.waiting {
			return true
		}
	}
	return false
}

func (m *rootMonitor) interval() time.Duration {
	m.state.YieldReason = ""
	switch {
	case !m.registration.active():
		return 100 * time.Millisecond
	case m.source.Metrics().Depth > 0 || len(m.changes) > 0 || m.probesPending():
		m.state.YieldReason = "events"
	case m.pressure != nil && m.pressure.Load() > 0:
		m.state.YieldReason = "foreground"
	case m.state.SaveWaitUS > 150000:
		m.state.YieldReason = "storage"
	default:
		return 15 * time.Millisecond
	}
	return 100 * time.Millisecond
}

func (m *rootMonitor) indexScope() string {
	parts := []string{m.state.Revision}
	for _, mount := range m.mounts {
		parts = append(parts, mount.prefix+"\x00"+mount.root.Revision+"\x00"+mount.root.Config.Path)
	}
	sum := sha256.Sum256([]byte(strings.Join(parts, "\n")))
	return hex.EncodeToString(sum[:])
}

const checkpointLimit = 16 << 20

func (m *rootMonitor) restoreIndex(ctx context.Context) {
	if m.store == nil || !m.onDemand || m.hardGap {
		return
	}
	raw, err := m.store.ReadMetadata(ctx, "watch_index_v1/"+m.state.RootID)
	var index checkpoint
	if err != nil || len(raw) == 0 || len(raw) > checkpointLimit || json.Unmarshal([]byte(raw), &index) != nil || index.Scope != m.indexScope() ||
		index.Saved < time.Now().Add(-30*24*time.Hour).Unix() || len(index.Entries) > m.policy.MaxDirectories {
		return
	}
	for _, e := range index.Entries {
		root, _ := m.mountFor(e.Name)
		if root == nil || e.Identity == "" || !observablePath(e.Name) {
			return
		}
	}
	m.seed = index.Entries
}
func (m *rootMonitor) restoreOne() {
	e := m.seed[0]
	m.seed = m.seed[1:]
	root, relative := m.mountFor(e.Name)
	if root == nil {
		return
	}
	f, id, err := openChecked(root, relative)
	if err == nil {
		if id == e.Identity {
			m.addWatch(e.Name, f, id)
			if m.directorySnapshot[id] == e.Name {
				m.state.Restored++
			}
		}
		f.Close()
	}
	if len(m.seed) == 0 && !m.hardGap && m.state.Restored > 0 {
		m.state.RegisteredMS = time.Now().UnixMilli()
	}
}
func (m *rootMonitor) saveIndex(parent context.Context, final bool) {
	if !m.onDemand || !m.indexDirty || m.store == nil || m.disabled || m.hardGap || m.registration.active() || len(m.watches) == 0 || (!final && time.Since(m.lastIndex) < time.Minute) {
		return
	}
	m.lastIndex = time.Now()
	idx := checkpoint{Scope: m.indexScope(), Saved: m.lastIndex.Unix(), Entries: make([]checkpointEntry, 0, len(m.watches))}
	for _, e := range m.watches {
		idx.Entries = append(idx.Entries, checkpointEntry{e.name, e.identity})
	}
	sort.Slice(idx.Entries, func(i, j int) bool { return idx.Entries[i].Name < idx.Entries[j].Name })
	raw, err := json.Marshal(idx)
	if err != nil || len(raw) > checkpointLimit {
		return
	}
	ctx, cancel := context.WithTimeout(parent, 2*time.Second)
	defer cancel()
	key := "watch_index_v1/" + m.state.RootID
	old, err := m.store.ReadMetadata(ctx, key)
	if err == nil {
		if done, err := m.store.WriteMetadata(ctx, key, old, string(raw)); err == nil && done {
			m.indexDirty = false
		}
	}
}
