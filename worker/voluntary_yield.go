package main

import (
	"context"
	"encoding/json"
	"net/http"
	"time"
)

// Serialise cancellation with the transition to output reservation/reporting.
func sealYield(ctx context.Context) {
	t := traceFrom(ctx)
	t.update(func(a *activity) { a.CanYield = false; t.stopWork = nil })
}
func (b *activityBoard) requestYield(key string) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, t := range b.running {
		if key == "" || t.row.Key != key || !t.row.CanYield || t.stopWork == nil {
			continue
		}
		// Persist intent before interrupting work. If the process dies or the
		// acknowledgement is lost, only retry the yield for this exact attempt.
		disk := b.checkpoints
		if disk == nil {
			disk = b.root
		}
		if writeState(disk, t.slot+".yield", key) != nil {
			return false
		}
		t.row.CanYield = false
		t.stopWork(fault("user_paused"))
		t.stopWork = nil
		return true
	}
	return false
}

func (w *workArea) returnLease(ctx context.Context, api *apiClient, l lease, checkpoint string) (runResult, error) {
	g := w.owner().desk
	if !w.node.managed() || l.Dispatch == nil || !w.node.owns(l.Dispatch.NodeID) || !l.valid() {
		return runResult{}, fault("node_identity_mismatch")
	}
	call, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	body, _ := json.Marshal(map[string]string{"attempt_id": l.AttemptID, "reason": "user_paused"})
	reply, err := api.request(call, http.MethodPost, checksPath+"/"+l.Check.ID+"/yield", body)
	if err == nil {
		defer reply.Body.Close()
	}
	result := runResult{Status: "yielded", CheckID: l.Check.ID, RetryAfter: 5}
	if err != nil || reply.StatusCode != http.StatusNoContent {
		if err == nil && reply.StatusCode == http.StatusConflict && codeOf(serverFault(reply)) == "media_check_lease_lost" {
			result.Status = "previous_attempt_expired"
		} else {
			if g != nil {
				g.message("yieldPending")
			}
			return runResult{}, fault("yield_unconfirmed")
		}
	}
	if err := w.root.Remove(checkpoint); err != nil {
		return runResult{}, err
	}
	_ = w.root.Remove(checkpoint + ".yield")
	if g != nil {
		if result.Status == "yielded" {
			g.afterReturn(l.Check.ID, "yieldConfirmed")
		} else {
			g.afterReturn(l.Check.ID, "yieldExpired")
		}
	}
	return result, nil
}
