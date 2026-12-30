package monitor

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"path"
	"sort"
	"strings"
	"sync/atomic"
	"time"
)

const (
	watchIndexPrefix       = "watch_index_v2/"
	legacyWatchIndexPrefix = "watch_index_v1/"
)

// A hint cannot grant access or establish coverage. Only live descriptors count.
type checkpointEntry struct {
	Name      string
	Identity  string
	ModTimeNS int64 `json:"ModTimeNS,omitempty"`
	Children  int   `json:"Children,omitempty"`
}

type checkpoint struct {
	Scope   string
	Saved   int64
	Entries []checkpointEntry
}

type recovery struct {
	pool          chan struct{}
	pressure      *atomic.Int64
	seed          []checkpointEntry
	seedNeedsWalk bool
	seedVerified  map[string]bool
	indexDirty    bool
	lastIndex     time.Time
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
	case !m.registration.active() && len(m.seed) == 0:
		return 100 * time.Millisecond
	case m.source.Metrics().Depth > 0 || len(m.changes) > 0 || m.probesPending():
		m.state.YieldReason = "events"
	case m.pressure != nil && m.pressure.Load() > 0:
		m.state.YieldReason = "foreground"
	case m.state.SaveWaitUS > 150000:
		m.state.YieldReason = "storage"
	default:
		return 10 * time.Millisecond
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

func pathDepth(name string) int {
	if name == "." || name == "" {
		return 0
	}
	return 1 + strings.Count(name, "/")
}

func sortCheckpointEntries(entries []checkpointEntry) {
	sort.Slice(entries, func(i, j int) bool {
		da, db := pathDepth(entries[i].Name), pathDepth(entries[j].Name)
		sa, sb := da <= 2, db <= 2
		if sa != sb {
			return sa
		}
		if sa && da != db {
			return da < db
		}
		if !sa && entries[i].ModTimeNS != entries[j].ModTimeNS {
			return entries[i].ModTimeNS > entries[j].ModTimeNS
		}
		return entries[i].Name < entries[j].Name
	})
}

func (m *rootMonitor) coversActiveMounts(entries []checkpointEntry) bool {
	if len(entries) == 0 {
		return false
	}
	present := make(map[string]bool, len(entries))
	for _, e := range entries {
		present[e.Name] = true
	}
	if !m.onDemand {
		return present["."]
	}
	for _, mount := range m.mounts {
		if !mount.disabled.Load() && !present[mount.prefix] {
			return false
		}
	}
	return true
}

func (m *rootMonitor) restoreIndex(ctx context.Context) {
	m.seed = nil
	m.seedNeedsWalk = false
	m.seedVerified = nil
	if m.store == nil || !m.onDemand || m.hardGap {
		return
	}
	raw, err := m.store.ReadMetadata(ctx, watchIndexPrefix+m.state.RootID)
	isV1 := false
	if err == nil && len(raw) == 0 {
		raw, err = m.store.ReadMetadata(ctx, legacyWatchIndexPrefix+m.state.RootID)
		isV1 = true
	}
	var index checkpoint
	if err != nil || len(raw) == 0 || len(raw) > checkpointLimit || json.Unmarshal([]byte(raw), &index) != nil || index.Scope != m.indexScope() ||
		index.Saved < time.Now().Add(-30*24*time.Hour).Unix() || len(index.Entries) == 0 || len(index.Entries) > m.policy.MaxDirectories {
		return
	}
	for _, e := range index.Entries {
		root, _ := m.mountFor(e.Name)
		if root == nil || e.Identity == "" || !observablePath(e.Name) {
			return
		}
	}
	if !isV1 && !m.coversActiveMounts(index.Entries) {
		return
	}
	sortCheckpointEntries(index.Entries)
	m.seed = index.Entries
	m.seedNeedsWalk = isV1
}

func (m *rootMonitor) restoreOne() {
	e := m.seed[0]
	m.seed = m.seed[1:]
	root, relative := m.mountFor(e.Name)
	if root == nil {
		return
	}
	f, info, err := openChecked(root, relative)
	if err == nil && info.Identity == e.Identity {
		m.addWatch(e.Name, f, info.Identity, info.ModTimeNS)
		if m.directorySnapshot[info.Identity] == e.Name {
			m.state.Restored++
		}
		f.Close()
		if !m.seedNeedsWalk {
			if info.ModTimeNS == e.ModTimeNS {
				if m.seedVerified == nil {
					m.seedVerified = map[string]bool{}
				}
				m.seedVerified[e.Name] = true
			} else {
				m.registration.add(e.Name, m.policy.MaxDirectories)
			}
		}
	} else {
		if f != nil {
			f.Close()
		}
		if !m.seedNeedsWalk {
			parent := path.Dir(e.Name)
			if e.Name == "." || parent == "." {
				m.startWalk(&m.registration, ".")
			} else if pRoot, _ := m.mountFor(parent); pRoot != nil {
				m.registration.add(parent, m.policy.MaxDirectories)
			} else {
				m.startWalk(&m.registration, ".")
			}
		}
	}
	if len(m.seed) == 0 && !m.hardGap && m.state.Restored > 0 {
		m.state.RegisteredMS = time.Now().UnixMilli()
	}
}

func (m *rootMonitor) saveIndex(parent context.Context, final bool) {
	if !m.onDemand || !m.indexDirty || m.store == nil || m.disabled || m.hardGap || m.registration.active() || len(m.seed) > 0 || len(m.watches) == 0 || (!final && time.Since(m.lastIndex) < time.Minute) {
		return
	}
	m.lastIndex = time.Now()
	children := make(map[string]int, len(m.watches))
	for _, e := range m.watches {
		if e.name != "." {
			children[path.Dir(e.name)]++
		}
	}
	idx := checkpoint{Scope: m.indexScope(), Saved: m.lastIndex.Unix(), Entries: make([]checkpointEntry, 0, len(m.watches))}
	for _, e := range m.watches {
		idx.Entries = append(idx.Entries, checkpointEntry{
			Name:      e.name,
			Identity:  e.identity,
			ModTimeNS: e.modTimeNS,
			Children:  children[e.name],
		})
	}
	sortCheckpointEntries(idx.Entries)
	raw, err := json.Marshal(idx)
	if err != nil || len(raw) > checkpointLimit {
		return
	}
	ctx, cancel := context.WithTimeout(parent, 2*time.Second)
	defer cancel()
	key := watchIndexPrefix + m.state.RootID
	old, err := m.store.ReadMetadata(ctx, key)
	if err == nil {
		if done, err := m.store.WriteMetadata(ctx, key, old, string(raw)); err == nil && done {
			m.indexDirty = false
		}
	}
}
