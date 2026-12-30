package server

import (
	"encoding/json"
	"github.com/a01lu01/nas-file-manager-server/internal/store"
	"testing"
)

func TestDispatchTargetBinding(t *testing.T) {
	f, h, p := nodeFixture(t)
	nodeCall(t, f, centerURL, f.adminKey, mediaChange{Op: "preset", Revision: "initial", Profile: p}, 200, nil)
	h.HEIF = true
	var reply nodeReply
	if json.Unmarshal(nodeCall(t, f, nodeURL, f.workerKey, h, 200, nil), &reply) != nil || reply.NodeID == "" {
		t.Fatal("heartbeat")
	}
	id := reply.NodeID
	choices := f.app.dispatchNodes("test")
	if len(choices) != 1 || !choices[0].Online || !f.app.validDispatch("test", []string{id}, "heif", p.MediaEncodingProfile) || f.app.validDispatch("wrong", []string{id}, "heif", p.MediaEncodingProfile) || f.app.validDispatch("test", []string{id, id}, "heif", p.MediaEncodingProfile) {
		t.Fatalf("invalid targets %+v", choices)
	}
	check := store.MediaCheck{Inputs: store.MediaCheckInputs{TargetBindings: "other," + id}}
	if targetsMatch(check, nodePolicy{}) || targetsMatch(check, nodePolicy{Mode: "managed", ID: "other2"}) || !targetsMatch(check, nodePolicy{Mode: "managed", ID: id}) || !targetsMatch(store.MediaCheck{}, nodePolicy{}) {
		t.Fatal("wrong worker")
	}
	task := store.MediaSummary{Bindings: []string{id}, State: "queued", Kind: "heif"}
	if waitingForTarget(task, choices) || !waitingForTarget(task, nil) {
		t.Fatal("not respecting target availability")
	}
	choices[0].Online = false
	if !waitingForTarget(task, choices) {
		t.Fatal("offline")
	}
}
