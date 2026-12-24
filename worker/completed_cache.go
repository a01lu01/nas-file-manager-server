package main

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path"
	"strings"
	"time"
)

const cacheReceiptName = "cache-receipt.json"

// Only disposable local working copies receive a receipt. A report.json by
// itself also exists before submission and is never authority for removal.
type cacheReceipt struct {
	Source                   sourceReceipt
	Instance, Check, Attempt string
	AcceptedMS               int64
	Files                    map[string]cacheStamp
}

type cacheStamp struct {
	Device, Inode     uint64
	Bytes, ModifiedNS int64
}

func localStamp(dir *os.Root, name string) (cacheStamp, error) {
	f, err := openRegular(dir, name, os.O_RDONLY)
	if err != nil {
		return cacheStamp{}, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return cacheStamp{}, err
	}
	return fileStamp(f, info)
}

func (w *workArea) recordCacheReceipt(active activeCheck, report checkReport) error {
	if w.c.CacheHours == 0 && w.c.local == nil {
		return nil
	}
	dir, err := w.attempt(active.Task)
	if err != nil {
		return err
	}
	defer dir.Close()
	receipt := cacheReceipt{Instance: active.Instance, Check: report.CheckID, Attempt: report.AttemptID, AcceptedMS: time.Now().UnixMilli(), Files: map[string]cacheStamp{}}
	items := map[string]reportInput{"source.media": reportMediaInput(report.Source)}
	switch {
	case report.Assessment != nil:
		items["source.media"] = report.Assessment.Source
	case active.Task.encoding():
		items["candidate.mp4"] = reportMediaInput(report.Candidate)
	default:
		items["candidate.media"] = reportMediaInput(report.Candidate)
	}
	for name, ev := range items {
		stamp, err := localStamp(dir, name)
		if err != nil || stamp.Device != w.mountDevice() || stamp.Bytes != ev.SizeBytes || ev.SizeBytes <= 0 ||
			!hexToken(ev.DiskSHA, 64) || ev.DiskSHA != ev.TransferSHA {
			// Never turn a missing or ambiguous local cache into an acknowledged one.
			return nil
		}
		receipt.Files[name] = stamp
	}
	if d := active.Task.Dispatch; d != nil && hexToken(d.SourceID, 64) && w.node.owns(d.NodeID) && items["source.media"].Version == active.Task.Source.Version {
		receipt.Source = sourceReceipt{d.NodeID, d.SourceID, active.Task.Source.Version, items["source.media"].DiskSHA}
	}
	return writeState(dir, cacheReceiptName, receipt)
}

func (w *workArea) sweepCache(ctx context.Context, instance string, now time.Time) error {
	if w.c.local != nil && !w.c.local.AutoClean || w.c.CacheHours == 0 || !w.owner().sweepMu.TryLock() {
		return nil
	}
	defer w.owner().sweepMu.Unlock()
	if now.Before(w.owner().nextSweep) {
		return nil
	}
	if _, err := w.free(); err != nil {
		return err
	}
	busy := map[string]bool{}
	for _, checkpoint := range []string{"active.json", "active-2.json"} {
		var current activeCheck
		found, err := readState(w.root, checkpoint, &current)
		if err != nil {
			return nil
		} // Unknown ownership protects the entire cache.
		if found {
			busy[path.Join(current.Task.Check.ID, current.Task.AttemptID)] = true
		}
	}
	cutoff := now.Add(-time.Duration(w.c.CacheHours) * time.Hour).UnixMilli()
	w.owner().nextSweep = now.Add(5 * time.Minute)
	return w.walkReceipts(ctx, instance, busy, cutoff, true, &cacheSummary{})
}

type cacheSummary struct {
	Files int   `json:"files"`
	Bytes int64 `json:"bytes"`
}

func (w *workArea) walkReceipts(ctx context.Context, instance string, busy map[string]bool, cutoff int64, remove bool, total *cacheSummary) error {
	return fs.WalkDir(w.root.FS(), ".", func(name string, e fs.DirEntry, err error) error {
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if name == "." || !e.IsDir() {
			return nil
		}
		if !hexToken(e.Name(), 32) {
			return fs.SkipDir
		}
		info, err := e.Info()
		if err != nil || !private(info, 0700) || !w.sameMountDevice(info) {
			return fs.SkipDir
		}
		check, attempt, nested := strings.Cut(name, "/")
		if !nested {
			return nil
		}
		if !busy[name] {
			if err := w.reapAttempt(instance, check, attempt, cutoff, remove, total); err != nil {
				return err
			}
		}
		return fs.SkipDir
	})
}

func (w *workArea) reapAttempt(instance, check, attempt string, cutoff int64, remove bool, total *cacheSummary) error {
	dir, err := w.root.OpenRoot(path.Join(check, attempt))
	if err != nil {
		return err
	}
	defer dir.Close()
	var receipt cacheReceipt
	found, err := readState(dir, cacheReceiptName, &receipt)
	if err != nil || !found || receipt.Instance != instance || receipt.Check != check || receipt.Attempt != attempt ||
		receipt.AcceptedMS <= 0 || receipt.AcceptedMS > cutoff || len(receipt.Files) == 0 {
		return nil
	}
	var names []string
	for name, prior := range receipt.Files {
		switch name {
		case "source.media", "candidate.media", "candidate.mp4":
		default:
			return nil
		}
		current, err := localStamp(dir, name)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil || prior != current || prior.Device != w.mountDevice() {
			return nil
		}
		names = append(names, name)
	}
	for _, name := range names {
		total.Files++
		total.Bytes += receipt.Files[name].Bytes
	}
	if !remove {
		return nil
	}
	// Metadata and reports stay available for diagnosis. Only allowlisted,
	// unchanged files in this private, locked attempt are eligible.
	for _, name := range names {
		if err := dir.Remove(name); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
	}
	return dir.Remove(cacheReceiptName)
}
