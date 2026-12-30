package monitor

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"path"
	"time"

	"github.com/a01lu01/nas-file-manager-server/internal/files"
)

type directoryWalk struct {
	queue     []string
	queued    map[string]bool
	current   string
	file      files.File
	entries   []fs.DirEntry
	hints     []dirEntryHint
	buf       []byte
	eof       bool
	visited   map[string]string
	readCalls int64
}

func (w *directoryWalk) add(name string, maximum int) bool {
	if !w.active() {
		w.visited = map[string]string{}
	}
	if w.queued == nil {
		w.queued = map[string]bool{}
	}
	if w.queued[name] {
		return true
	}
	if len(w.queued) >= maximum {
		return false
	}
	w.queue = append(w.queue, name)
	w.queued[name] = true
	return true
}

func (w *directoryWalk) active() bool { return w.file != nil || len(w.queue) > 0 }
func (w *directoryWalk) close() {
	if w.file != nil {
		w.file.Close()
		w.file = nil
	}
	w.eof = false
	w.hints = nil
	w.entries = nil
}

func (w *directoryWalk) cancelScope(scope string) {
	if w.file != nil && withinScope(scope, w.current) {
		w.close()
		delete(w.queued, w.current)
	}
	remaining := w.queue[:0]
	for _, name := range w.queue {
		if withinScope(scope, name) {
			delete(w.queued, name)
		} else {
			remaining = append(remaining, name)
		}
	}
	w.queue = remaining
	for identity, name := range w.visited {
		if withinScope(scope, name) {
			delete(w.visited, identity)
		}
	}
}

func openDirectory(root *files.Root, name string) (files.File, error) {
	f, _, err := openChecked(root, name)
	return f, err
}

func openChecked(root *files.Root, name string) (files.File, files.Info, error) {
	return root.OpenDirectoryNoFollow(name)
}

func (m *rootMonitor) directoryGap(err error) {
	if errors.Is(err, os.ErrPermission) {
		m.gap("watch_denied", false)
		return
	}
	m.gap("directory_unavailable", false)
}

// Bound directory opens, entries and time separately. Empty directories consume
// a step too. Do not use the reconciliation budget or enqueue existing files.
func (m *rootMonitor) registerBatch(ctx context.Context) {
	w := &m.registration
	if !w.active() && len(m.seed) == 0 {
		return
	}
	steps, span := m.registrationSteps, 5*time.Millisecond
	stepCap := 32
	if m.pool != nil {
		select {
		case m.pool <- struct{}{}:
			defer func() { <-m.pool }()
		default:
			m.state.YieldReason = "other_roots"
			return
		}
		if m.interval() < 100*time.Millisecond {
			steps = 256
			span = 35 * time.Millisecond
			stepCap = 256
		}
	} else if m.source.Metrics().Depth == 0 && (m.pressure == nil || m.pressure.Load() == 0) {
		stepCap = 256
	}
	if m.source.Metrics().Depth > 0 || (m.pressure != nil && m.pressure.Load() > 0) {
		stepCap = 32
	}
	deadline := time.Now().Add(span)
	budget := 4096
	for i := 0; i < steps && budget > 0 && (w.active() || len(m.seed) > 0); i++ {
		if ctx.Err() != nil || (i > 0 && (m.source.Metrics().Depth > 0 || time.Now().After(deadline))) {
			break
		}
		if len(m.seed) > 0 {
			m.restoreOne()
			continue
		}
		budget -= w.step(m, false, min(budget, stepCap))
	}
	if !w.active() && len(m.seed) == 0 {
		w.visited = nil
		w.queued = nil
		w.queue = nil
		w.buf = nil
		m.seedVerified = nil
	}
}

func (w *directoryWalk) step(m *rootMonitor, scan bool, budget int) int {
	if w.file == nil {
		if len(w.queue) == 0 {
			return 0
		}
		w.current = w.queue[0]
		w.queue = w.queue[1:]
		root, relative := m.mountFor(w.current)
		if root == nil {
			delete(w.queued, w.current)
			return 0
		}
		file, info, err := openChecked(root, relative)
		if err != nil {
			delete(w.queued, w.current)
			if m.invalidateMount(w.current) || !errors.Is(err, os.ErrNotExist) {
				m.directoryGap(err)
			}
			return 0
		}
		w.file = file
		w.eof = false
		if previous, exists := w.visited[info.Identity]; exists {
			w.close()
			delete(w.queued, w.current)
			if previous != w.current {
				m.gap("directory_alias", false)
			}
			return 0
		}
		if len(w.visited) >= m.policy.MaxDirectories {
			w.close()
			delete(w.queued, w.current)
			m.gap("watch_limit", false)
			return 0
		}
		w.visited[info.Identity] = w.current
		if !scan {
			m.state.Checked++
			m.addWatch(w.current, file, info.Identity, info.ModTimeNS)
		}
	}

	root, relative := m.mountFor(w.current)
	if !scan && root != nil && !root.Remote {
		if w.stepHints(m, root, relative, budget) {
			return w.lastHintConsumed(budget)
		}
	}

	if len(w.entries) == 0 {
		if w.eof {
			w.close()
			delete(w.queued, w.current)
			return 0
		}
		w.readCalls++
		entries, err := w.file.ReadDir(256)
		w.entries = entries
		if errors.Is(err, io.EOF) {
			w.eof = true
		} else if err != nil {
			m.directoryGap(err)
		}
		if len(entries) == 0 {
			w.close()
			delete(w.queued, w.current)
			return 0
		}
	}
	count := len(w.entries)
	if count > budget {
		count = budget
	}
	for _, entry := range w.entries[:count] {
		name := path.Join(w.current, entry.Name())
		if !observablePath(name) {
			continue
		}
		if entry.Type()&os.ModeSymlink != 0 {
			continue
		}
		if entry.IsDir() {
			if !scan && m.seedVerified[name] {
				continue
			}
			if !scan && len(w.visited)+len(w.queue) >= m.policy.MaxDirectories {
				m.gap("watch_limit", false)
				continue
			}
			if !w.add(name, m.policy.MaxDirectories) {
				m.gap("watch_queue_limit", false)
			}
		} else if scan {
			m.enqueue(name, moveEvent, true)
		}
	}
	w.entries = w.entries[count:]
	if len(w.entries) == 0 && w.eof {
		w.close()
		delete(w.queued, w.current)
	}
	return count
}

func (w *directoryWalk) stepHints(m *rootMonitor, root *files.Root, relative string, budget int) bool {
	if len(w.hints) == 0 {
		if w.eof {
			w.close()
			delete(w.queued, w.current)
			return true
		}
		if w.buf == nil {
			w.buf = make([]byte, getdentsBufferSize)
		}
		for syscalls := 0; syscalls < budget; syscalls++ {
			hints, handled, err := readDirectoryHints(w.file, w.buf)
			if !handled {
				return false
			}
			w.readCalls++
			if errors.Is(err, io.EOF) {
				w.eof = true
				w.close()
				delete(w.queued, w.current)
				return true
			}
			if err != nil {
				m.directoryGap(err)
				w.close()
				delete(w.queued, w.current)
				return true
			}
			if len(hints) > 0 {
				w.hints = hints
				break
			}
		}
	}
	count := min(len(w.hints), budget)
	for _, hint := range w.hints[:count] {
		name := path.Join(w.current, hint.name)
		if !observablePath(name) {
			continue
		}
		if hint.unknown {
			relChild := path.Join(relative, hint.name)
			if relative == "." {
				relChild = hint.name
			}
			info, err := root.FS.Lstat(relChild)
			if err != nil || info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
				continue
			}
		} else if !hint.isDir {
			continue
		}
		if m.seedVerified[name] {
			continue
		}
		if len(w.visited)+len(w.queue) >= m.policy.MaxDirectories {
			m.gap("watch_limit", false)
			continue
		}
		if !w.add(name, m.policy.MaxDirectories) {
			m.gap("watch_queue_limit", false)
		}
	}
	w.hints = w.hints[count:]
	return true
}

func (w *directoryWalk) lastHintConsumed(budget int) int {
	// Progress accounting: at least 1 unit so empty or file-only directories yield cleanly.
	if budget < 1 {
		return 0
	}
	return 1
}
