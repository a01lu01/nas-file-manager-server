package main

import (
	"bytes"
	"encoding/json"
	"os"
	"testing"
	"time"
)

// Shared, synthetic examples for a future Server implementation. Detect
// schema drift without assuming the proposed endpoint exists on a NAS.
func TestDraftWireExamples(t *testing.T) {
	raw, err := os.ReadFile("testdata/node-v1-draft.json")
	if err != nil {
		t.Fatal(err)
	}
	var fixtures struct {
		Heartbeat nodeReport `json:"heartbeat"`
		Reply     nodeReply  `json:"reply"`
		Claim     lease      `json:"claim"`
		Yield     struct {
			Attempt string `json:"attempt_id"`
			Reason  string `json:"reason"`
		} `json:"yield"`
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&fixtures); err != nil {
		t.Fatal(err)
	}
	report := fixtures.Heartbeat
	if report.Version != version || report.Build != buildNumber ||
		report.Budget == nil || *report.Budget != report.Quota-*report.Used-taskOverhead ||
		!fixtures.Claim.valid() || fixtures.Claim.AttemptID != fixtures.Yield.Attempt {
		t.Fatal("example drift")
	}
	w := testNodeWork(t, "managed")
	w.node.identity = report.nodeIdentity
	w.c.CPUList = report.CPUSet
	if err := w.acceptReply(time.Now(), report.Instance, fixtures.Reply); err != nil {
		t.Fatal(err)
	}
	if len(w.allowedProfiles()) != 1 || w.allowedProfiles()[0] != fixtures.Claim.Check.Profile {
		t.Fatal("revision drift")
	}
	if err := w.admit(fixtures.Claim, true); err != nil {
		t.Fatal(err)
	}
}
