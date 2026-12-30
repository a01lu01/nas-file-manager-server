package monitor

import (
	"context"
	"errors"
	"io"
	"os"
	"path"
	"sync"
	"time"

	"github.com/a01lu01/nas-file-manager-server/internal/config"
	"github.com/a01lu01/nas-file-manager-server/internal/files"
	"github.com/a01lu01/nas-file-manager-server/internal/store"
)

type historyWalk struct {
	mu                                  sync.Mutex
	dir, token, current                 string
	queue                               []string
	file                                files.File
	checked, inserted, skipped, folders int
	output, term                        int
}
type HistoryProgress struct {
	ExcludedOutput int    `json:"excluded_output"`
	ExcludedTerm   int    `json:"excluded_term"`
	Next           string `json:"next"`
	Checked        int    `json:"checked"`
	Added          int    `json:"added"`
	Skipped        int    `json:"skipped"`
}

func (w *historyWalk) release() {
	if w.file != nil {
		w.file.Close()
		w.file = nil
	}
}
func (w *historyWalk) close() {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.release()
	w.queue = nil
	w.token = ""
}

// Only a user-selected directory is visited. A single cursor per root bounds
// descriptors. Restarting a lost cursor is safe because inserts are idempotent.
func (c *Controller) DiscoverHistory(ctx context.Context, scope store.MediaAssessmentScope, dir, token string, stop bool) (HistoryProgress, error) {
	var result HistoryProgress
	m := c.roots[scope.RootID]
	if m == nil || !observablePath(dir) || !config.InsideMedia(scope.Rule.Directory, dir) || scope.ForPath(dir).NoHistory {
		return result, store.ErrConflict
	}
	w := &m.discovery
	w.mu.Lock()
	defer w.mu.Unlock()
	if token == "" && !stop {
		w.release()
		w.queue = []string{dir}
		w.dir = dir
		w.output, w.term = 0, 0
		w.checked, w.inserted, w.skipped, w.folders = 0, 0, 0, 0
	} else if w.token == "" || token != w.token || dir != w.dir {
		return result, store.ErrConflict
	}
	w.token = ""
	if stop {
		w.release()
		w.queue = nil
		return result, nil
	}
	success := false
	defer func() {
		if !success {
			w.release()
			w.queue = nil
		}
	}()
	var items []store.MonitorCandidate
	until := time.Now().Add(150 * time.Millisecond)
	for steps := 0; steps < 16 && len(items) < 64 && time.Now().Before(until); steps++ {
		if ctx.Err() != nil {
			return result, ctx.Err()
		}
		if w.file == nil {
			if len(w.queue) == 0 {
				break
			}
			w.current = w.queue[0]
			w.queue = w.queue[1:]
			w.folders++
			if w.folders > m.policy.MaxDirectories {
				return result, store.ErrQueueFull
			}
			root, relative := m.mountFor(w.current)
			if root == nil {
				return result, files.ErrChanged
			}
			file, err := openDirectory(root, relative)
			if err != nil {
				w.skipped++
				continue
			}
			w.file = file
		}
		entries, err := w.file.ReadDir(32)
		for _, entry := range entries {
			w.checked++
			name := path.Join(w.current, entry.Name())
			if !observablePath(name) || entry.Type()&os.ModeSymlink != 0 || temporaryName(name) {
				continue
			}
			part := scope.ForPath(name)
			if part.NoHistory {
				continue
			}
			if entry.IsDir() {
				if len(w.queue) >= m.policy.MaxDirectories {
					return result, store.ErrQueueFull
				}
				w.queue = append(w.queue, name)
				continue
			}
			if reason := part.Rule.NameExclusion(name); !part.Rule.IncludesPath(name) || reason != "" {
				switch reason {
				case "output":
					w.output++
					w.skipped++
				case "term":
					w.term++
					w.skipped++
				}
				continue
			}
			info, e := m.stat(name)
			now := time.Now()
			if e != nil || info.Directory || info.Size < 1 || info.ModifiedMS > now.Add(-time.Duration(m.policy.QuietSeconds)*time.Second).UnixMilli() {
				w.skipped++
				continue
			}
			items = append(items, store.MonitorCandidate{ID: CandidateID(scope.RootID, scope.RootRevision, info.Identity), RootID: scope.RootID, Revision: scope.RootRevision, Path: name, Identity: info.Identity, Version: info.Version, SizeBytes: info.Size, ModifiedMS: info.ModifiedMS, ObservedMS: now.UnixMilli(), State: "awaiting_verification", Signal: "history_selected", ErrorCode: "completion_unknown"})
		}
		if err != nil || len(entries) == 0 {
			if err != nil && !errors.Is(err, io.EOF) {
				w.skipped++
			}
			w.release()
		}
	}
	n, outputs, err := m.store.AddHistoryMetadata(ctx, scope.RootID, items, m.policy.MaxCandidates)
	if err != nil {
		return result, err
	}
	w.output += outputs
	w.skipped += outputs
	w.inserted += n
	if len(w.queue) > 0 || w.file != nil {
		w.token = store.ID()
	}
	success = true
	return HistoryProgress{Next: w.token, Checked: w.checked, Added: w.inserted, Skipped: w.skipped, ExcludedOutput: w.output, ExcludedTerm: w.term}, nil
}
