package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"
)

type installStatus struct {
	Phase   string `json:"phase"`
	Percent int    `json:"percent"`
	Reason  string `json:"reason,omitempty"`
	Busy    bool   `json:"busy,omitempty"`
}
type installControl struct {
	mu      sync.Mutex
	state   installStatus
	cancel  context.CancelFunc
	pending *preparedUpdate
}

func (p *policyStore) installIdle() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.active == 0 && p.live != nil && !p.live.hasCheckpoint() && !p.maintenance && !p.damaged && p.next == nil
}
func (p *policyStore) holdNewTasks(on bool) {
	p.mu.Lock()
	p.installHold = on
	p.mu.Unlock()
}

type installRequest struct {
	Action string `json:"action"`
	Ticket string `json:"ticket,omitempty"`
}

func (w *workArea) installAPI(rw http.ResponseWriter, r *http.Request, desktop bool) {
	var req installRequest
	d := json.NewDecoder(http.MaxBytesReader(rw, r.Body, 1024))
	d.DisallowUnknownFields()
	if r.Method != http.MethodPost || d.Decode(&req) != nil || d.Decode(&struct{}{}) != io.EOF {
		deny(rw, 400, "update_invalid")
		return
	}
	if w.policy == nil || desktop != (runtime.GOOS != "linux") {
		deny(rw, 409, "update_platform")
		return
	}
	st, err := w.policy.install.action(w.policy, req, desktop)
	if err != nil {
		deny(rw, 409, codeOf(err))
		return
	}
	respond(rw, 200, st)
}

func (i *installControl) action(p *policyStore, r installRequest, desktop bool) (installStatus, error) {
	i.mu.Lock()
	defer i.mu.Unlock()
	switch r.Action {
	case "status":
	case "cancel":
		if i.cancel == nil || i.state.Phase == "switching" {
			return i.state, fault("update_busy")
		}
		i.cancel()
		i.state.Phase = "cancelling"
	case "start":
		if i.cancel != nil || i.state.Phase == "switching" {
			return i.state, fault("update_busy")
		}
		if !hexToken(r.Ticket, 64) {
			return i.state, fault("update_invalid")
		}
		var ctx context.Context
		ctx, i.cancel = context.WithCancel(context.Background())
		i.state = installStatus{Phase: "download"}
		go i.prepare(ctx, p, r.Ticket, desktop)
	case "commit":
		if !desktop || i.state.Phase != "ready" || i.pending == nil || i.pending.Ticket != r.Ticket || !p.installIdle() {
			return i.state, fault("update_busy")
		}
		i.launch(p)
	default:
		return i.state, fault("update_invalid")
	}
	out := i.state
	if out.Phase == "" {
		out = previousInstall()
		if out.Phase == "" {
			out.Phase = "idle"
		}
	}
	out.Busy = !p.installIdle()
	return out, nil
}
func (i *installControl) failed(p *policyStore, err error) {
	i.cancel()
	i.cancel = nil
	p.holdNewTasks(false)
	if i.pending != nil {
		i.pending.discard()
		i.pending = nil
	}
	code := codeOf(err)
	if !strings.HasPrefix(code, "update_") {
		code = "update_install_failed"
	}
	i.state = installStatus{Phase: "failed", Reason: code}
	if errors.Is(err, context.Canceled) {
		i.state = installStatus{Phase: "idle"}
	}
}
func (i *installControl) launch(p *policyStore) {
	// Snapshot only the local policy, without bootstrap keys or Server URLs.
	// User-owned credentials and work files never move into the staging area.
	p.mu.Lock()
	saved := p.saved
	p.mu.Unlock()
	if err := journal(i.pending.Stage, "previous-policy.json", saved); err != nil {
		i.failed(p, fault("update_storage"))
		return
	}
	if err := i.pending.handoff(); err != nil {
		i.failed(p, err)
		return
	}
	i.state.Phase = "switching"
	i.cancel()
	i.cancel = nil
	i.pending = nil
	// A service manager may accept the transient job but fail to stop the
	// old service. Release its temporary hold if that process is still live.
	go func() {
		time.Sleep(65 * time.Second)
		i.mu.Lock()
		defer i.mu.Unlock()
		if i.state.Phase == "switching" {
			p.holdNewTasks(false)
			i.state = installStatus{Phase: "failed", Reason: "update_install_failed"}
		}
	}()
}
func (i *installControl) prepare(ctx context.Context, p *policyStore, ticket string, desktop bool) {
	next, err := prepareUpdate(ctx, ticket, func(n int) {
		i.mu.Lock()
		defer i.mu.Unlock()
		i.state.Percent = n
		if n == 100 && ctx.Err() == nil {
			i.state.Phase = "verify"
		}
	})
	i.mu.Lock()
	i.pending = next
	if ctx.Err() != nil {
		err = ctx.Err()
	}
	if err != nil {
		i.failed(p, err)
		i.mu.Unlock()
		return
	}
	// Only block admissions after full validation. Existing leases, heartbeat
	// and checkpoint replays still use their normal slot and receipt paths.
	p.holdNewTasks(true)
	i.state.Phase = "waiting"
	i.mu.Unlock()
	ticker := time.NewTicker(500 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
		case <-ticker.C:
		}
		i.mu.Lock()
		if i.cancel == nil || i.pending != next {
			i.mu.Unlock()
			return
		}
		if ctx.Err() != nil {
			i.failed(p, ctx.Err())
			i.mu.Unlock()
			return
		}
		if p.installIdle() {
			if desktop {
				i.state.Phase = "ready"
			} else {
				i.launch(p)
				i.mu.Unlock()
				return
			}
		} else {
			i.state.Phase = "waiting"
		}
		i.mu.Unlock()
	}
}

func prepareUpdate(ctx context.Context, ticket string, progress func(int)) (*preparedUpdate, error) {
	exe, err := os.Executable()
	if err != nil || !platformEligible(exe) {
		return nil, fault("update_platform")
	}
	base := transactionHome(exe)
	if err = privateUpdateDir(base); err != nil {
		return nil, err
	}
	if _, err = os.Lstat(filepath.Join(base, "pending.json")); !errors.Is(err, os.ErrNotExist) {
		return nil, fault("update_busy")
	}
	dir, err := os.MkdirTemp(base, "stage-")
	if err != nil {
		return nil, fault("update_storage")
	}
	u := &preparedUpdate{Stage: dir, Exe: exe, Ticket: ticket, Parent: os.Getppid(), Owner: os.Getpid()}
	s, err := newUpdateSource(updateChannel, updateSite, updateLAN, runtime.GOOS+"-"+runtime.GOARCH)
	if err != nil {
		return u, err
	}
	m, err := s.stage(ctx, ticket, dir, progress)
	if err != nil {
		return u, err
	}
	u.Version = m.Version
	u.Build = m.Build
	if err = platformPrepare(ctx, u, filepath.Join(dir, m.File)); err != nil {
		return u, err
	}
	if err = verifyNext(ctx, u); err != nil {
		return u, err
	}
	// The installed copy has been verified, keep just the replacement and
	// previous program during the wait rather than the original archive.
	_ = os.Remove(filepath.Join(dir, m.File))
	return u, nil
}
