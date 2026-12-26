package main

import (
	"context"
	"errors"
	"net/http"
	"sync/atomic"
	"testing"
	"time"
)

func trialFixture(t *testing.T) *workArea {
	t.Helper()
	a := policyFixture(t).currentArea()
	a.c.Threads, a.c.local.EncodeThreads = 8, 6
	a.c.local.GPU = true
	a.node.nvenc, a.node.execution = true, true
	a.node.hwBackends = []string{"nvenc"}
	if a.capacity() != 1 {
		t.Fatal("ordinary direct node must be single slot")
	}
	a.c.dualTrial = true
	if !a.dualNVENC() || a.capacity() != 2 {
		t.Fatal("missing independent test slots")
	}
	return a
}

func TestLocalSlotsGatesAndRecovery(t *testing.T) {
	a := trialFixture(t)
	s := &a.owner().slots
	cards := []adapterSample{{Index: 0, Total: gpuBytes("4096"), Used: gpuBytes("3500")}}
	if a.canAddEncode(cards, 16*gibibyte, true) {
		t.Fatal("no primary")
	}
	s.primaryGPU.Store(true)
	if a.canAddEncode(cards, 16*gibibyte, true) {
		t.Fatal("no GPU headroom")
	}
	cards[0].Used = gpuBytes("256")
	if a.canAddEncode(cards, 0, true) || a.canAddEncode(cards, 16*gibibyte, false) {
		t.Fatal("memory or legacy filter bypassed")
	}
	if l := localLimits(); (l.Remaining == nil || *l.Remaining >= a.c.MemoryReserve+2*gibibyte) && !a.canAddEncode(cards, 16*gibibyte, true) {
		t.Fatal("sufficient explicit grant blocked")
	}
	c, release, err := a.cpuTools(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	release()
	if c.Threads != 4 || c.effectiveEncodeThreads(12) != 3 || a.c.local.EncodeThreads != 6 {
		t.Fatal("split exceeded local cap")
	}
	a.c.local.GPU = false
	if a.capacity() != 1 || a.serialCheckpoint() != "active.json" {
		t.Fatal("did not return to 1")
	}
	if err := a.root.WriteFile("active-2.json", []byte("{}"), 0600); err != nil {
		t.Fatal(err)
	}
	if a.serialCheckpoint() != "active-2.json" {
		t.Fatal("lost second recovery")
	}
	a.c.local.DesktopGPU = &desktopGPUSettings{Enabled: true, Backend: "nvenc"}
	if !a.dualNVENC() {
		t.Fatal("desktop trial unavailable")
	}
	a.c.local.DesktopGPU.Backend = "amf"
	if a.dualNVENC() {
		t.Fatal("trial leaked to other devices")
	}
}

func TestLocalSlotsReserveTransferAndCancel(t *testing.T) {
	a := trialFixture(t)
	a.c.FreeReserve = 0
	if err := a.root.Mkdir("first", 0700); err != nil {
		t.Fatal(err)
	}
	one, err := a.reserveSpace("first", 60<<20, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.reserveSpace("first", 1, 0); codeOf(err) != "slot_busy" {
		t.Fatal(err)
	}
	if _, err := a.reserveSpace("second", 50<<20, 0); codeOf(err) != "workspace_quota" {
		t.Fatal(err)
	}
	if err := a.root.WriteFile("first/part", []byte("bytes"), 0600); err != nil {
		t.Fatal(err)
	}
	if n, err := a.pendingSpace(); err != nil || n != (60<<20)-5 {
		t.Fatal(n, err)
	}
	two, err := a.reserveSpace("second", 10<<20, 0)
	if err != nil {
		t.Fatal(err)
	}
	held, err := a.transferSlot(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { _, err := a.transferSlot(ctx); two(); done <- err }()
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if a.owner().slots.promised.Load() != 60<<20 {
		t.Fatal("cancellation released another reservation")
	}
	held()
	one()
	if a.owner().slots.promised.Load() != 0 {
		t.Fatal("leaked promise")
	}
	after, err := a.transferSlot(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	after()
}

func TestLocalSecondClaimOnlyH264(t *testing.T) {
	a := trialFixture(t)
	reply := allowedReply(a.node)
	reply.Profiles = a.library.list()
	if err := a.owner().acceptReply(time.Now(), testInstance, reply); err != nil {
		t.Fatal(err)
	}
	var hits atomic.Int32
	api := testAPI(t, func(out http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("X-NFM-Task-Kinds"); got != "encoding" {
			t.Errorf("extra scope %q", got)
		}
		hits.Add(1)
		out.WriteHeader(http.StatusNoContent)
	})
	api.filter, api.outputs, api.assessments, api.autoEncodes, api.reports = true, true, true, true, true
	ctx := context.WithValue(t.Context(), additionalSlot{}, true)
	for _, on := range []bool{false, true, false} {
		a.owner().slots.primaryGPU.Store(on)
		if _, _, _, err := a.requestLease(ctx, api, 1<<25); err != nil {
			t.Fatal(err)
		}
	}
	if hits.Load() != 1 {
		t.Fatal("claims", hits.Load())
	}
}
