package config

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/mail"
	"strings"
)

type MediaVerification struct {
	WatchTemplate  *AutomaticMedia           `json:"watch_template,omitempty"`
	Workers        []MediaVerificationWorker `json:"workers"`
	MaxNodeLeases  int                       `json:"max_node_leases,omitempty"`
	MaxReadStreams int                       `json:"max_read_streams,omitempty"`
	OutputStorage  *MediaOutputStorage       `json:"output_storage,omitempty"`
	ReviewMailTo   string                    `json:"review_mail_to,omitempty"`
}

type MediaOutputStorage struct {
	CapacityBytes int64 `json:"capacity_bytes"`
	ReserveBytes  int64 `json:"reserve_bytes"`
}

// Only default omitted capacity on an explicitly configured output store.
// Keep explicit zero invalid and preserve the deployment decoder's strict fields.
func (m *MediaOutputStorage) UnmarshalJSON(data []byte) error {
	type wire MediaOutputStorage
	value := wire{CapacityBytes: 10 << 30}
	d := json.NewDecoder(bytes.NewReader(data))
	d.DisallowUnknownFields()
	if err := d.Decode(&value); err != nil {
		return err
	}
	*m = MediaOutputStorage(value)
	return nil
}

type MediaVerificationWorker struct {
	FollowMediaWatches bool     `json:"follow_media_watches,omitempty"`
	NodeProtocol       string   `json:"node_protocol,omitempty"`
	PrincipalID        string   `json:"principal_id"`
	RootIDs            []string `json:"root_ids"`
}

func (c Config) validateMediaVerification() error {
	policy := c.MediaVerification
	if policy == nil {
		if c.FileMonitoring != nil {
			for _, root := range c.FileMonitoring.Roots {
				if root.AutomaticMedia != nil {
					return errors.New("config_invalid_automatic_media")
				}
			}
		}
		return nil
	}
	invalid := errors.New("config_invalid_media_verification")
	if t := policy.WatchTemplate; t != nil && (!t.valid() || t.Dispatch != "manual" || t.Directory != ".") {
		return invalid
	}
	if c.FileMonitoring == nil || len(policy.Workers) < 1 || len(policy.Workers) > 16 ||
		policy.MaxNodeLeases < 0 || policy.MaxNodeLeases > 4 || policy.MaxReadStreams < 0 || policy.MaxReadStreams > 4 {
		return invalid
	}
	if to := policy.ReviewMailTo; to != "" {
		address, err := mail.ParseAddress(to)
		if err != nil || address.Address != to || len(to) > 254 || strings.ContainsAny(to, "\x00\r\n") ||
			c.SMTPSettings() == nil {
			return invalid
		}
	}
	if limits := policy.OutputStorage; limits != nil && (limits.CapacityBytes < 1 || limits.ReserveBytes < 1) {
		return invalid
	}
	monitored := map[string]bool{}
	for _, root := range c.FileMonitoring.Roots {
		monitored[root.RootID] = true
	}
	workers := map[string]bool{}
	for _, principal := range c.Principals {
		if principal.Kind == "worker" && len(principal.Grants) == 0 {
			workers[principal.ID] = true
		}
	}
	seen := map[string]bool{}
	workerRoots := map[string]bool{}
	for _, worker := range policy.Workers {
		if worker.NodeProtocol != "" && worker.NodeProtocol != "legacy" && worker.NodeProtocol != "observe" && worker.NodeProtocol != "managed" {
			return invalid
		}
		if seen[worker.PrincipalID] || !workers[worker.PrincipalID] || len(worker.RootIDs) == 0 || len(worker.RootIDs) > 32 {
			return invalid
		}
		if worker.FollowMediaWatches && worker.NodeProtocol != "managed" {
			return invalid
		}
		if worker.FollowMediaWatches {
			for _, r := range c.FileMonitoring.Roots {
				if r.ManagedWatch {
					workerRoots[r.RootID] = true
				}
			}
		}
		seen[worker.PrincipalID] = true
		roots := map[string]bool{}
		for _, rootID := range worker.RootIDs {
			if !monitored[rootID] || roots[rootID] {
				return invalid
			}
			roots[rootID] = true
			workerRoots[rootID] = true
		}
	}
	for _, root := range c.FileMonitoring.Roots {
		if rule := root.AutomaticMedia; rule != nil && (root.OnDemand && (!root.ManagedWatch || rule.Directory != root.VideoRegistration.ManagedPrefix) || !workerRoots[root.RootID] || !rule.valid()) {
			return errors.New("config_invalid_automatic_media")
		}
	}
	return nil
}
