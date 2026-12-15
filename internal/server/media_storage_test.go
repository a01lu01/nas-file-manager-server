package server

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/a01lu01/nas-file-manager-server/internal/config"
	"github.com/a01lu01/nas-file-manager-server/internal/files"
	"github.com/a01lu01/nas-file-manager-server/internal/store"
)

func TestOutputProtectionAndInterruption(t *testing.T) {
	f := newFixture(t)
	s := f.app
	output, err := openMediaOutputStorage(f.directory)
	if err != nil {
		t.Fatal(err)
	}
	s.mediaOutput = output
	h := store.OutputHold{Task: strings.Repeat("a", 32), Attempt: strings.Repeat("b", 32), CheckState: "cancelled", MediaOutput: store.MediaOutput{State: "receiving", SizeBytes: 7}}
	ctx := t.Context()
	now := time.Now().Add(48 * time.Hour).UnixMilli()
	plan := func(reason string, eligible bool) outputPlan {
		t.Helper()
		p := s.outputPlan(ctx, requestAuth{}, h, now)
		if p.Reason != reason || (p.Proof != "") != eligible {
			t.Fatalf("expected %s, got %#v", reason, p)
		}
		return p
	}
	plan("empty", true)
	path := filepath.Join(output.Config.Path, holdName(h))
	if err = os.WriteFile(path, []byte("123456"), 0600); err != nil {
		t.Fatal(err)
	}
	plan("check", false)
	st, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	fi := files.Describe(st)
	h.Offset = fi.Size
	h.Identity = fi.Identity
	p := plan("partial", true)
	h.Linked = true
	plan("published", false)
	h.Linked = false
	h.Busy = true
	plan("placing", false)
	h.Busy = false
	h.Current = h.Attempt
	h.CheckState = "leased"
	h.Lease = now + 1
	plan("writing", false)
	h.Lease = 0
	h.Offset--
	plan("check", false)
	h.Offset++
	h.SizeBytes = fi.Size
	h.State = "ready"
	h.Version = fi.Version
	plan("check", false)
	h.State = "verified"
	plan("review", false)
	file, code := s.openSealedMediaOutput(store.MediaCheck{ID: h.Task, AttemptID: h.Attempt}, h.MediaOutput)
	if code != "" {
		t.Fatal(code)
	}
	plan("reading", false)
	file.Close()
	file.Close()
	plan("review", false)
	h.SizeBytes++
	h.State = "receiving"
	h.Version = ""
	if err = os.Link(path, path+".other"); err != nil {
		t.Fatal(err)
	}
	plan("check", false)
	if err = os.Rename(path, path+".old"); err != nil {
		t.Fatal(err)
	}
	plan("check", false)
	h.Marker = p.Version
	plan("resume", true)
	if err = os.WriteFile(path, []byte("654321"), 0600); err != nil {
		t.Fatal(err)
	}
	plan("check", false)
	h.Task = "../invalid"
	plan("check", false)
}

func TestPrivateCleanupRequiresFreshAdministratorConfirmation(t *testing.T) {
	f := newFixture(t)
	s := f.app
	r, err := openMediaOutputStorage(f.directory)
	if err != nil {
		t.Fatal(err)
	}
	s.mediaOutput = r
	ctx := t.Context()
	old := time.Now().Add(-48 * time.Hour)
	at := old.UnixMilli()
	rule := config.AutomaticMedia{Directory: ".", Dispatch: "automatic", MinBytes: 1, SkipBitrateBPS: 10000,
		Profile: store.MediaEncodingProfile{Name: "course", Revision: strings.Repeat("d", 64)}}
	state := store.MonitorState{RootID: "test", Revision: "old", RunID: "one"}
	policy := config.FileMonitoring{Roots: []config.MonitorRoot{{RootID: "test", AutomaticMedia: &rule}}}
	policy.Defaults()
	item := store.MonitorCandidate{ID: strings.Repeat("3", 64), RootID: "test", Revision: "old", Identity: "synthetic", Version: strings.Repeat("f", 64), Path: "course.mov", SizeBytes: 50, Signal: "closed", State: "awaiting_verification", ObservedMS: at}
	if _, err = s.store.SaveMonitorBatch(ctx, state, []store.MonitorCandidate{item}, nil, policy); err != nil {
		t.Fatal(err)
	}
	scopes := []store.MediaAssessmentScope{{Rule: rule, RootID: "test", RootRevision: "old", RuleRevision: rule.Revision()}}
	c, err := s.store.ClaimNewMediaAssessment(ctx, "worker", 1, scopes, at, at+100)
	if err != nil || c.ID == "" {
		t.Fatal(c, err)
	}
	out, _, err := s.store.ReserveMediaOutput(ctx, c, 10, strings.Repeat("b", 64), 100, at+1)
	if err != nil {
		t.Fatal(err)
	}
	name := (mediaOutputAccess{check: c}).name()
	file := filepath.Join(r.Config.Path, name)
	if err = os.WriteFile(file, []byte("123456789"), 0600); err != nil {
		t.Fatal(err)
	}
	if err = os.Chtimes(file, old, old); err != nil {
		t.Fatal(err)
	}
	fi, err := r.Stat(name)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.store.AdvanceMediaOutput(ctx, c, out, 9, fi.Identity, "", at+2); err != nil {
		t.Fatal(err)
	}
	if err = s.releaseEmptyHolds(ctx, time.Now().UnixMilli()); err != nil {
		t.Fatal(err)
	}
	preview := func() outputPlan {
		h, e := s.store.OutputHold(ctx, c.ID, c.AttemptID)
		if e != nil {
			t.Fatal(e)
		}
		return s.outputPlan(ctx, requestAuth{}, h, time.Now().UnixMilli())
	}
	p := preview()
	if p.Proof == "" || p.Reason != "partial" {
		t.Fatal(p)
	}
	release := func(key, proof string, confirm bool, want int) {
		t.Helper()
		body, _ := json.Marshal(map[string]any{"task": c.ID, "attempt": c.AttemptID, "proof": proof, "confirm": confirm})
		status, msg, _ := f.request("POST", "/api/v1/admin/media-center/storage", key, string(body), nil)
		if status != want {
			t.Fatal(status, string(msg))
		}
	}
	release(f.key, p.Proof, true, 403)
	release(f.adminKey, p.Proof, false, 400)
	if err = os.Chtimes(file, old, old.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	release(f.adminKey, p.Proof, true, 412)
	next := preview()
	if next.Proof == "" || next.Proof == p.Proof {
		t.Fatal(next)
	}
	release(f.adminKey, next.Proof, true, 200)
	release(f.adminKey, next.Proof, true, 412)
	if _, e := os.Stat(file); !os.IsNotExist(e) {
		t.Fatal("private file not reclaimed", e)
	}
	if u, e := s.store.OutputUsage(ctx); e != nil || u.Count != 0 {
		t.Fatal(u, e)
	}
}
