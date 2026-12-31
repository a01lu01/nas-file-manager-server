package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func gatedDesk(t *testing.T) *workArea {
	t.Helper()
	w := testNodeWork(t, "managed")
	if err := w.acceptReply(time.Now(), testInstance, allowedReply(w.node)); err != nil {
		t.Fatal(err)
	}
	g, err := newDeskGate(w.root)
	if err != nil {
		t.Fatal(err)
	}
	w.desk = g
	if err := g.act(deskAction{Action: "settings", Rules: &desktopRules{Ask: true}}, time.Now()); err != nil {
		t.Fatal(err)
	}
	return w
}
func TestOnlyConfirmedOfferCanClaim(t *testing.T) {
	w := gatedDesk(t)
	var claims atomic.Int32
	id := sampleLease().Check.ID
	var missing atomic.Bool
	api := testAPI(t, func(out http.ResponseWriter, r *http.Request) {
		if r.Method == "GET" && strings.HasSuffix(r.URL.Path, "/queue-summary") {
			var items []queueCandidate
			if !missing.Load() {
				items = append(items, queueCandidate{ID: id, Kind: "verification", Size: 32})
			}
			json.NewEncoder(out).Encode(map[string]any{"items": items})
			return
		}
		var body map[string]any
		if !strings.HasSuffix(r.URL.Path, "/claim") || json.NewDecoder(r.Body).Decode(&body) != nil || body["preferred_check_id"] != id {
			t.Errorf("unexpected request %s %v", r.URL.Path, body)
		}
		claims.Add(1)
		out.WriteHeader(204)
	})
	api.reports = true
	api.filter = true
	poll := func() {
		t.Helper()
		if _, _, _, err := w.requestLease(t.Context(), api, 128); err != nil {
			t.Fatal(err)
		}
	}
	poll()
	poll()
	p := w.deskView().Offer
	if p == nil || claims.Load() != 0 || w.canPollImages() {
		t.Fatalf("unsafe offer %+v", w.deskView())
	}
	restored, err := newDeskGate(w.root)
	if err != nil || !restored.quiet[id].After(time.Now()) || restored.offer != nil {
		t.Fatal("lost quiet period or restored consent", err)
	}
	accept := deskAction{Action: "accept", Token: p.Token}
	if w.desk.act(accept, time.Now()) != nil || w.desk.act(accept, time.Now()) == nil {
		t.Fatal("approval not single use")
	}
	poll()
	poll()
	if claims.Load() != 1 || w.deskView().Offer != nil || w.deskView().Notice != "offerGone" {
		t.Fatal("substitute claim or no explanation")
	}
	clear(w.desk.quiet)
	poll()
	p = w.deskView().Offer
	if p == nil || w.desk.act(deskAction{Action: "accept", Token: p.Token}, time.Now()) != nil {
		t.Fatal("second offer")
	}
	missing.Store(true)
	poll()
	if claims.Load() != 1 || w.deskView().Offer != nil {
		t.Fatal("disappeared item claimed")
	}
	api.filter = false
	if _, _, _, err := w.requestLease(t.Context(), api, 128); codeOf(err) != "confirmation_unavailable" {
		t.Fatal(err)
	}
}
func TestDeskOfferExpiryAndPower(t *testing.T) {
	w := gatedDesk(t)
	g := w.desk
	now := time.Now()
	g.offer = &desktopOffer{Token: "old", Expires: now.Add(time.Minute).UnixMilli(), candidate: queueCandidate{ID: "a"}}
	if g.act(deskAction{Action: "skip", Token: "old"}, now) != nil || g.quiet["a"] != now.Add(30*time.Minute) {
		t.Fatal("skip")
	}
	g.offer = &desktopOffer{Token: "timed", Expires: now.UnixMilli()}
	if g.decision(now, true).Offer != nil || g.act(deskAction{Action: "accept", Token: "timed"}, now) == nil {
		t.Fatal("stale approval")
	}
	act := func(a deskAction) {
		t.Helper()
		if err := g.act(a, now); err != nil {
			t.Fatal(err)
		}
	}
	act(deskAction{Action: "settings", Rules: &desktopRules{ACOnly: true, Ask: true}})
	if g.decision(now, true).Block != "powerUnknown" {
		t.Fatal("unknown power")
	}
	act(deskAction{Action: "pulse", Power: "battery"})
	if g.decision(now, true).Block != "powerBattery" {
		t.Fatal("battery")
	}
	act(deskAction{Action: "pulse", Power: "ac"})
	if g.decision(now, true).Block != "" || g.decision(now.Add(time.Minute), true).Block != "powerUnknown" {
		t.Fatal("stale AC")
	}
	act(deskAction{Action: "hour"})
	restored, err := newDeskGate(w.root)
	if err != nil || restored.decision(now, true).Block != "timedPause" || restored.decision(now.Add(time.Hour), true).Until != 0 {
		t.Fatal("timer restart", err)
	}
	if err := restored.changeMode(); err != nil || restored.rules.Until != 0 || !restored.rules.Ask {
		t.Fatal("manual precedence")
	}
}
func TestDeskYieldFencedAndRecovery(t *testing.T) {
	w := gatedDesk(t)
	l := sampleLease()
	l.Dispatch = &assignment{NodeID: testNode}
	tr := &attemptTrace{b: w.board, slot: "active.json"}
	tr.startLease(l)
	ctx, cancel := context.WithCancelCause(context.WithValue(t.Context(), traceKey{}, tr))
	defer cancel(nil)
	tr.stopWork = cancel
	tr.row.CanYield = true
	if err := writeState(w.root, tr.slot, activeCheck{testInstance, l}); err != nil {
		t.Fatal(err)
	}
	if w.board.requestYield("stale") || !w.board.requestYield(tr.row.Key) || w.board.requestYield(tr.row.Key) || codeOf(context.Cause(ctx)) != "user_paused" {
		t.Fatal("wrong cancellation")
	}
	var calls atomic.Int32
	api := testAPI(t, func(out http.ResponseWriter, r *http.Request) {
		var body map[string]string
		if !strings.HasSuffix(r.URL.Path, "/yield") || json.NewDecoder(r.Body).Decode(&body) != nil || body["reason"] != "user_paused" || body["attempt_id"] != l.AttemptID {
			t.Errorf("unexpected operation %s", r.URL.Path)
		}
		if calls.Add(1) == 1 {
			out.WriteHeader(503)
		} else {
			out.WriteHeader(204)
		}
	})
	if _, e := w.returnLease(t.Context(), api, l, tr.slot); codeOf(e) != "yield_unconfirmed" {
		t.Fatal("unconfirmed delivery", e)
	}
	var key string
	if found, _ := readState(w.root, tr.slot+".yield", &key); !found || key != tr.row.Key {
		t.Fatal("no persisted intent")
	}
	if r, e := w.returnLease(t.Context(), api, l, tr.slot); r.Status != "yielded" || e != nil {
		t.Fatal(r, e)
	}
	if !w.desk.avoidReturned(time.Now()) || w.desk.avoidReturned(time.Now().Add(3*time.Minute)) {
		t.Fatal("return cooldown")
	}
	tr.row.CanYield = true
	tr.stopWork = cancel
	sealYield(ctx)
	if w.board.requestYield(tr.row.Key) {
		t.Fatal("late yield allowed")
	}
}

func TestDesktopPulseHonorsBatteryChoiceAndSlotBoundary(t *testing.T) {
	w := gatedDesk(t)
	send := func(payload string, expected int) {
		t.Helper()
		result := httptest.NewRecorder()
		w.deskControl(result, httptest.NewRequest(http.MethodPost, "/api/desktop/control", strings.NewReader(payload)))
		if result.Code != expected {
			t.Fatal(result.Code, result.Body.String())
		}
	}
	send(`{"action":"settings","rules":{"acOnly":true}}`, 200)
	send(`{"action":"accept","token":"old"}`, 409)
	begin := func(slot string) (context.Context, *attemptTrace) {
		ctx, tr := testTrace(w.board, slot)
		tr.start(strings.Repeat("1", 32), slot, "encoding", 17, profileReference{})
		ctx, stop := context.WithCancelCause(ctx)
		t.Cleanup(func() { stop(nil) })
		tr.stopWork = stop
		tr.row.CanYield = true
		return ctx, tr
	}
	one, _ := begin("active.json")
	two, _ := begin("active-2.json")
	sealYield(two)
	send(`{"action":"pulse","power":"battery"}`, 200)
	if one.Err() != nil || two.Err() != nil || w.canPollImages() {
		t.Fatal("new work gate interrupted running job")
	}
	send(`{"action":"settings","rules":{"acOnly":true,"yieldOnBattery":true}}`, 200)
	send(`{"action":"pulse","power":"battery"}`, 200)
	if codeOf(context.Cause(one)) != "user_paused" || two.Err() != nil {
		t.Fatal("yield passed output fence")
	}
	send(`{"action":"pulse","power":"ac"}`, 200)
	if !w.canPollImages() {
		t.Fatal("AC did not resume intake")
	}
}
