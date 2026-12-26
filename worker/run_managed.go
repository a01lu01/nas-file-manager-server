package main

import (
	"context"
	"encoding/json"
	"io/fs"
	"os"
	"path"
	"sync"
	"time"
)

func (w *workArea) runManaged(ctx context.Context, api *apiClient) (runResult, error) {
	checkpoints := []string{"active.json"}
	if w.capacity() == 2 || w.policy != nil && w.shared != nil {
		checkpoints = append(checkpoints, "active-2.json")
	}
	if len(checkpoints) == 1 {
		if _, err := w.currentArea().root.Lstat("active-2.json"); err == nil {
			return runResult{}, fault("slot_recovery_required")
		} else if !os.IsNotExist(err) {
			return runResult{}, err
		}
	}
	var workers sync.WaitGroup
	var reports sync.Mutex
	for _, checkpoint := range checkpoints {
		workers.Go(func() {
			client := *api
			waiting := false
			for ctx.Err() == nil {
				result, err := w.observedSlot(ctx, &client, checkpoint)
				delay := time.Duration(result.RetryAfter) * time.Second
				if err != nil {
					if ctx.Err() != nil {
						return
					}
					reports.Lock()
					event := map[string]string{"status": "task_waiting", "code": codeOf(err)}
					if result.TaskNumber != "" {
						event["task_number"] = string(result.TaskNumber)
					}
					_ = json.NewEncoder(os.Stderr).Encode(event)
					waiting = true
					reports.Unlock()
					delay = 5 * time.Second
				} else if waiting && (result.Status == "no_task" || result.Status == "report_recorded") {
					reports.Lock()
					_ = json.NewEncoder(os.Stderr).Encode(map[string]string{"status": "poll_resumed"})
					reports.Unlock()
					waiting = false
				}
				if result.Status == "local_report_saved" {
					delay = max(delay, 30*time.Second)
				}
				if delay > 0 {
					var wake <-chan struct{}
					if w.node != nil {
						wake = w.node.wake
					}
					select {
					case <-ctx.Done():
						return
					case <-time.After(delay):
					case <-wake:
					}
				}
			}
		})
	}
	workers.Wait()
	return runResult{Status: "stopped"}, nil
}

const taskOverhead = 4 << 20

// Account for the part of another slot's reservation not on disk yet.
// Callers holding a shared scheduler must hold spaceMu.
func (w *workArea) pendingSpace() (int64, error) {
	var pending int64
	for dir, promised := range w.shared.reserved {
		actual, err := w.taskBytes(dir)
		if err != nil {
			return 0, err
		}
		pending += max(promised-actual, 0)
	}
	return pending, nil
}

func (w *workArea) workBudget(used int64) (int64, error) {
	var pending int64
	if w.shared != nil {
		w.shared.spaceMu.Lock()
		defer w.shared.spaceMu.Unlock()
		var err error
		pending, err = w.pendingSpace()
		if err != nil {
			return 0, err
		}
	}
	free, err := w.free()
	if err != nil {
		return 0, err
	}
	left := min(w.c.Quota-used, free-w.c.FreeReserve)
	return max(0, left-pending-taskOverhead), nil
}

func (w *workArea) claim(ctx context.Context, api *apiClient, budget int64) (lease, time.Time, time.Duration, error) {
	if w.shared == nil {
		return w.requestLease(ctx, api, budget)
	}
	w.shared.claimMu.Lock()
	defer w.shared.claimMu.Unlock()
	if wait := time.Until(w.shared.nextClaim); wait > 0 {
		return lease{}, time.Time{}, max(wait, time.Second), nil
	}
	task, deadline, wait, err := w.requestLease(ctx, api, budget)
	if err == nil && task.Check.ID == "" {
		wait = max(wait, time.Second)
		w.shared.nextClaim = time.Now().Add(wait)
	}
	return task, deadline, wait, err
}

func (w *workArea) reserveTask(task lease, used int64) (func(), error) {
	const overhead = taskOverhead
	output := task.Candidate.Bytes
	if task.encoding() {
		output = task.Source.Bytes
	}
	if task.Source.Bytes > w.c.Quota-overhead || output > w.c.Quota-overhead-task.Source.Bytes {
		return nil, fault("workspace_quota")
	}
	name := path.Join(task.Check.ID, task.AttemptID)
	return w.reserveSpace(name, task.Source.Bytes+output+overhead, used)
}

func (w *workArea) reserveSpace(name string, ceiling, used int64) (func(), error) {
	s := w.shared
	if s == nil {
		actual, err := w.taskBytes(name)
		if err != nil {
			return nil, err
		}
		if err := w.reserve(max(ceiling-actual, 1), used); err != nil {
			return nil, err
		}
		return func() {}, nil
	}
	s.spaceMu.Lock()
	defer s.spaceMu.Unlock()
	used, err := w.used()
	if err != nil {
		return nil, err
	}
	pending, err := w.pendingSpace()
	if err != nil {
		return nil, err
	}
	actual, err := w.taskBytes(name)
	if err != nil {
		return nil, err
	}
	if err := w.reserve(max(ceiling-actual, 1)+pending, used); err != nil {
		return nil, err
	}
	s.reserved[name] = ceiling
	return func() {
		s.spaceMu.Lock()
		delete(s.reserved, name)
		s.spaceMu.Unlock()
	}, nil
}

func (w *workArea) taskBytes(name string) (int64, error) {
	var bytes int64
	err := fs.WalkDir(w.root.FS(), name, func(_ string, entry fs.DirEntry, err error) error {
		if os.IsNotExist(err) {
			return nil
		}
		if err != nil {
			return err
		}
		info, err := entry.Info()
		switch {
		case os.IsNotExist(err):
			return nil
		case err != nil:
			return err
		case info.Mode().IsRegular():
			bytes += info.Size()
		}
		return nil
	})
	return bytes, err
}
