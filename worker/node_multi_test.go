package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestTwoWorkersFenceContestedLeaseAndRestart(t *testing.T) {
	// The mutex models the Server's required atomic claim. The test checks
	// the two clients and recovery fences, not a production database.
	nodes := []*workArea{testNodeWork(t, "managed"), testNodeWork(t, "managed")}
	if nodes[0].node.identity.Installation == nodes[1].node.identity.Installation {
		t.Fatal("same identity")
	}
	ids := []string{testNode, strings.Repeat("b", 32)}
	keys := []string{strings.Repeat("a", 40), strings.Repeat("b", 40)}
	var mu sync.Mutex
	owner := ""
	var renewals atomic.Int32
	api := testAPI(t, func(w http.ResponseWriter, r *http.Request) {
		node := r.Header.Get("X-NFM-Node-ID")
		switch {
		case strings.HasSuffix(r.URL.Path, "/capabilities"):
			fmt.Fprintf(w, `{"api_version":1,"instance_id":%q,"capabilities":["media.verification.worker","media.verification.report",%q]}`, testInstance, nodeCapability)
		case strings.HasSuffix(r.URL.Path, "/claim"):
			if !(node == ids[0] && r.Header.Get("Authorization") == "Bearer "+keys[0] || node == ids[1] && r.Header.Get("Authorization") == "Bearer "+keys[1]) {
				t.Error("identity mismatch")
			}
			mu.Lock()
			defer mu.Unlock()
			if owner != "" {
				w.WriteHeader(204)
				return
			}
			owner = node
			task := sampleLease()
			task.Dispatch = &assignment{NodeID: owner}
			task.ExpiresMS = time.Now().Add(time.Minute).UnixMilli()
			json.NewEncoder(w).Encode(task)
		case strings.HasSuffix(r.URL.Path, "/renew"):
			renewals.Add(1)
			w.WriteHeader(409)
			fmt.Fprint(w, `{"error":{"code":"media_check_lease_lost"}}`)
		default:
			t.Error("stale attempt touched inputs or results", r.URL.Path)
			w.WriteHeader(403)
		}
	})
	var wg sync.WaitGroup
	var acquired atomic.Int32
	for i, node := range nodes {
		reply := allowedReply(node.node)
		reply.NodeID = ids[i]
		if err := node.acceptReply(time.Now(), testInstance, reply); err != nil {
			t.Fatal(err)
		}
		wg.Go(func() {
			client := *api
			client.cred = &atomic.Pointer[serverCred]{}
			client.updateCred(api.base, keys[i])
			client.registered, client.key, client.reports = ids[i], keys[i], true
			l, _, _, err := node.requestLease(t.Context(), &client, 1024)
			if err != nil {
				t.Error(err)
				return
			}
			if l.Check.ID == "" {
				return
			}
			acquired.Add(1)
			if err := node.admit(l, true); err != nil {
				t.Error(err)
				return
			}
			if err := writeState(node.root, "active.json", activeCheck{testInstance, l}); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if acquired.Load() != 1 {
		t.Fatal(acquired.Load())
	}
	for i, node := range nodes {
		if ids[i] != owner {
			continue
		}
		old := node.node
		next, err := newControl(node, old.tools)
		if err != nil || next.identity != old.identity {
			t.Fatal(err)
		}
		node.node = next
		reply := allowedReply(next)
		reply.NodeID = owner
		if err := node.acceptReply(time.Now(), testInstance, reply); err != nil {
			t.Fatal(err)
		}
		if err := node.node.change("paused", 1); err != nil {
			t.Fatal(err)
		}
		client := *api
		client.cred = &atomic.Pointer[serverCred]{}
		client.updateCred(api.base, keys[i])
		client.key = keys[i]
		result, err := node.runOnce(t.Context(), &client)
		if err != nil || result.Status != "previous_attempt_expired" || renewals.Load() != 1 {
			t.Fatal(result, err)
		}
	}
}

func TestDeclineOnlyOwnedAttempt(t *testing.T) {
	w := testNodeWork(t, "managed")
	if err := w.acceptReply(time.Now(), testInstance, allowedReply(w.node)); err != nil {
		t.Fatal(err)
	}
	var count atomic.Int32
	client := testAPI(t, func(out http.ResponseWriter, r *http.Request) {
		count.Add(1)
		var body map[string]string
		if !strings.HasSuffix(r.URL.Path, "/yield") || json.NewDecoder(r.Body).Decode(&body) != nil || body["attempt_id"] != sampleLease().AttemptID || body["reason"] != "backend_unavailable" {
			t.Error("invalid yield")
		}
		out.WriteHeader(204)
	})
	l := sampleLease()
	l.Dispatch = &assignment{NodeID: testNode}
	cause := fault("backend_unavailable")
	if err := w.decline(t.Context(), client, l, cause); err != cause {
		t.Fatal(err)
	}
	l.Dispatch.NodeID = strings.Repeat("c", 32)
	w.decline(t.Context(), client, l, cause)
	if count.Load() != 1 {
		t.Fatal(count.Load())
	}
}

func TestRenewalIsIndependentOfBlockedSampler(t *testing.T) {
	w := testNodeWork(t, "managed")
	w.samples.last = time.Time{}
	entered := make(chan struct{})
	w.samples.probe = func(ctx context.Context) []adapterSample { close(entered); <-ctx.Done(); return nil }
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan struct{})
	go func() { defer close(done); w.pulse(ctx) }()
	<-entered
	api := testAPI(t, func(resp http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(resp, `{"lease_expires_ms":%d}`, time.Now().Add(time.Minute).UnixMilli())
	})
	api.renewals = api.separate()
	defer api.renewals.http.CloseIdleConnections()
	if _, err := api.renew(ctx, sampleLease()); err != nil {
		t.Fatal(err)
	}
	select {
	case <-done:
		t.Fatal("renewal waited for telemetry")
	default:
	}
	cancel()
	<-done
}

func TestRecoveredAttemptWithNoBudgetYieldsBeforeRenew(t *testing.T) {
	w := testNodeWork(t, "managed")
	if err := w.acceptReply(time.Now(), testInstance, allowedReply(w.node)); err != nil {
		t.Fatal(err)
	}
	task := sampleLease()
	task.Dispatch = &assignment{NodeID: testNode}
	if err := writeState(w.root, "active.json", activeCheck{testInstance, task}); err != nil {
		t.Fatal(err)
	}
	// Deliberately exceed host memory even on a large CI runner.
	w.c.MemoryReserve = 1 << 61
	var yielded atomic.Int32
	api := testAPI(t, func(resp http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/capabilities") {
			fmt.Fprintf(resp, `{"api_version":1,"instance_id":%q,"capabilities":["media.verification.worker","media.verification.report",%q]}`, testInstance, nodeCapability)
			return
		}
		if !strings.HasSuffix(r.URL.Path, "/yield") || r.Header.Get("X-NFM-Node-ID") != testNode {
			t.Error("unexpected renewal or unscoped release", r.URL.Path)
		}
		if yielded.Add(1) == 1 {
			resp.WriteHeader(503)
			return
		}
		resp.WriteHeader(204)
	})
	if _, err := w.runOnce(t.Context(), api); codeOf(err) != "yield_unconfirmed" {
		t.Fatal(err)
	}
	if _, err := w.root.Stat("active.json"); err != nil {
		t.Fatal(err)
	}
	if _, err := w.runOnce(t.Context(), api); codeOf(err) != "memory_reserve" {
		t.Fatal(err)
	}
	if _, err := w.root.Stat("active.json"); err == nil || yielded.Load() != 2 {
		t.Fatal("checkpoint retained after release")
	}
}
