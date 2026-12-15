package server

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"strconv"
	"sync"
	"time"

	"github.com/a01lu01/nas-file-manager-server/internal/config"
	"github.com/a01lu01/nas-file-manager-server/internal/files"
	"github.com/a01lu01/nas-file-manager-server/internal/store"
)

type outputReader struct {
	files.File
	once    sync.Once
	onClose func()
}

func (f *outputReader) Close() error {
	var err error
	f.once.Do(func() { err = f.File.Close(); f.onClose() })
	return err
}
func holdName(h store.OutputHold) string {
	if !validVideoToken(h.Task, 32) || !validVideoToken(h.Attempt, 32) {
		return ""
	}
	return (mediaOutputAccess{check: store.MediaCheck{ID: h.Task, AttemptID: h.Attempt}}).name()
}
func (s *Server) absentOutput(name string) error {
	if name != "" {
		_, err := s.mediaOutput.FS.Lstat(name)
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
	}
	return store.ErrMediaOutputChanged
}

// Do not wait for old uploads on the critical path. A skipped attempt is
// eligible again on the next reservation or in the administrator's preview.
func (s *Server) releaseEmptyHolds(ctx context.Context, now int64) error {
	holds, err := s.store.OutputHolds(ctx, 0, 128, now)
	if err != nil {
		return err
	}
	for _, h := range holds {
		name := holdName(h)
		if name == "" || !h.Empty(now) {
			continue
		}
		deadline, stop := context.WithTimeout(ctx, time.Millisecond)
		release, err := s.uploadLocks.acquire(deadline, "media-output-"+name)
		stop()
		if err != nil {
			continue
		}
		err = s.store.ReclaimOutput(ctx, h, now, func() error { return s.absentOutput(name) })
		release()
		if err != nil && !errors.Is(err, store.ErrConflict) && !errors.Is(err, store.ErrMediaOutputChanged) && !errors.Is(err, store.ErrNotFound) {
			return err
		}
	}
	return ctx.Err()
}

type outputPlan struct {
	Task    string `json:"task"`
	Attempt string `json:"attempt"`
	Size    int64  `json:"size"`
	Written int64  `json:"written"`
	Reason  string `json:"reason"`
	Proof   string `json:"proof,omitempty"`
	Version string `json:"-"`
}

func (s *Server) holdFile(h store.OutputHold) (os.FileInfo, string, error) {
	name := holdName(h)
	if name == "" {
		return nil, "", store.ErrMediaOutputChanged
	}
	fi, err := s.mediaOutput.FS.Lstat(name)
	if err != nil {
		return nil, "", err
	}
	owner, n, ok := files.LocalOwnership(fi)
	f := files.Describe(fi)
	if !ok || owner != uint32(os.Geteuid()) || n != 1 || !fi.Mode().IsRegular() || fi.Mode().Perm()&0077 != 0 || f.Identity != h.Identity ||
		f.Size != h.Offset || h.Version != "" && f.Version != h.Version {
		return nil, "", store.ErrMediaOutputChanged
	}
	return fi, f.Version, nil
}
func (s *Server) placedAvailable(ctx context.Context, auth requestAuth, h store.OutputHold) bool {
	if !s.mediaPathsAllowed(h.Root, h.Target) {
		return false
	}
	root, release, err := s.openRoot(ctx, auth.principal, h.Root)
	if err != nil {
		return false
	}
	defer release()
	fi, err := root.Stat(h.Target)
	return err == nil && root.Revision == h.Revision && !fi.Directory && fi.Version == h.TargetVersion && fi.Identity == h.TargetIdentity && fi.Size == h.SizeBytes
}
func (s *Server) outputPlan(ctx context.Context, auth requestAuth, h store.OutputHold, now int64) outputPlan {
	p := outputPlan{Task: h.Task, Attempt: h.Attempt, Size: h.SizeBytes, Written: h.Offset, Reason: "check"}
	name := holdName(h)
	if name == "" {
		return p
	}
	s.outputMu.Lock()
	reading := s.outputReaders[name] > 0
	s.outputMu.Unlock()
	switch {
	case reading:
		p.Reason = "reading"
		return p
	case h.Linked:
		p.Reason = "published"
		return p
	case h.Busy:
		p.Reason = "placing"
		return p
	case h.Empty(now):
		if s.absentOutput(name) != nil {
			return p
		}
		p.Reason = "empty"
	case h.State == "receiving" && !h.Retired(now):
		p.Reason = "writing"
		return p
	case h.State == "receiving" && h.Retired(now) && h.Identity != "" && h.Offset < h.SizeBytes:
		p.Reason = "partial"
	case h.State == "verified" && h.Placed > 0 && h.Offset == h.SizeBytes && h.Version != "":
		p.Reason = "placed"
	case h.State == "ready" && h.Retired(now):
		return p
	case h.State == "verified" || h.State == "ready":
		p.Reason = "review"
		return p
	default:
		return p
	}
	if p.Reason != "empty" {
		fi, v, err := s.holdFile(h)
		age := max(h.Updated, h.Placed, h.Lease)
		if errors.Is(err, os.ErrNotExist) && validVideoToken(h.Marker, 64) {
			p.Reason = "resume"
		} else if err != nil || h.Marker != "" && h.Marker != v {
			p.Reason = "check"
			return p
		} else {
			age = max(age, fi.ModTime().UnixMilli())
			p.Version = v
		}
		if age > now-s.outputRetention().Milliseconds() {
			p.Reason = "retained"
			return p
		}
		if h.Placed > 0 && !s.placedAvailable(ctx, auth, h) {
			p.Reason = "check"
			return p
		}
	}
	p.Proof = config.KeyHash(fmt.Sprintf("%#v/%#v", h, p))
	return p
}
func (s *Server) outputRetention() time.Duration {
	if s.mediaFilters != nil && s.mediaFilters.RetainHours != nil {
		return time.Duration(*s.mediaFilters.RetainHours) * time.Hour
	}
	return 24 * time.Hour
}
func (s *Server) mediaStorage(w http.ResponseWriter, r *http.Request) {
	auth, ok := s.settingsAuth(w, r)
	if !ok {
		return
	}
	if s.mediaOutput == nil {
		fail(w, r, "capability_unavailable")
		return
	}
	offset, _ := strconv.Atoi(r.URL.Query().Get("offset"))
	if offset < 0 {
		fail(w, r, "invalid_request")
		return
	}
	ctx, cancel := files.Deadline(r.Context())
	defer cancel()
	usage, err := s.store.OutputUsage(ctx)
	if err != nil {
		fail(w, r, "storage_failure")
		return
	}
	holds, err := s.store.OutputHolds(ctx, offset, 25, 0)
	if err != nil {
		fail(w, r, "storage_failure")
		return
	}
	now := time.Now().UnixMilli()
	plans := make([]outputPlan, 0, len(holds))
	for _, h := range holds {
		plans = append(plans, s.outputPlan(ctx, auth, h, now))
	}
	free, err := s.mediaDiskFree()
	if err != nil {
		fail(w, r, "storage_failure")
		return
	}
	policy := s.config.MediaVerification.OutputStorage
	available := max(int64(0), min(policy.CapacityBytes-usage.Reserved, free-policy.ReserveBytes-(usage.Reserved-usage.Written)))
	w.Header().Set("Cache-Control", "no-store")
	send(w, 200, map[string]any{"usage": usage, "available": available, "capacity": policy.CapacityBytes, "reserve": policy.ReserveBytes, "max_upload": s.config.MaxUploadBytes, "retain_hours": int(s.outputRetention().Hours()), "items": plans})
}
func (s *Server) reclaimMediaStorage(w http.ResponseWriter, r *http.Request) {
	auth, ok := s.settingsAuth(w, r)
	if !ok {
		return
	}
	var body struct {
		Task    string `json:"task"`
		Attempt string `json:"attempt"`
		Proof   string `json:"proof"`
		Confirm bool   `json:"confirm"`
	}
	if !decode(w, r, &body) {
		return
	}
	if s.mediaOutput == nil || !body.Confirm || !validVideoToken(body.Task, 32) || !validVideoToken(body.Attempt, 32) || !validVideoToken(body.Proof, 64) {
		fail(w, r, "invalid_request")
		return
	}
	ctx, cancel := files.Deadline(r.Context())
	defer cancel()
	release, err := s.uploadLocks.acquire(ctx, "media-output-"+body.Task+"-"+body.Attempt+".mp4")
	if err != nil {
		fail(w, r, "timeout")
		return
	}
	defer release()
	h, err := s.store.OutputHold(ctx, body.Task, body.Attempt)
	if err != nil {
		fail(w, r, "precondition_failed")
		return
	}
	now := time.Now().UnixMilli()
	p := s.outputPlan(ctx, auth, h, now)
	if p.Proof != body.Proof || s.executeReclaim(ctx, h, p, now) != nil {
		fail(w, r, "precondition_failed")
		return
	}
	send(w, 200, map[string]any{"released": h.SizeBytes})
}

func (s *Server) executeReclaim(ctx context.Context, h store.OutputHold, p outputPlan, now int64) error {
	if p.Proof == "" {
		return store.ErrConflict
	}
	if h.Placed > 0 {
		// Synchronize with playback requests which have resolved a publication
		// but have not opened their reader yet.
		if !s.playbackGate.TryLock() {
			return store.ErrConflict
		}
		defer s.playbackGate.Unlock()
	}
	name := holdName(h)
	s.outputMu.Lock()
	defer s.outputMu.Unlock()
	if s.outputReaders[name] != 0 {
		return store.ErrConflict
	}
	if p.Version != "" && h.Marker == "" {
		ok, err := s.store.WriteMetadata(ctx, h.Key(), "", p.Version)
		if err != nil || !ok {
			return store.ErrConflict
		}
		h.Marker = p.Version
	}
	return s.store.ReclaimOutput(ctx, h, now, func() error {
		if p.Reason == "empty" {
			return s.absentOutput(name)
		}
		if p.Reason == "resume" {
			if err := s.absentOutput(name); err != nil {
				return err
			}
		} else {
			fi, v, err := s.holdFile(h)
			if err != nil || v != p.Version || v != h.Marker {
				return store.ErrMediaOutputChanged
			}
			if err := s.mediaOutput.RemoveExpected(name, fi); err != nil {
				return err
			}
		}
		return s.mediaOutput.SyncDirectory(".")
	})
}
