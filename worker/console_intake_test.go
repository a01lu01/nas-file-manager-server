package main

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestConsoleManagesOnlyLocalIntakeWhenRegistered(t *testing.T) {
	c := consoleFixture(t)
	w := c.work
	w.c.NodeProtocol = "managed"
	var err error
	w.node, err = newControl(w, []string{"libx264"})
	if err != nil {
		t.Fatal(err)
	}
	r := allowedReply(w.node)
	r.Profiles = w.library.list()
	if err := w.acceptReply(time.Now(), testInstance, r); err != nil {
		t.Fatal(err)
	}
	auth := loginUI(t, c, "")
	callUI(t, c, "POST", "/api/intake", "", `{"mode":"paused","revision":1}`, 401)
	callUI(t, c, "POST", "/api/intake", auth, `{"mode":"auto","revision":1,"other":true}`, 400)
	callUI(t, c, "POST", "/api/intake", auth, `{"mode":"force","revision":1}`, 400)
	callUI(t, c, "POST", "/api/intake", auth, `{"mode":"paused","revision":1}`, 200)
	callUI(t, c, "POST", "/api/intake", auth, `{"mode":"auto","revision":1}`, 409)
	reply := callUI(t, c, "GET", "/api/overview", auth, "", 200)
	var got consoleView
	if err := json.Unmarshal([]byte(reply), &got); err != nil || got.Intake.Mode != "paused" || got.Intake.Revision != 2 || got.Intake.Protocol != "managed" || strings.Contains(reply, testNode) || strings.Contains(reply, w.node.identity.Installation) {
		t.Fatal(reply)
	}
	profiles := callUI(t, c, "GET", "/api/profiles", auth, "", 200)
	if !strings.Contains(profiles, `"remote":true`) || !strings.Contains(profiles, r.Profiles[0].Revision) {
		t.Fatal(profiles)
	}
	callUI(t, c, "POST", "/api/profiles", auth, `{}`, 409)
}
