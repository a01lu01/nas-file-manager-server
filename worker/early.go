package main

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"os"
	"time"
)

// Only inspect a complete, unfragmented ISO BMFF index. Never search arbitrary
// payload for atom names. All offsets are derived from validated box lengths.
func completeIndex(head, tail []byte, size int64) bool {
	var movie, data bool
	for pos, boxes := int64(0), 0; pos < size; boxes++ {
		if boxes >= 64 {
			return false
		}
		var part []byte
		switch {
		case pos < int64(len(head)):
			part = head[pos:]
		case pos >= size-int64(len(tail)):
			part = tail[pos-(size-int64(len(tail))):]
		default:
			return false
		}
		if len(part) < 8 {
			return false
		}
		n := int64(binary.BigEndian.Uint32(part))
		header := int64(8)
		if n == 1 {
			if len(part) < 16 {
				return false
			}
			n = int64(binary.BigEndian.Uint64(part[8:]))
			header = 16
		}
		if n == 0 {
			n = size - pos
		}
		if n < header || n > size-pos {
			return false
		}
		switch string(part[4:8]) {
		case "moov":
			if movie || n > int64(len(part)) || bytes.Contains(part[:n], []byte("mvex")) {
				return false
			}
			movie = true
		case "mdat":
			data = true
		case "ftyp", "wide", "free", "skip":
		default:
			return false
		}
		pos += n
	}
	return movie && data
}

type probeStats struct {
	requests int
	bytes    int64
	fallback string
}

func (w *workArea) earlyAssessment(ctx context.Context, api *apiClient, active activeCheck, dir *os.Root, stats *probeStats) (*assessmentResult, error) {
	task := active.Task
	if task.Check.Assessment == nil || !task.Check.Assessment.Early || task.Source.Bytes <= 4<<20 {
		return nil, nil
	}
	if task.Dispatch != nil && task.Dispatch.Reuse != nil {
		return nil, nil
	}
	for _, name := range []string{"source.media", "source.part", "source.transfer.json"} {
		if _, err := dir.Lstat(name); !errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
	}
	probe, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	window := min(2<<20, 4*min(w.c.RangeBytes, task.RangeLimit))
	if window < 4096 {
		return nil, nil
	}
	head, tail := make([]byte, window), make([]byte, window)
	stats.fallback = "range"
	for i, part := range [][]byte{head, tail} {
		if i == 1 && completeIndex(head, nil, task.Source.Bytes) {
			tail = nil
			break
		}
		offset := int64(i) * (task.Source.Bytes - int64(window))
		for len(part) > 0 {
			piece := part[:min(len(part), w.c.RangeBytes, task.RangeLimit)]
			stats.requests++
			if err := api.rangeInto(probe, task, "source", task.Source, offset, piece); err != nil {
				if ctx.Err() != nil {
					return nil, context.Cause(ctx)
				}
				switch codeOf(err) {
				case "source_changed", "permission_denied", "media_check_lease_lost", "not_found", "auth_failed":
					return nil, err
				}
				if probe.Err() != nil {
					stats.fallback = "timeout"
				}
				return nil, nil
			}
			offset += int64(len(piece))
			stats.bytes += int64(len(piece))
			part = part[len(piece):]
		}
	}
	stats.fallback = "metadata"
	if !completeIndex(head, tail, task.Source.Bytes) {
		return nil, nil
	}
	// A private sparse file makes ffprobe use the original offsets. Never
	// expose this temporary view as source.media or in a reuse receipt.
	const name = "assessment.partial"
	f, err := openRegular(dir, name, os.O_CREATE|os.O_EXCL|os.O_RDWR)
	if err != nil {
		return nil, nil
	}
	defer dir.Remove(name)
	defer f.Close()
	if f.Truncate(task.Source.Bytes) != nil {
		return nil, nil
	}
	if _, err = f.WriteAt(head, 0); err != nil {
		return nil, nil
	}
	if len(tail) > 0 {
		if _, err = f.WriteAt(tail, task.Source.Bytes-int64(len(tail))); err != nil {
			return nil, nil
		}
	}
	profile, err := w.assignedProfile(task)
	if err != nil || profile.profileReference != task.Check.Profile {
		return nil, nil
	}
	tools, release, err := w.cpuTools(probe)
	if err != nil {
		return nil, nil
	}
	defer release()
	info, err := tools.probe(probe, dir.Name(), name, task.Source.MediaType)
	if err != nil || probe.Err() != nil {
		return nil, context.Cause(ctx)
	}
	result := assessProbe(evidence{Version: task.Source.Version, Bytes: task.Source.Bytes}, info, profile.Settings, *task.Check.Assessment, "")
	if result.Outcome != "skip" {
		stats.fallback = "full"
		return nil, nil
	}
	result.Partial = true
	stats.fallback = ""
	return &result, nil
}
