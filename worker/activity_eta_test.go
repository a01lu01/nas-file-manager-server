package main

import "testing"

func TestETATransfersCacheAndBackend(t *testing.T) {
	a := activity{Kind: "encoding", State: "decoded", Ended: 1, Readback: true, Source: 100, Spent: map[string]int64{"source": 20000, "encode": 40000, "verify": 8000, "upload": 10000, "readback": 2000, "wait_transfer": 30000}, Execution: encodeExecution{Backend: "cpu"}}
	h := []activity{a}
	q := activity{Kind: a.Kind, Source: 100, Execution: a.Execution}
	if estimate(nil, q) != nil || *estimate(h, q) != (timeRange{64, 100}) {
		t.Fatal("transfer or wait budget")
	}
	q.Reused = 100
	if *estimate(h, q) != (timeRange{48, 75}) {
		t.Fatal("reused input")
	}
	q.Execution.Backend = "nvdec-nvenc"
	if estimate(h, q) != nil {
		t.Fatal("borrowed CPU sample")
	}
	a.Execution = q.Execution
	a.Spent["upload"] = 60000
	if estimate([]activity{a}, q).High <= 100 {
		t.Fatal("slow network")
	}
	q.Phase = "wait_transfer"
	if estimate(h, q) != nil {
		t.Fatal("queued")
	}
}
func TestSecondSlotBlockReasons(t *testing.T) {
	w := trialFixture(t)
	if w.secondBlock(nil, 0, true) != "dualPrimary" {
		t.Fatal("primary")
	}
	w.owner().slots.primaryGPU.Store(true)
	if w.secondBlock(nil, 0, true) != "dualMemory" {
		t.Fatal("memory")
	}
	w.setSecondWait("dualMemory")
	if w.board.snapshot(0).SecondWait != "dualMemory" {
		t.Fatal("reason not forwarded")
	}
}
