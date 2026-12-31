package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

const deskFile = "desktop-intake.json"
const quietFile = "desktop-offer-cooldown.json"

type desktopRules struct {
	Ask            bool  `json:"ask"`
	ACOnly         bool  `json:"acOnly"`
	YieldOnBattery bool  `json:"yieldOnBattery"`
	Until          int64 `json:"until"`
}
type queueCandidate struct {
	ID      string           `json:"id"`
	Kind    string           `json:"kind"`
	Size    int64            `json:"source_size_bytes"`
	Profile profileReference `json:"profile"`
	Reuse   bool             `json:"local_reuse_available"`
}
type desktopOffer struct {
	Token     string     `json:"token"`
	Kind      string     `json:"kind"`
	Size      int64      `json:"bytes"`
	Processor string     `json:"processor"`
	ETA       *timeRange `json:"eta,omitempty"`
	Expires   int64      `json:"expires"`
	candidate queueCandidate
	second    bool
	approved  bool
}
type desktopDecision struct {
	desktopRules
	Offer  *desktopOffer `json:"offer,omitempty"`
	Block  string        `json:"block,omitempty"`
	Notice string        `json:"notice,omitempty"`
}
type deskGate struct {
	mu        sync.Mutex
	root      *os.Root
	rules     desktopRules
	power     string
	lastPower time.Time
	offer     *desktopOffer
	notice    string
	quiet     map[string]time.Time
	returned  map[string]time.Time
	serial    uint64
}

func newDeskGate(root *os.Root) (*deskGate, error) {
	g := &deskGate{root: root, quiet: map[string]time.Time{}, returned: map[string]time.Time{}}
	if _, err := readState(root, deskFile, &g.rules); err != nil {
		return nil, fault("intake_invalid")
	}
	// Only opaque task IDs and deadlines survive restart, never a consent token.
	var saved map[string]time.Time
	if ok, err := readState(root, quietFile, &saved); ok && err == nil {
		now := time.Now()
		for key, until := range saved {
			if hexToken(key, 32) && until.After(now) && until.Sub(now) <= 30*time.Minute {
				g.quiet[key] = until
			}
		}
	}
	return g, nil
}

func (g *deskGate) rememberLocked(id string, now time.Time) {
	if len(g.quiet) >= 256 {
		var oldest string
		for k, deadline := range g.quiet {
			if oldest == "" || deadline.Before(g.quiet[oldest]) {
				oldest = k
			}
		}
		delete(g.quiet, oldest)
	}
	g.quiet[id] = now.Add(30 * time.Minute)
	if writeState(g.root, quietFile, g.quiet) != nil {
		g.notice = "controlFailed"
	}
}

// A voluntary return must not immediately land back on the same idle slot.
// During this short interval, even automatic intake only targets other jobs.
func (g *deskGate) avoidReturned(now time.Time) bool {
	if g == nil {
		return false
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	g.pruneLocked(now)
	return len(g.returned) > 0
}
func (g *deskGate) pruneLocked(now time.Time) {
	for id, deadline := range g.returned {
		if !deadline.After(now) {
			delete(g.returned, id)
		}
	}
}

func (g *deskGate) afterReturn(id, notice string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	now := time.Now()
	g.pruneLocked(now)
	g.returned[id] = now.Add(2 * time.Minute)
	g.notice = notice
	g.rememberLocked(id, now)
}

func (g *deskGate) hideLocked(now time.Time) {
	if g.offer != nil {
		g.rememberLocked(g.offer.candidate.ID, now)
		g.offer = nil
	}
	g.serial++
}
func (g *deskGate) blockLocked(now time.Time) string {
	if g.rules.Until > now.UnixMilli() {
		return "timedPause"
	}
	if g.rules.ACOnly {
		if now.Sub(g.lastPower) > 15*time.Second || g.power != "ac" && g.power != "battery" {
			return "powerUnknown"
		}
		if g.power == "battery" {
			return "powerBattery"
		}
	}
	return ""
}
func (g *deskGate) decision(now time.Time, active bool) desktopDecision {
	if g == nil {
		return desktopDecision{}
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	d := desktopDecision{desktopRules: g.rules, Block: g.blockLocked(now), Notice: g.notice}
	if d.Until <= now.UnixMilli() {
		d.Until = 0
	}
	if p := g.offer; p != nil {
		if !active || now.UnixMilli() >= p.Expires || d.Block != "" {
			g.hideLocked(now)
		} else if !p.approved {
			v := *p
			d.Offer = &v
		}
	}
	return d
}

func (g *deskGate) setLocked(next desktopRules, now time.Time) error {
	if next != g.rules {
		if err := writeState(g.root, deskFile, next); err != nil {
			return fault("intake_storage")
		}
		g.rules = next
	}
	g.hideLocked(now)
	g.notice = ""
	return nil
}
func (g *deskGate) changeMode() error {
	if g == nil {
		return nil
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	next := g.rules
	next.Until = 0
	return g.setLocked(next, time.Now())
}

type deskAction struct {
	Action string        `json:"action"`
	Token  string        `json:"token"`
	Power  string        `json:"power"`
	Rules  *desktopRules `json:"rules"`
}

func (g *deskGate) act(a deskAction, now time.Time) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	switch a.Action {
	case "pulse":
		g.power = a.Power
		g.lastPower = now
		if g.blockLocked(now) != "" && g.offer != nil {
			g.hideLocked(now)
		}
	case "settings":
		if a.Rules == nil {
			return fault("invalid")
		}
		next := *a.Rules
		next.Until = g.rules.Until
		return g.setLocked(next, now)
	case "hour":
		next := g.rules
		next.Until = now.Add(time.Hour).UnixMilli()
		return g.setLocked(next, now)
	case "resume":
		next := g.rules
		next.Until = 0
		return g.setLocked(next, now)
	case "accept", "skip":
		p := g.offer
		if p == nil || p.Token != a.Token || p.approved || now.UnixMilli() >= p.Expires || g.blockLocked(now) != "" {
			return fault("offerGone")
		}
		if a.Action == "accept" {
			p.approved = true
		} else {
			g.hideLocked(now)
		}
	case "dismiss":
		g.notice = ""
	default:
		return fault("invalid")
	}
	return nil
}
func (g *deskGate) mode(now time.Time) (bool, bool, uint64) {
	if g == nil {
		return true, false, 0
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.blockLocked(now) == "", g.rules.Ask, g.serial
}

func (w *workArea) canPollImages() bool {
	ok, ask, _ := w.owner().desk.mode(time.Now())
	return ok && !ask
}

func (w *workArea) deskView() *desktopDecision {
	g := w.owner().desk
	if g == nil {
		return nil
	}
	n := w.node.state(time.Now())
	g.mu.Lock()
	p := g.offer
	g.mu.Unlock()
	active := n.Mode != "paused" && n.State == "ready" && !w.draining()
	if p != nil && (!w.accepts(p.Kind) || p.second && !w.owner().slots.primaryGPU.Load()) {
		g.mu.Lock()
		if p == g.offer {
			g.hideLocked(time.Now())
			g.notice = "offerGone"
		}
		g.mu.Unlock()
	}
	d := g.decision(time.Now(), active)
	return &d
}

func (w *workArea) deskControl(rw http.ResponseWriter, r *http.Request) {
	g := w.owner().desk
	if g == nil || w.node == nil || w.board == nil {
		deny(rw, 503, "worker_stopped")
		return
	}
	var a deskAction
	dec := json.NewDecoder(http.MaxBytesReader(rw, r.Body, 2048))
	dec.DisallowUnknownFields()
	if dec.Decode(&a) != nil || dec.Decode(&struct{}{}) != io.EOF {
		deny(rw, 400, "invalid")
		return
	}
	if a.Action == "yield" {
		if !w.board.requestYield(a.Token) {
			deny(rw, 409, "yieldClosed")
			return
		}
	} else if err := g.act(a, time.Now()); err != nil {
		deny(rw, 409, codeOf(err))
		return
	}
	d := w.deskView()
	if a.Action == "pulse" {
		s := w.board.snapshot(0)
		if d.ACOnly && d.YieldOnBattery && a.Power == "battery" {
			for _, item := range s.Running {
				if item.CanYield {
					w.board.requestYield(item.Key)
				}
			}
		}
		respond(rw, 200, map[string]any{"decision": d, "running": s.Running, "mode": w.node.state(time.Now()).Mode})
		return
	}
	select {
	case w.node.wake <- struct{}{}:
	default:
	}
	respond(rw, 200, d)
}

func (w *workArea) queueChoice(ctx context.Context, api *apiClient, budget int64, kinds []string, refs []profileReference, serial uint64) (string, error) {
	g := w.owner().desk
	if !api.filter || !w.node.managed() {
		return "", fault("confirmation_unavailable")
	}
	reply, err := api.request(ctx, http.MethodGet, checksPath+"/queue-summary", nil, [2]string{"X-NFM-Work-Bytes", strconv.FormatInt(budget, 10)}, [2]string{"X-NFM-Task-Kinds", strings.Join(kinds, ",")})
	if err != nil {
		g.decision(time.Now(), false)
		return "", err
	}
	defer reply.Body.Close()
	var data struct {
		Items []queueCandidate `json:"items"`
	}
	if reply.StatusCode != http.StatusOK || decodeLimited(reply.Body, &data) != nil || len(data.Items) > 50 {
		g.decision(time.Now(), false)
		return "", fault("confirmation_unavailable")
	}
	if w.draining() || ctx.Err() != nil {
		return "", nil
	}
	now := time.Now()
	g.mu.Lock()
	defer g.mu.Unlock()
	if serial != g.serial || g.blockLocked(now) != "" {
		return "", nil
	}
	for key, until := range g.quiet {
		if !now.Before(until) {
			delete(g.quiet, key)
		}
	}
	second := secondEncode(ctx)
	permitted := func(c queueCandidate) bool {
		return hexToken(c.ID, 32) && c.Size > 0 && c.Size <= budget && slices.Contains(kinds, c.Kind) && w.accepts(c.Kind) &&
			(c.Kind == "verification" || slices.Contains(refs, c.Profile))
	}
	if !g.rules.Ask {
		for _, c := range data.Items {
			if permitted(c) && !g.returned[c.ID].After(now) {
				return c.ID, nil
			}
		}
		return "", nil
	}
	if offer := g.offer; offer != nil {
		if offer.second != second {
			return "", nil
		}
		c := offer.candidate
		if now.UnixMilli() >= offer.Expires || !permitted(c) || !slices.Contains(data.Items, c) {
			g.hideLocked(now)
			g.notice = "offerGone"
			return "", nil
		}
		if !offer.approved {
			return "", nil
		}
		g.hideLocked(now)
		return c.ID, nil
	}
	for _, c := range data.Items {
		if !permitted(c) || g.quiet[c.ID].After(now) {
			continue
		}
		var token [16]byte
		if _, err := rand.Read(token[:]); err != nil {
			return "", err
		}
		row := activity{Kind: c.Kind, Source: c.Size}
		processor := "CPU"
		if c.Profile.Name != "" {
			row.Profile = &c.Profile
		}
		if c.Kind == "automatic_encoding" {
			row.Kind = "encoding"
		}
		if row.Kind == "encoding" {
			w.node.mu.RLock()
			hasHardware := len(w.node.hwBackends) > 0
			w.node.mu.RUnlock()
			if w.c.local != nil && w.c.local.DesktopGPU != nil && w.c.local.DesktopGPU.Enabled && api.reportBackend && hasHardware {
				processor = "CPU / GPU"
			} else {
				row.Execution.Backend = "cpu"
			}
		}
		// A server-side reuse hint alone does not certify a local input.
		g.notice = ""
		g.rememberLocked(c.ID, now)
		g.offer = &desktopOffer{candidate: c, second: second, Token: hex.EncodeToString(token[:]), Kind: c.Kind, Processor: processor, Size: c.Size, ETA: w.board.estimateOffer(row), Expires: now.Add(2 * time.Minute).UnixMilli()}
		break
	}
	return "", nil
}
func (b *activityBoard) estimateOffer(row activity) *timeRange {
	if b == nil {
		return nil
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	return estimate(b.history, row)
}
func (g *deskGate) message(code string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.notice = code
}
