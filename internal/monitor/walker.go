package monitor

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"path"
	"syscall"
	"time"

	"github.com/a01lu01/nas-file-manager-server/internal/files"
)

type directoryWalk struct {
	queue   []string
	queued  map[string]bool
	current string
	file    files.File
	entries []fs.DirEntry
	visited map[string]string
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
}

func (w *directoryWalk) cancelScope(scope string) {
	if w.file != nil && withinScope(scope, w.current) {
		w.close()
		w.entries = nil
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
func openChecked(root *files.Root, name string) (files.File, string, error) {
	if err := root.Check(name); err != nil {
		return nil, "", err
	}
	file, err := root.FS.OpenFile(name, os.O_RDONLY|syscall.O_DIRECTORY|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return nil, "", err
	}
	info, err := file.Stat()
	if err != nil || !info.IsDir() {
		file.Close()
		if err != nil {
			return nil, "", err
		}
		return nil, "", files.ErrUnsupported
	}
	return file, files.Describe(info).Identity, nil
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
	if !w.active() {
		return
	}
	steps, span := m.registrationSteps, 5*time.Millisecond
	if m.pool != nil {
		select {
		case m.pool <- struct{}{}:
			defer func() { <-m.pool }()
		default:
			m.state.YieldReason = "other_roots"
			return
		}
		if m.interval() < 100*time.Millisecond {
			steps = 128
			span = 12 * time.Millisecond
		}
	}
	deadline := time.Now().Add(span)
	budget := 512
	for i := 0; i < steps && budget > 0 && w.active(); i++ {
		if ctx.Err() != nil || (i > 0 && (m.source.Metrics().Depth > 0 || time.Now().After(deadline))) {
			break
		}
		if len(m.seed) > 0 {
			m.restoreOne()
			continue
		}
		budget -= w.step(m, false, min(budget, 32))
	}
	if !w.active() {
		w.visited = nil
		w.queued = nil
		w.queue = nil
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
		file, identity, err := openChecked(root, relative)
		if err != nil {
			delete(w.queued, w.current)
			if m.invalidateMount(w.current) || !errors.Is(err, os.ErrNotExist) {
				m.directoryGap(err)
			}
			return 0
		}
		w.file = file
		if previous, exists := w.visited[identity]; exists {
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
		w.visited[identity] = w.current
		if !scan {
			m.state.Checked++
			m.addWatch(w.current, file, identity)
		}
	}
	if len(w.entries) == 0 {
		entries, err := w.file.ReadDir(32)
		w.entries = entries
		if err != nil && !errors.Is(err, io.EOF) {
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
	return count
}
