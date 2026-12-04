package main

import (
	"context"
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"sync"
	"time"
)

func (w *workArea) runManaged(ctx context.Context, api *apiClient) (runResult, error) {
	checkpoints := []string{"active.json"}
	if w.shared != nil {
		checkpoints = append(checkpoints, "active-2.json")
	}
	var workers sync.WaitGroup
	var reports sync.Mutex
	for _, checkpoint := range checkpoints {
		workers.Go(func() {
			client := *api
			for ctx.Err() == nil {
				result, err := w.runSlot(ctx, &client, checkpoint)
				delay := time.Duration(result.RetryAfter) * time.Second
				if err != nil {
					if ctx.Err() != nil {
						return
					}
					reports.Lock()
					_ = json.NewEncoder(os.Stderr).Encode(map[string]string{"status": "task_waiting", "code": codeOf(err)})
					reports.Unlock()
					delay = 5 * time.Second
				}
				if result.Status == "local_report_saved" {
					delay = max(delay, 30*time.Second)
				}
				if delay > 0 && pause(ctx, delay) != nil {
					return
				}
			}
		})
	}
	workers.Wait()
	return runResult{Status: "stopped"}, nil
}

func (w *workArea) claim(ctx context.Context, api *apiClient) (lease, time.Time, time.Duration, error) {
	if w.shared == nil {
		return api.claim(ctx, w.c.profileReferences()...)
	}
	w.shared.claimMu.Lock()
	defer w.shared.claimMu.Unlock()
	if wait := time.Until(w.shared.nextClaim); wait > 0 {
		return lease{}, time.Time{}, max(wait, time.Second), nil
	}
	task, deadline, wait, err := api.claim(ctx, w.c.profileReferences()...)
	if err == nil && task.Check.ID == "" {
		wait = max(wait, time.Second)
		w.shared.nextClaim = time.Now().Add(wait)
	}
	return task, deadline, wait, err
}

func (w *workArea) reserveSharedTask(task lease) (func(), error) {
	if w.shared == nil {
		return func() {}, nil
	}
	const overhead = 4 << 20
	output := task.Candidate.Bytes
	if task.encoding() {
		output = task.Source.Bytes
	}
	if task.Source.Bytes > w.c.Quota-overhead || output > w.c.Quota-overhead-task.Source.Bytes {
		return nil, fault("workspace_quota")
	}
	name := filepath.Join(task.Check.ID, task.AttemptID)
	ceiling := task.Source.Bytes + output + overhead
	s := w.shared
	s.spaceMu.Lock()
	defer s.spaceMu.Unlock()
	used, err := w.used()
	if err != nil {
		return nil, err
	}
	var pending int64
	for dir, promised := range s.reserved {
		actual, err := w.taskBytes(dir)
		if err != nil {
			return nil, err
		}
		pending += max(promised-actual, 0)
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
