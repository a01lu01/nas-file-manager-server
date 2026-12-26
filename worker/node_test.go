package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

const testInstance = "11111111111111111111111111111111"
const testNode = "99999999999999999999999999999999"

func testNodeWork(t *testing.T, protocol string) *workArea {
	t.Helper()
	w := profileWork(t)
	w.c.NodeProtocol = protocol
	if l := localLimits(); l.CPUs != "" {
		w.c.CPUList = l.CPUs
		if n, ok := cpuCount(w.c.CPUList); ok && n > 0 {
			for name, p := range w.c.EncodingProfiles {
				if p.Threads > n {
					p.Threads = n
					w.c.EncodingProfiles[name] = p
				}
			}
			w.library = loadLibrary(w.root, w.c)
		}
	}
	w.c.Quota = 100 << 20
	w.c.Threads = 1
	w.board = loadBoard(w.root, "test")
	w.board.observedSize(120)
	w.samples.last = time.Now()
	w.samples.stats = hostSample{SampledAt: time.Now().UnixMilli(), Available: -1}
	var err error
	w.node, err = newControl(w, []string{"libx264"})
	if err != nil {
		t.Fatal(err)
	}
	return w
}

func allowedReply(n *nodeControl) nodeReply {
	return nodeReply{NodeID: testNode, Instance: testInstance, Installation: n.identity.Installation, State: "ready", Interval: 30, TTL: 90, Kinds: []string{"verification", "encoding", "assessment", "automatic_encoding", "heif", "preview"}}
}

func TestWorkerNegotiationDoesNotDowngrade(t *testing.T) {
	w := testNodeWork(t, "observe")
	var state atomic.Int32
	api := testAPI(t, func(resp http.ResponseWriter, req *http.Request) {
		if strings.HasSuffix(req.URL.Path, "/capabilities") {
			if state.Load() == 2 {
				resp.WriteHeader(403)
				return
			}
			names := []string{"media.verification.worker"}
			if state.Load() == 1 {
				names = append(names, nodeCapability)
			}
			json.NewEncoder(resp).Encode(map[string]any{"api_version": 1, "instance_id": testInstance, "capabilities": names})
			return
		}
		if !strings.HasSuffix(req.URL.Path, nodeRoute) {
			t.Errorf("unexpected %s", req.URL.Path)
			return
		}
		var got nodeReport
		if json.NewDecoder(req.Body).Decode(&got) != nil || got.Name != "test" || got.Installation == "" || got.FreeSlots != 1 || got.Instance != testInstance {
			t.Error("invalid report")
		}
		body, _ := json.Marshal(got)
		if strings.Contains(string(body), w.c.Directory) || strings.Contains(string(body), strings.Repeat("k", 43)) {
			t.Error("secret sent")
		}
		json.NewEncoder(resp).Encode(allowedReply(w.node))
	})
	ctx := t.Context()
	w.beat(ctx, api)
	if w.node.state(time.Now()).State != "legacy" {
		t.Fatal("old server")
	}
	state.Store(1)
	w.beat(ctx, api)
	if !w.node.canStart("verification") || !w.node.owns(testNode) {
		t.Fatal(w.node.state(time.Now()))
	}
	state.Store(0)
	w.beat(ctx, api)
	if w.node.canStart("verification") {
		t.Fatal("downgrade after handshake")
	}
	n, err := newControl(w, nil)
	if err != nil || n.identity != w.node.identity {
		t.Fatal("identity lost", err)
	}
	w.c.NodeProtocol = ""
	if _, err := newControl(w, nil); codeOf(err) != "node_protocol_required" {
		t.Fatal(err)
	}
	live, detach, err := w.node.attach(ctx, testInstance)
	if err != nil {
		t.Fatal(err)
	}
	defer detach()
	state.Store(2)
	w.beat(ctx, api)
	if context.Cause(live) == nil || w.node.state(time.Now()).State != "disabled" {
		t.Fatal("revocation not enforced")
	}
}

func TestNodeIndependentCadenceAndNoStaleAdmission(t *testing.T) {
	w := testNodeWork(t, "managed")
	for _, period := range []int{5, 10, 30} {
		reply := allowedReply(w.node)
		reply.Interval = period
		reply.TTL = period * 3
		now := time.Now()
		if err := w.acceptReply(now, testInstance, reply); err != nil {
			t.Fatal(err)
		}
		if s := w.node.state(now.Add(time.Duration(period*2) * time.Second)); s.State != "ready" || s.Interval != period {
			t.Fatal(s)
		}
		if s := w.node.state(now.Add(time.Duration(period*3) * time.Second)); s.State != "expired" {
			t.Fatal(s)
		}
	}
	bad := allowedReply(w.node)
	bad.TTL = 3
	if err := w.acceptReply(time.Now(), testInstance, bad); err == nil {
		t.Fatal("invalid TTL")
	}
	live, release, err := w.node.attach(t.Context(), testInstance)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	w.node.fail(fault("network_interrupted"))
	if live.Err() != nil || w.node.canStart("encoding") {
		t.Fatal("telemetry failure must close admission only")
	}
	other := allowedReply(w.node)
	other.NodeID = strings.Repeat("6", 32)
	if err := w.acceptReply(time.Now(), testInstance, other); codeOf(err) != "node_identity_mismatch" {
		t.Fatal(err)
	}
}

func TestIntakePersistsAndSkipsNewClaims(t *testing.T) {
	w := testNodeWork(t, "")
	if err := w.node.change("paused", 1); err != nil {
		t.Fatal(err)
	}
	if err := w.node.change("auto", 1); codeOf(err) != "intake_changed" {
		t.Fatal(err)
	}
	n, err := newControl(w, []string{"libx264"})
	if err != nil || n.intake.Mode != "paused" {
		t.Fatal(err)
	}
	api := recordingAPI(t, activeCheck{Instance: testInstance}, func(resp http.ResponseWriter, req *http.Request) {
		t.Errorf("unexpected action %s", req.URL.Path)
	})
	if result, err := w.runOnce(t.Context(), api); err != nil || result.Status != "waiting" {
		t.Fatal(result, err)
	}
	if err := n.change("manual", 2); err != nil || n.canStart("automatic_encoding") || n.canStart("assessment") || !n.canStart("encoding") {
		t.Fatal(err)
	}
	if err := w.root.WriteFile(intakeFile, []byte("{}"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := newControl(w, nil); err == nil {
		t.Fatal("damaged setting should not resume intake")
	}
}

func TestManagedRevisionPinAndEligibility(t *testing.T) {
	w := testNodeWork(t, "managed")
	p := w.library.list()[0]
	p.Settings.Threads = 0
	p, err := (settings{EncodingProfiles: map[string]encodingProfile{p.Name: p.Settings}}).selectProfile(p.Name)
	if err != nil {
		t.Fatal(err)
	}
	legacySettings := p.Settings
	legacySettings.Threads = maxManagedProfileThreads
	legacy, err := (settings{EncodingProfiles: map[string]encodingProfile{"legacy": legacySettings}}).selectProfile("legacy")
	if err != nil {
		t.Fatal(err)
	}
	unsupported := p
	unsupported.Settings.Encoder = "libx265"
	tampered := p
	tampered.Settings.Preset = "fastest"
	tooLarge := p
	tooLarge.Settings.Threads = maxManagedProfileThreads + 1
	reply := allowedReply(w.node)
	reply.Profiles = []selectedProfile{p, legacy, unsupported, tampered, tooLarge}
	if err := w.acceptReply(time.Now(), testInstance, reply); err != nil {
		t.Fatal(err)
	}
	if profiles := w.allowedProfiles(); len(profiles) != 2 || profiles[0] != p.profileReference ||
		profiles[1] != legacy.profileReference || w.node.state(time.Now()).Rejected != 3 {
		t.Fatal(w.node.state(time.Now()))
	}
	task := sampleLease()
	task.Check.Kind = "encoding"
	task.Candidate = inputDescriptor{}
	task.Check.Profile = p.profileReference
	task.Dispatch = &assignment{NodeID: testNode, Profile: &p, Backends: []string{"cpu"}}
	if err := w.admit(task, true); err != nil {
		t.Fatal(err)
	}
	if w.gpuAllowed(w.assignBackend(t.Context(), &apiClient{reportBackend: true}, task), "nvenc") {
		t.Fatal("cpu-only not pinned")
	}
	active := activeCheck{Instance: testInstance, Task: task}
	if err := writeState(w.root, "active.json", active); err != nil {
		t.Fatal(err)
	}
	var saved activeCheck
	if _, err := readState(w.root, "active.json", &saved); err != nil {
		t.Fatal(err)
	}
	reply.Profiles = nil
	if err := w.acceptReply(time.Now(), testInstance, reply); err != nil {
		t.Fatal(err)
	}
	if w.admit(task, true) == nil || w.admit(saved.Task, false) != nil {
		t.Fatal("replaced work revision")
	}
	task.Dispatch.Backends = []string{"nvdec-nvenc"}
	if w.admit(task, false) == nil {
		t.Fatal("silent backend substitution")
	}
}

func TestManualIntakeClaimPayload(t *testing.T) {
	w := testNodeWork(t, "legacy")
	if err := w.node.change("manual", 1); err != nil {
		t.Fatal(err)
	}
	api := testAPI(t, func(out http.ResponseWriter, r *http.Request) {
		var v map[string]any
		if json.NewDecoder(r.Body).Decode(&v) != nil || v["automatic_encoding"] != nil || v["assessments"] != nil || v["profiles"] == nil {
			t.Error(fmt.Sprint(v))
		}
		out.WriteHeader(204)
	})
	api.assessments, api.outputs, api.autoEncodes = true, true, true
	if _, _, _, err := w.requestLease(t.Context(), api, 1024); err != nil {
		t.Fatal(err)
	}
	if !api.autoEncodes {
		t.Fatal("changed API capability")
	}
	if _, err := w.root.Stat(identityFile); !os.IsNotExist(err) {
		t.Fatal("unexpected registration")
	}
}

// Server 6/7 removes media.verification.worker from the capability list
// before the disabled worker can post its next heartbeat.
func TestBoundNodeCapabilityWithdrawal(t *testing.T) {
	for _, protocol := range []string{"managed", "observe"} {
		t.Run(protocol, func(t *testing.T) {
			w := testNodeWork(t, protocol)
			n := w.node
			ready := allowedReply(n)
			const (
				withdrawn int32 = iota
				missing
				nullList
				invalidItem
				noProtocol
				enabled
				otherInstance
			)
			var step, posts atomic.Int32
			client := testAPI(t, func(resp http.ResponseWriter, req *http.Request) {
				if strings.HasSuffix(req.URL.Path, "/capabilities") {
					doc := map[string]any{"api_version": 1, "instance_id": testInstance}
					switch step.Load() {
					case withdrawn:
						doc["capabilities"] = []string{}
					case missing:
						// Missing field: not an explicit withdrawal.
					case nullList:
						doc["capabilities"] = nil
					case invalidItem:
						doc["capabilities"] = []any{nil}
					case noProtocol:
						doc["capabilities"] = []string{"media.verification.worker"}
					case enabled:
						doc["capabilities"] = []string{"media.verification.worker", nodeCapability}
					case otherInstance:
						doc["instance_id"] = strings.Repeat("e", 32)
						doc["capabilities"] = []string{}
					}
					json.NewEncoder(resp).Encode(doc)
					return
				}
				if !strings.HasSuffix(req.URL.Path, nodeRoute) || step.Load() != enabled {
					t.Error("unexpected request", req.URL.Path)
				}
				posts.Add(1)
				json.NewEncoder(resp).Encode(ready)
			})
			ctx := t.Context()
			w.beat(ctx, client)
			if s := n.state(time.Now()); s.State != "waiting" || s.Reason != "worker_capability_missing" {
				t.Fatalf("unbound worker: %+v", s)
			}
			step.Store(enabled)
			w.beat(ctx, client)
			live, detach, err := n.attach(ctx, testInstance)
			if err != nil {
				t.Fatal(err)
			}
			defer detach()
			for _, invalid := range []int32{missing, nullList, invalidItem, noProtocol} {
				step.Store(invalid)
				w.beat(ctx, client)
				if n.canStart("verification") || live.Err() != nil || n.state(time.Now()).State != "waiting" {
					t.Fatalf("unexpected revocation on incomplete negotiation %d", invalid)
				}
			}
			step.Store(withdrawn)
			w.beat(ctx, client)
			if s := n.state(time.Now()); s.State != "disabled" || s.Reason != "node_disabled" || codeOf(context.Cause(live)) != "node_disabled" || posts.Load() != 1 {
				t.Fatalf("withdrawal did not stop the active attempt: %+v", s)
			}
			step.Store(enabled)
			w.beat(ctx, client)
			if !n.canStart("verification") || !n.owns(testNode) || live.Err() == nil || posts.Load() != 2 {
				t.Fatal("must recover the binding without reviving cancelled work")
			}
			step.Store(otherInstance)
			w.beat(ctx, client)
			if s := n.state(time.Now()); s.Reason != "node_identity_mismatch" {
				t.Fatalf("foreign instance: %+v", s)
			}
		})
	}
}
