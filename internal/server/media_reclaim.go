package server

import (
	"context"
	"time"

	"github.com/a01lu01/nas-file-manager-server/internal/config"
	"github.com/a01lu01/nas-file-manager-server/internal/store"
)

func (s *Server) autoReclaimEnabled() bool {
	return s.mediaOutput != nil && s.mediaFilters != nil && s.mediaFilters.AutoReclaim
}

func (s *Server) autoReclaimLoop() {
	tick := time.NewTicker(time.Minute)
	defer tick.Stop()
	var cursor int64
	for {
		select {
		case <-s.jobContext.Done():
			return
		case now := <-tick.C:
			ctx, stop := context.WithTimeout(s.jobContext, 15*time.Minute)
			cursor = s.reclaimPage(ctx, cursor, now.UnixMilli())
			stop()
		}
	}
}

func (s *Server) reclaimPage(ctx context.Context, cursor, now int64) int64 {
	if !s.autoReclaimEnabled() {
		return 0
	}
	raw, err := s.store.ReadSettings(ctx)
	if err != nil || config.KeyHash(raw) != s.settingsRevision {
		return cursor
	}
	items, err := s.store.AutoReclaimPage(ctx, cursor, now-s.outputRetention().Milliseconds())
	if err != nil {
		return cursor
	}
	if len(items) == 0 {
		return 0
	}
	for _, item := range items {
		if ctx.Err() != nil {
			return cursor
		}
		cursor = item.Sequence
		if s.reclaimPlaced(ctx, item, now) {
			break
		}
	}
	return cursor
}

func (s *Server) reclaimPlaced(ctx context.Context, item store.OutputRef, now int64) bool {
	name := holdName(store.OutputHold{Task: item.Task, Attempt: item.Attempt})
	if name == "" {
		return false
	}
	h, err := s.store.OutputHold(ctx, item.Task, item.Attempt)
	if err != nil || h.Saved == 0 || h.ApprovedAt == 0 || h.Placed == 0 || h.Linked || h.Busy {
		return false
	}
	var auth requestAuth
	if h.Writer != store.AutomaticPlacementOwner {
		owner, ok := s.mediaOwner(store.MediaCheck{Owner: h.Writer, RootID: h.Root})
		if !ok {
			return false
		}
		auth.principal = owner
	}
	p := s.outputPlan(ctx, auth, h, now)
	if p.Proof == "" || p.Reason != "placed" && p.Reason != "resume" {
		return false
	}
	// Limit background I/O to one complete verification per pass. If a user
	// already released this output during verification, discard the stale plan.
	if !s.placedAvailable(ctx, auth, h, true) {
		return true
	}
	deadline, cancel := context.WithTimeout(ctx, 10*time.Millisecond)
	unlock, err := s.uploadLocks.acquire(deadline, "media-output-"+name)
	cancel()
	if err != nil {
		return true
	}
	defer unlock()

	current, e := s.store.OutputHold(ctx, item.Task, item.Attempt)
	if e != nil || current != h || !s.placedAvailable(ctx, auth, h, false) {
		return true
	}
	// Busy, changed or unavailable files stay reserved until a fresh pass.
	_ = s.releasePrivateOutput(ctx, h, p, now, s.settingsRevision, "")
	return true
}
