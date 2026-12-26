package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"os"
	"slices"
	"sync"
	"time"
)

// Local identity lives in the locked work area. The server owns NodeID and
// authentication, the label is only for display. Never persist credentials.
const identityFile = "node-identity.json"
const intakeFile = "node-intake.json"

type nodeIdentity struct {
	Installation string `json:"installation_id"`
	Instance     string `json:"server_instance,omitempty"`
	NodeID       string `json:"node_id,omitempty"`
}

type intakeSetting struct {
	Mode     string `json:"mode"`
	Revision uint64 `json:"revision"`
}

func validIntake(m string) bool { return m == "auto" || m == "manual" || m == "paused" }

type nodeControl struct {
	mu           sync.RWMutex
	write        sync.Mutex
	root         *os.Root
	identity     nodeIdentity
	intake       intakeSetting
	protocol     string
	status       string
	reason       string
	seen         time.Time
	validUntil   time.Time
	interval     int
	tools        []string
	decoders     []string
	hwBackends   []string
	hwEncoders   []string
	nvenc        bool
	videotoolbox bool
	execution    bool
	filter       bool
	profiles     []selectedProfile
	blocked      []profileReference
	kinds        []string
	running      map[context.Context]context.CancelCauseFunc
	wake         chan struct{}
}

type nodeView struct {
	intakeSetting
	Protocol   string `json:"protocol"`
	State      string `json:"state"`
	Reason     string `json:"reason,omitempty"`
	LastReport int64  `json:"lastReport,omitempty"`
	Interval   int    `json:"interval,omitempty"`
	ValidUntil int64  `json:"validUntil,omitempty"`
	Rejected   int    `json:"rejected"`
}

func newControl(w *workArea, encoders []string) (*nodeControl, error) {
	n := &nodeControl{
		root: w.root, tools: encoders, protocol: w.c.NodeProtocol,
		running: make(map[context.Context]context.CancelCauseFunc), wake: make(chan struct{}, 1),
	}
	if n.protocol == "" {
		n.protocol = "legacy"
	}
	found, err := readState(w.root, intakeFile, &n.intake)
	if err != nil {
		return nil, fault("intake_invalid")
	}
	if !found {
		n.intake = intakeSetting{Mode: "auto", Revision: 1}
	}
	if !validIntake(n.intake.Mode) || n.intake.Revision == 0 {
		return nil, fault("intake_invalid")
	}
	found, err = readState(w.root, identityFile, &n.identity)
	if err != nil {
		return nil, err
	}
	id := n.identity
	if found && (!hexToken(id.Installation, 32) || ((id.Instance != "" || id.NodeID != "") && (!hexToken(id.Instance, 32) || !hexToken(id.NodeID, 32)))) {
		return nil, fault("node_identity_invalid")
	}
	if n.protocol == "legacy" {
		if id.NodeID != "" {
			return nil, fault("node_protocol_required")
		}
		n.status = "legacy"
		return n, nil
	}
	if !found {
		var b [16]byte
		if _, err := rand.Read(b[:]); err != nil {
			return nil, err
		}
		n.identity.Installation = hex.EncodeToString(b[:])
		if err := writeState(w.root, identityFile, n.identity); err != nil {
			return nil, err
		}
	}
	n.status = "waiting"
	return n, nil
}

func (w *workArea) capacity() int {
	if w.dualNVENC() || w.shared != nil && w.c.Slots != 1 {
		return 2
	}
	return 1
}

func (n *nodeControl) change(mode string, rev uint64) error {
	if !validIntake(mode) {
		return fault("intake_invalid")
	}
	n.write.Lock()
	defer n.write.Unlock()
	n.mu.RLock()
	current := n.intake
	n.mu.RUnlock()
	if rev != current.Revision {
		return fault("intake_changed")
	}
	if mode == current.Mode {
		return nil
	}
	next := intakeSetting{mode, current.Revision + 1}
	if err := writeState(n.root, intakeFile, next); err != nil {
		return fault("intake_storage")
	}
	n.mu.Lock()
	n.intake = next
	n.mu.Unlock()
	select {
	case n.wake <- struct{}{}:
	default:
	}
	return nil
}

// 首次通过控制台完成配对时强制进入 paused，避免未确认目录授权前自动接单。
func (n *nodeControl) ensurePaused() error {
	if n == nil {
		return nil
	}
	n.write.Lock()
	defer n.write.Unlock()
	n.mu.RLock()
	current := n.intake
	n.mu.RUnlock()
	if current.Mode == "paused" {
		return nil
	}
	next := intakeSetting{Mode: "paused", Revision: current.Revision + 1}
	if err := writeState(n.root, intakeFile, next); err != nil {
		return fault("intake_storage")
	}
	n.mu.Lock()
	n.intake = next
	n.mu.Unlock()
	select {
	case n.wake <- struct{}{}:
	default:
	}
	return nil
}

// 热换绑到新实例时重置本地身份绑定（调用方须先确认无活跃任务）。
func (n *nodeControl) resetBinding(instance, nodeID string) error {
	if n == nil {
		return nil
	}
	if instance != "" && !hexToken(instance, 32) || nodeID != "" && !hexToken(nodeID, 32) {
		return fault("node_identity_invalid")
	}
	n.write.Lock()
	defer n.write.Unlock()
	n.mu.Lock()
	next := n.identity
	next.Instance = instance
	next.NodeID = nodeID
	n.mu.Unlock()
	if err := writeState(n.root, identityFile, next); err != nil {
		return fault("node_identity_storage")
	}
	n.mu.Lock()
	n.identity = next
	n.filter, n.execution, n.videotoolbox = false, false, false
	n.validUntil = time.Time{}
	n.kinds = nil
	if n.status == "disabled" {
		n.status = "waiting"
		n.reason = ""
	}
	n.mu.Unlock()
	select {
	case n.wake <- struct{}{}:
	default:
	}
	return nil
}

func (n *nodeControl) setUnpaired() {
	if n == nil {
		return
	}
	n.mu.Lock()
	n.status = "waiting"
	n.reason = "unpaired"
	n.mu.Unlock()
}

func (n *nodeControl) recoverAfterRepairing() {
	if n == nil {
		return
	}
	n.mu.Lock()
	if n.status == "disabled" || n.reason == "unpaired" {
		n.status = "waiting"
		n.reason = ""
	}
	n.mu.Unlock()
	select {
	case n.wake <- struct{}{}:
	default:
	}
}

func (n *nodeControl) state(now time.Time) nodeView {
	if n == nil {
		return nodeView{State: "legacy", Protocol: "legacy", intakeSetting: intakeSetting{Mode: "auto"}}
	}
	n.mu.RLock()
	defer n.mu.RUnlock()
	v := nodeView{intakeSetting: n.intake, Protocol: n.protocol, State: n.status, Reason: n.reason, Interval: n.interval, Rejected: len(n.blocked)}
	if !n.seen.IsZero() {
		v.LastReport = n.seen.UnixMilli()
	}
	if !n.validUntil.IsZero() {
		v.ValidUntil = n.validUntil.UnixMilli()
		if (v.State == "ready" || v.State == "paused") && !now.Before(n.validUntil) {
			v.State = "expired"
		}
	}
	return v
}

func (n *nodeControl) fail(err error) {
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.status == "disabled" {
		return
	}
	n.status, n.reason = "waiting", safeReason(err)
	var rpc *apiFault
	if errors.As(err, &rpc) && rpc.status == 401 {
		n.reason = "unauthorized"
	}
	if errors.As(err, &rpc) && rpc.status == 403 && n.reason != "node_disabled" {
		n.reason = "permission_denied"
	}
	switch n.reason {
	case "permission_denied", "unauthorized", "node_disabled", "node_identity_mismatch":
		n.status = "disabled"
		for _, cancel := range n.running {
			cancel(fault(n.reason))
		}
	}
}

func (n *nodeControl) attach(ctx context.Context, instance string) (context.Context, func(), error) {
	if n == nil {
		return ctx, func() {}, nil
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.identity.Instance != "" && instance != n.identity.Instance {
		return ctx, nil, fault("node_identity_mismatch")
	}
	if n.status == "disabled" {
		return ctx, nil, fault("node_disabled")
	}
	child, cancel := context.WithCancelCause(ctx)
	key := child
	n.running[key] = cancel
	return child, func() { cancel(nil); n.mu.Lock(); delete(n.running, key); n.mu.Unlock() }, nil
}

func (n *nodeControl) canStart(kind string) bool {
	if n == nil {
		return true
	}
	n.mu.RLock()
	defer n.mu.RUnlock()
	if n.intake.Mode == "paused" || n.intake.Mode == "manual" && (kind == "assessment" || kind == "automatic_encoding") {
		return false
	}
	if n.status == "legacy" {
		return true
	}
	if n.status != "ready" || !time.Now().Before(n.validUntil) {
		return false
	}
	return n.protocol == "observe" || slices.Contains(n.kinds, kind)
}

func (n *nodeControl) owns(id string) bool {
	n.mu.RLock()
	defer n.mu.RUnlock()
	return id != "" && id == n.identity.NodeID
}

func (n *nodeControl) managed() bool { return n != nil && n.protocol == "managed" }

func (w *workArea) checkLocalBudget() error {
	if w.node == nil {
		return nil
	}
	l := localLimits()
	if err := w.c.resourceCheck(l); err != nil {
		return err
	}
	if reserve := w.c.MemoryReserve; reserve > 0 {
		available := availableRAM()
		if l.Remaining != nil {
			available = min(available, *l.Remaining)
		}
		if available < reserve {
			return fault("memory_reserve")
		}
	}
	return nil
}
