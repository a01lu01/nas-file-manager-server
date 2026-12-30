package server

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/a01lu01/nas-file-manager-server/internal/config"
	"github.com/a01lu01/nas-file-manager-server/internal/store"
)

func TestRemoveNodeWithVideoAndImageLeases(t *testing.T) {
	f, h, p := nodeFixture(t)
	s := f.app
	ctx := t.Context()
	var reply nodeReply
	if e := json.Unmarshal(nodeCall(t, f, nodeURL, f.workerKey, h, 200, nil), &reply); e != nil {
		t.Fatal(e)
	}
	h.NodeID = reply.NodeID
	headers := map[string]string{"X-NFM-Node-ID": reply.NodeID, "X-NFM-Work-Bytes": "100000"}
	rev := func() string { return s.fleet.registry.Load().Revision }
	remove := func(revision string, confirm bool, status int) string {
		return string(nodeCall(t, f, centerURL, f.adminKey, mediaChange{Op: "remove", ID: "worker", Revision: revision, Confirm: confirm}, status, nil))
	}
	remove("initial", true, 409)
	remove(rev(), false, 400)
	nodeCall(t, f, centerURL, f.key, mediaChange{Op: "remove", ID: "worker", Revision: rev(), Confirm: true}, 403, nil)
	now := time.Now().UnixMilli()
	image := store.GalleryDerivative{ID: store.ID(), RootID: "test", Owner: "admin", Path: "image.jpg", Variant: "cover", Size: 100}
	if _, err := s.store.QueueGalleryDerivative(ctx, image, now); err != nil {
		t.Fatal(err)
	}
	d, err := s.store.ClaimGalleryDerivative(ctx, "worker", []string{"test"}, now, now+60000)
	if err != nil {
		t.Fatal(err)
	}
	rule := config.AutomaticMedia{Directory: ".", MinBytes: 1, SkipBitrateBPS: 10000, Profile: p.MediaEncodingProfile}
	state := store.MonitorState{RootID: "test", Revision: "rev", RunID: "run"}
	cfg := config.FileMonitoring{Roots: []config.MonitorRoot{{RootID: "test", AutomaticMedia: &rule}}}
	cfg.Defaults()
	candidate := store.MonitorCandidate{ID: store.ID() + store.ID(), RootID: "test", Revision: "rev", Identity: "video", Version: strings.Repeat("a", 64), Path: "new.mov", Signal: "closed", SizeBytes: 100, State: "awaiting_verification", ObservedMS: now}
	if _, err = s.store.SaveMonitorBatch(ctx, state, []store.MonitorCandidate{candidate}, nil, cfg); err != nil {
		t.Fatal(err)
	}
	scope := store.MediaAssessmentScope{RootID: "test", RootRevision: "rev", RuleRevision: rule.Revision(), Rule: rule}
	job, err := s.store.ClaimNewMediaAssessment(ctx, "worker", 1, []store.MediaAssessmentScope{scope}, now, now+60000)
	if err != nil || job.ID == "" {
		t.Fatal(err, job)
	}
	prior := rev()
	response := remove(prior, true, 200)
	if !strings.Contains(response, `"state":"draining"`) || !strings.Contains(response, `"active_tasks":2`) {
		t.Fatal(response)
	}
	remove(prior, true, 409)
	nodeCall(t, f, centerURL, f.adminKey, mediaChange{Op: "policy", ID: "worker", Revision: rev()}, 409, nil)
	nodeCall(t, f, "media-checks/claim", f.workerKey, struct{}{}, 204, headers)
	if v := string(nodeCall(t, f, nodeURL, f.workerKey, h, 200, nil)); !strings.Contains(v, `"state":"paused"`) {
		t.Fatal(v)
	}
	if err = s.store.FinishGalleryDerivative(ctx, d, "failed", 0, 0, nil, now+1); err != nil {
		t.Fatal(err)
	}
	if _, err = s.store.RenewMediaCheck(ctx, job.ID, "worker", job.AttemptID, now+1, now+120000); err != nil {
		t.Fatal(err)
	}
	center := func() []nodeView {
		var data struct{ Nodes []nodeView }
		if err := json.Unmarshal(nodeCall(t, f, centerURL, f.adminKey, nil, 200, nil), &data); err != nil {
			t.Fatal(err)
		}
		return data.Nodes
	}
	if nodes := center(); len(nodes) != 1 || !nodes[0].Draining || nodes[0].ActiveTasks != 1 || nodes[0].Available {
		t.Fatal(nodes)
	}
	if err = s.store.YieldMediaCheck(ctx, job.ID, "worker", job.AttemptID, now+2); err != nil {
		t.Fatal(err)
	}
	if nodes := center(); len(nodes) != 1 || !nodes[0].Draining || nodes[0].ActiveTasks != 0 {
		t.Fatal(nodes)
	}
	if v := remove(rev(), true, 200); !strings.Contains(v, `"state":"removed"`) {
		t.Fatal(v)
	}
	if len(center()) != 0 {
		t.Fatal("node was kept")
	}
	nodeCall(t, f, nodeURL, f.workerKey, h, 401, nil)
	nodeCall(t, f, "media-checks/claim", f.workerKey, struct{}{}, 401, headers)
	s.fleet.mu.Lock()
	err = s.loadFleet()
	s.fleet.mu.Unlock()
	if err != nil || len(center()) != 0 {
		t.Fatal("static node returned", err)
	}
	nodeCall(t, f, nodeURL, f.workerKey, h, 401, nil)
	if history, e := s.store.MediaQueue(ctx, job.ID); e != nil || len(history) != 1 {
		t.Fatal(history, e)
	}
	// The same installation can pair with a new credential.
	var reg map[string]string
	policy := nodePolicy{Mode: "managed", State: "ready", Roots: []string{"test"}, Allow: []string{"preview"}}
	if err = json.Unmarshal(nodeCall(t, f, centerURL, f.adminKey, mediaChange{Op: "register", Policy: policy, Revision: rev()}, 200, nil), &reg); err != nil {
		t.Fatal(err)
	}
	h.NodeID = ""
	nodeCall(t, f, nodeURL, reg["key"], h, 200, nil)
	if len(center()) != 1 {
		t.Fatal("fresh registration failed")
	}
}

func TestRemoveUnpairedNodeLeavesOtherWorkersEnabled(t *testing.T) {
	f, h, _ := nodeFixture(t)
	var reg map[string]string
	p := nodePolicy{Mode: "managed", State: "ready", Roots: []string{"test"}, Allow: []string{"preview"}}
	if err := json.Unmarshal(nodeCall(t, f, centerURL, f.adminKey, mediaChange{Op: "register", Policy: p, Revision: "initial"}, 200, nil), &reg); err != nil {
		t.Fatal(err)
	}
	nodeCall(t, f, centerURL, f.adminKey, mediaChange{Op: "remove", ID: reg["id"], Revision: reg["revision"], Confirm: true}, 200, nil)
	nodeCall(t, f, nodeURL, reg["key"], h, 401, nil)
	nodeCall(t, f, nodeURL, f.workerKey, h, 200, nil)
	if _, ok := f.app.configuredWorker(reg["id"]); ok {
		t.Fatal("dynamic node was kept")
	}
}
