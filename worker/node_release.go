package main

import (
	"context"
	"encoding/json"
	"net/http"
	"time"
)

// A managed claim is addressed to one registered node. This draft header
// is an additional fence, never a substitute for the scoped bearer key.
func (n *nodeControl) nodeID() string {
	if !n.managed() {
		return ""
	}
	n.mu.RLock()
	defer n.mu.RUnlock()
	return n.identity.NodeID
}

// Yield only before doing work. Never report success or retry the claim
// on a missing acknowledgement. The server still owns lease expiry.
func (w *workArea) decline(ctx context.Context, api *apiClient, l lease, reason error) error {
	if !w.node.managed() || l.Dispatch == nil || !w.node.owns(l.Dispatch.NodeID) || !l.valid() {
		return reason
	}
	call, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	body, _ := json.Marshal(map[string]string{"attempt_id": l.AttemptID, "reason": safeReason(reason)})
	reply, err := api.request(call, http.MethodPost, checksPath+"/"+l.Check.ID+"/yield", body)
	if err != nil {
		return fault("yield_unconfirmed")
	}
	defer reply.Body.Close()
	if reply.StatusCode == http.StatusConflict && codeOf(serverFault(reply)) == "media_check_lease_lost" {
		return reason
	}
	if reply.StatusCode != http.StatusNoContent {
		return fault("yield_unconfirmed")
	}
	return reason
}
