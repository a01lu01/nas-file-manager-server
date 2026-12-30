package monitor

import (
	"crypto/sha256"
	"encoding/hex"
	"strings"
	"sync/atomic"
	"time"

	"github.com/a01lu01/nas-file-manager-server/internal/config"
	"github.com/a01lu01/nas-file-manager-server/internal/files"
	"github.com/a01lu01/nas-file-manager-server/internal/store"
)

type watchMount struct {
	within   bool
	prefix   string
	root     *files.Root
	disabled atomic.Bool
}

// The share's revision stays stable when optional watches are enabled. The
// SMB read revision on stored assets continues to bind the actual share.
func openMonitor(definition config.MonitorRoot, policy config.FileMonitoring, db *store.Store, factory func() (eventSource, error)) (*rootMonitor, error) {
	if !definition.OnDemand {
		root, err := files.Open(config.Root{ID: definition.RootID, Backend: "delegated_local", Path: definition.Path})
		if err != nil {
			return nil, err
		}
		source, err := factory()
		if err != nil {
			root.Close()
			return nil, err
		}
		return newRootMonitor(root, source, policy, db), nil
	}

	revision := sha256.Sum256([]byte("on-demand\x00" + definition.RootID))
	state := store.MonitorState{
		RootID: definition.RootID, Revision: hex.EncodeToString(revision[:]), RunID: store.ID(),
		State: StateOnDemand, UpdatedMS: time.Now().UnixMilli(),
	}
	if len(definition.WatchDirectories) == 0 {
		return &rootMonitor{onDemand: true, policy: policy, state: state, snapshot: state}, nil
	}
	source, err := factory()
	if err != nil {
		state.State, state.ErrorCode = "degraded", "source_unavailable"
		return &rootMonitor{onDemand: true, policy: policy, state: state, snapshot: state}, nil
	}
	m := newEventMonitor(state, source, policy, db)
	m.onDemand = true
	for _, watch := range definition.WatchDirectories {
		root, err := files.Open(config.Root{ID: definition.RootID, Backend: "delegated_local", Path: watch.Path, ReadOnly: true})
		if err != nil {
			m.state.ErrorCode = "directory_unavailable"
			m.gap("directory_unavailable", false)
			continue
		}
		m.mounts = append(m.mounts, &watchMount{within: watch.Within, prefix: watch.Prefix, root: root})
	}
	return m, nil
}

func (c *Controller) OnDemand(root string) bool {
	if c == nil {
		return false
	}
	m := c.roots[root]
	return m != nil && m.onDemand
}

func (c *Controller) Scoped(root string) bool {
	if c == nil {
		return false
	}
	m := c.roots[root]
	return m != nil && len(m.mounts) > 0
}

func (m *rootMonitor) mountFor(name string) (*files.Root, string) {
	if m.root != nil {
		return m.root, name
	}
	for _, mount := range m.mounts {
		if mount.disabled.Load() {
			continue
		}
		if mount.within && (name == mount.prefix || strings.HasPrefix(name, mount.prefix+"/")) {
			return mount.root, name
		}
		if mount.prefix == "." {
			return mount.root, name
		}
		if name == mount.prefix {
			return mount.root, "."
		}
		if relative, ok := strings.CutPrefix(name, mount.prefix+"/"); ok {
			return mount.root, relative
		}
	}
	return nil, ""
}

func (m *rootMonitor) stat(name string) (files.Info, error) {
	root, relative := m.mountFor(name)
	if root == nil {
		return files.Info{}, files.ErrChanged
	}
	return root.Stat(relative)
}

func (m *rootMonitor) startWalk(walk *directoryWalk, name string) {
	if m.onDemand && name == "." {
		for _, mount := range m.mounts {
			if !mount.disabled.Load() {
				walk.add(mount.prefix, m.policy.MaxDirectories)
			}
		}
		return
	}
	walk.add(name, m.policy.MaxDirectories)
}

func (m *rootMonitor) invalidateMount(name string) bool {
	for _, mount := range m.mounts {
		if mount.prefix == name {
			mount.disabled.Store(true)
			for queued := range m.pending {
				if withinScope(name, queued) {
					delete(m.pending, queued)
				}
			}
			return true
		}
	}
	return false
}

func (m *rootMonitor) closeMounts() {
	if m.root != nil {
		m.root.Close()
	}
	for _, mount := range m.mounts {
		mount.root.Close()
	}
}
