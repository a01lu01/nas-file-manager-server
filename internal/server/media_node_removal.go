package server

import (
	"context"
	"maps"
	"slices"
	"time"

	"github.com/a01lu01/nas-file-manager-server/internal/config"
)

// Called inside the intake read lock after computing the candidate scope.
func (s *Server) acceptingClaims(auth requestAuth, worker config.MediaVerificationWorker) bool {
	current, ok := s.mediaWorker(auth)
	return ok && !s.fleet.registry.Load().Draining[worker.PrincipalID] && current.PrincipalID == worker.PrincipalID && current.NodeProtocol == worker.NodeProtocol && slices.Equal(current.RootIDs, worker.RootIDs)
}

// Registry edits are copy-on-write. Removal holds both intake and mu and
// never waits for clients to disconnect or cancels an existing lease.
func (s *Server) removeMediaNode(ctx context.Context, c *nodeRegistry, in mediaChange) (map[string]any, string) {
	if !in.Confirm || in.ID == "" {
		return nil, "invalid_request"
	}
	worker, ok := s.configuredWorker(in.ID)
	if !ok {
		return nil, "not_found"
	}
	active, err := s.store.ActiveWorkerTasks(ctx, time.Now().UnixMilli())
	if err != nil {
		return nil, "storage_failure"
	}
	count := active[in.ID]
	c.Draining = maps.Clone(c.Draining)
	state := "removed"
	if count != 0 {
		state = "draining"
		if c.Draining == nil {
			c.Draining = make(map[string]bool)
		}
		c.Draining[in.ID] = true
		if nodeProtocol(worker) {
			p, ok := c.Policies[in.ID]
			if !ok {
				p = defaultPolicy(worker)
			}
			if p.State != "disabled" {
				p.State = "paused"
			}
			c.Policies[in.ID] = p
		}
	} else {
		if c.Secrets[in.ID] == "" {
			c.Removed = maps.Clone(c.Removed)
			if c.Removed == nil {
				c.Removed = make(map[string]bool)
			}
			c.Removed[in.ID] = true
		}
		delete(c.Draining, in.ID)
		delete(c.Policies, in.ID)
		delete(c.Secrets, in.ID)
	}
	if !s.saveFleet(ctx, c) {
		return nil, "storage_failure"
	}
	if count == 0 {
		delete(s.fleet.last, in.ID)
		s.fleet.recent = slices.DeleteFunc(s.fleet.recent, func(x nodeLocality) bool { return x.worker == in.ID })
	}
	return map[string]any{"id": in.ID, "revision": c.Revision, "state": state, "active_tasks": count}, ""
}
