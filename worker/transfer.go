package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"hash"
	"io"
	"os"
	"time"
)

const checkpointBytes = 64 << 20

type inputState struct {
	Version string `json:"version"`
	Bytes   int64  `json:"bytes"`
	SHA256  string `json:"sha256"`
}

type evidence struct {
	Version        string `json:"version"`
	Bytes          int64  `json:"bytes"`
	TransferSHA256 string `json:"transfer_sha256"`
	DiskSHA256     string `json:"disk_sha256"`
}

func readInputState(dir *os.Root, name string, input inputDescriptor) (inputState, error) {
	p := inputState{Version: input.Version, SHA256: hex.EncodeToString(sha256.New().Sum(nil))}
	if _, err := readState(dir, name+".transfer.json", &p); err != nil {
		return p, err
	}
	if p.Version != input.Version || p.Bytes < 0 || p.Bytes > input.Bytes || !hexToken(p.SHA256, 64) {
		return p, fault("checkpoint_invalid")
	}
	return p, nil
}

type interruptibleReader struct {
	context.Context
	io.Reader
}

func (r interruptibleReader) Read(b []byte) (int, error) {
	if cause := context.Cause(r.Context); cause != nil {
		return 0, cause
	}
	return r.Reader.Read(b)
}

func prefixHash(ctx context.Context, f *os.File, state inputState) (hash.Hash, error) {
	digest := sha256.New()
	limited := io.LimitReader(f, state.Bytes)
	bytes, err := io.CopyBuffer(digest, interruptibleReader{ctx, limited}, make([]byte, 256<<10))
	if err != nil {
		return nil, err
	}
	if bytes != state.Bytes || hex.EncodeToString(digest.Sum(nil)) != state.SHA256 {
		return nil, fault("local_digest_mismatch")
	}
	return digest, nil
}

func verifyDisk(ctx context.Context, dir *os.Root, name string, state inputState) (string, error) {
	f, err := openRegular(dir, name, os.O_RDONLY)
	if err != nil {
		return "", err
	}
	defer f.Close()
	before, err := f.Stat()
	if err != nil || before.Size() != state.Bytes {
		return "", fault("local_size_mismatch")
	}
	sum, err := prefixHash(ctx, f, state)
	if err != nil {
		return "", err
	}
	after, err := f.Stat()
	if err != nil || after.Size() != before.Size() || !after.ModTime().Equal(before.ModTime()) {
		return "", fault("local_file_changed")
	}
	return hex.EncodeToString(sum.Sum(nil)), nil
}

func pause(ctx context.Context, delay time.Duration) error {
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-timer.C:
		return context.Cause(ctx)
	case <-ctx.Done():
		return context.Cause(ctx)
	}
}

func (c *apiClient) fetchChunk(ctx context.Context, task lease, name string, input inputDescriptor, offset int64, chunk []byte) error {
	for attempt := 1; ; attempt++ {
		err := c.rangeInto(ctx, task, name, input, offset, chunk)
		if err == nil || !canRetry(err) || attempt == 3 {
			return err
		}
		wait := time.Duration(attempt) * time.Second
		var server *apiFault
		if errors.As(err, &server) {
			wait = max(wait, server.retry)
		}
		if err := pause(ctx, wait); err != nil {
			return err
		}
	}
}

func (w *workArea) transfer(ctx context.Context, api *apiClient, dir *os.Root, task lease, name string, input inputDescriptor, buffer []byte) (evidence, error) {
	stage(ctx, "wait_transfer")
	release, slotErr := w.transferSlot(ctx)
	if slotErr != nil {
		return evidence{}, slotErr
	}
	defer release()
	stage(ctx, name)
	state, err := readInputState(dir, name, input)
	if err != nil {
		return evidence{}, err
	}
	progress(ctx, state.Bytes, input.Bytes)
	complete, partial := name+".media", name+".part"
	if _, err := dir.Lstat(complete); err == nil {
		if state.Bytes != input.Bytes {
			return evidence{}, fault("checkpoint_invalid")
		}
		sum, err := verifyDisk(ctx, dir, complete, state)
		return evidence{input.Version, state.Bytes, state.SHA256, sum}, err
	} else if !errors.Is(err, os.ErrNotExist) {
		return evidence{}, err
	}
	f, err := openRegular(dir, partial, os.O_RDWR|os.O_CREATE)
	if err != nil {
		return evidence{}, err
	}
	defer f.Close()
	digest, err := prefixHash(ctx, f, state)
	if err != nil {
		return evidence{}, err
	}
	// Any tail beyond the durable checkpoint belongs to an interrupted write.
	if err := f.Truncate(state.Bytes); err != nil {
		return evidence{}, err
	}
	checkpoint := state.Bytes
	for state.Bytes < input.Bytes {
		chunk := buffer[:min(int64(len(buffer)), input.Bytes-state.Bytes)]
		free, err := w.free()
		if err != nil {
			return evidence{}, err
		}
		if free < w.c.FreeReserve+int64(len(chunk)) {
			return evidence{}, fault("work_disk_space")
		}
		started := time.Now()
		if err := api.fetchChunk(ctx, task, name, input, state.Bytes, chunk); err != nil {
			return evidence{}, err
		}
		if _, err := f.WriteAt(chunk, state.Bytes); err != nil {
			return evidence{}, err
		}
		digest.Write(chunk)
		state.Bytes += int64(len(chunk))
		progress(ctx, state.Bytes, input.Bytes)
		if state.Bytes == input.Bytes || state.Bytes-checkpoint >= checkpointBytes {
			if err := f.Sync(); err != nil {
				return evidence{}, err
			}
			state.SHA256 = hex.EncodeToString(digest.Sum(nil))
			if err := writeState(dir, name+".transfer.json", state); err != nil {
				return evidence{}, err
			}
			checkpoint = state.Bytes
		}
		interval := time.Second * time.Duration(len(chunk)) / time.Duration(w.c.Rate)
		if err := pause(ctx, max(0, interval-time.Since(started))); err != nil {
			return evidence{}, err
		}
	}
	if err := f.Close(); err != nil {
		return evidence{}, err
	}
	sum, err := verifyDisk(ctx, dir, partial, state)
	if err != nil {
		return evidence{}, err
	}
	if _, err := w.free(); err != nil {
		return evidence{}, err
	}
	if cause := context.Cause(ctx); cause != nil {
		return evidence{}, cause
	}
	if err := dir.Rename(partial, complete); err != nil {
		return evidence{}, err
	}
	return evidence{input.Version, state.Bytes, state.SHA256, sum}, nil
}
