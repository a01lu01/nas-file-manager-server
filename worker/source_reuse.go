package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path"
	"time"
)

// The current attempt must explicitly reference a prior, acknowledged
// local copy. No search by file name, path, length or global digest.
type reuseGrant struct {
	Check   string `json:"check_id"`
	Attempt string `json:"attempt_id"`
	SHA     string `json:"sha256"`
}

type sourceReceipt struct {
	Node     string
	Identity string
	Version  string
	SHA      string
}

func (w *workArea) previousSource(a activeCheck) (*os.File, cacheStamp) {
	miss := cacheStamp{}
	l, d := a.Task, a.Task.Dispatch
	if w.c.local != nil && !w.c.local.Reuse || w.c.CacheHours == 0 || !w.node.managed() || !l.encoding() || d == nil || d.Reuse == nil || !w.node.owns(d.NodeID) || !hexToken(d.SourceID, 64) {
		return nil, miss
	}
	grant := d.Reuse
	if !hexToken(grant.Check, 32) || !hexToken(grant.Attempt, 32) || !hexToken(grant.SHA, 64) || grant.Attempt == l.AttemptID {
		return nil, miss
	}
	// A cleanup in progress is a cache miss. Do not block another slot's renewal.
	if !w.owner().sweepMu.TryLock() {
		return nil, miss
	}
	defer w.owner().sweepMu.Unlock()
	old, err := w.root.OpenRoot(path.Join(grant.Check, grant.Attempt))
	if err != nil {
		return nil, miss
	}
	defer old.Close()
	info, err := old.Stat(".")
	if err != nil || !private(info, 0700) || !w.sameMountDevice(info) {
		return nil, miss
	}
	var receipt cacheReceipt
	found, err := readState(old, cacheReceiptName, &receipt)
	now := time.Now()
	if err != nil || !found || receipt.Check != grant.Check || receipt.Attempt != grant.Attempt || receipt.Instance != a.Instance ||
		receipt.AcceptedMS <= now.Add(-time.Duration(w.c.CacheHours)*time.Hour).UnixMilli() || receipt.AcceptedMS > now.UnixMilli() ||
		receipt.Source != (sourceReceipt{d.NodeID, d.SourceID, l.Source.Version, grant.SHA}) {
		return nil, miss
	}
	stamp, err := localStamp(old, "source.media")
	if err != nil || stamp != receipt.Files["source.media"] || stamp.Bytes != l.Source.Bytes || stamp.Device != w.mountDevice() {
		return nil, miss
	}
	f, err := openRegular(old, "source.media", os.O_RDONLY)
	if err != nil {
		return nil, miss
	}
	return f, stamp
}

// Copy into the new private attempt, never hard-link two jobs. Unlinking
// an expired old entry cannot affect the new task. Read back before use.
func (w *workArea) copySource(ctx context.Context, dir *os.Root, a activeCheck, buf []byte) (evidence, bool, error) {
	var empty evidence
	for _, path := range []string{"source.transfer.json", "source.part", "source.media"} {
		if _, err := dir.Lstat(path); !errors.Is(err, os.ErrNotExist) {
			return empty, false, nil
		}
	}
	in, stamp := w.previousSource(a)
	if in == nil {
		return empty, false, nil
	}
	defer in.Close()
	if len(buf) == 0 {
		return empty, false, fault("claim_invalid")
	}
	out, err := openRegular(dir, "source.part", os.O_CREATE|os.O_EXCL|os.O_RDWR)
	if err != nil {
		return empty, false, err
	}
	defer out.Close()
	// Remove only this call's staging file on a miss, before any checkpoint.
	staged := true
	defer func() {
		if staged {
			_ = dir.Remove("source.part")
		}
	}()
	stage(ctx, "source")
	sum := sha256.New()
	for done := int64(0); done < stamp.Bytes; {
		if err := context.Cause(ctx); err != nil {
			return empty, false, err
		}
		chunk := buf[:min(int64(len(buf)), stamp.Bytes-done)]
		free, err := w.free()
		if err != nil {
			return empty, false, err
		}
		if free-w.c.FreeReserve < int64(len(chunk)) {
			return empty, false, fault("work_disk_space")
		}
		if _, err := io.ReadFull(in, chunk); err != nil {
			return empty, false, nil
		}
		sum.Write(chunk)
		if _, err := out.Write(chunk); err != nil {
			return empty, false, err
		}
		done += int64(len(chunk))
		progress(ctx, done, stamp.Bytes)
	}
	info, err := in.Stat()
	if err != nil || info.Size() != stamp.Bytes || info.ModTime().UnixNano() != stamp.ModifiedNS ||
		hex.EncodeToString(sum.Sum(nil)) != a.Task.Dispatch.Reuse.SHA {
		return empty, false, nil
	}
	if err := out.Sync(); err != nil {
		return empty, false, err
	}
	if err := out.Close(); err != nil {
		return empty, false, err
	}
	state := inputState{a.Task.Source.Version, stamp.Bytes, a.Task.Dispatch.Reuse.SHA}
	digest, err := verifyDisk(ctx, dir, "source.part", state)
	if err != nil {
		return empty, false, err
	}
	if err := context.Cause(ctx); err != nil {
		return empty, false, err
	}
	if _, err := w.free(); err != nil {
		return empty, false, err
	}
	staged = false
	if err := writeState(dir, "source.transfer.json", state); err != nil {
		return empty, false, err
	}
	if err := dir.Rename("source.part", "source.media"); err != nil {
		return empty, false, err
	}
	traceFrom(ctx).update(func(row *activity) { row.Reused = stamp.Bytes })
	return evidence{state.Version, state.Bytes, state.SHA256, digest}, true, nil
}

func (w *workArea) sourceInput(ctx context.Context, api *apiClient, dir *os.Root, a activeCheck, buf []byte) (evidence, error) {
	l := a.Task
	if d := l.Dispatch; d != nil && d.Reuse != nil {
		if !hexToken(d.Reuse.SHA, 64) || !l.encoding() || !hexToken(d.SourceID, 64) {
			return evidence{}, fault("reuse_grant_invalid")
		}
		ev, ok, err := w.copySource(ctx, dir, a, buf)
		if err != nil || ok {
			return ev, err
		}
	}
	ev, err := w.transfer(ctx, api, dir, l, "source", l.Source, buf)
	if err == nil && l.Dispatch != nil && l.Dispatch.Reuse != nil && ev.DiskSHA256 != l.Dispatch.Reuse.SHA {
		return evidence{}, fault("source_changed")
	}
	return ev, err
}
