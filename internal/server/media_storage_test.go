package server

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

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
