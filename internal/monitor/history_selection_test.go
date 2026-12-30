package monitor

import (
	"errors"
	"github.com/a01lu01/nas-file-manager-server/internal/config"
	"github.com/a01lu01/nas-file-manager-server/internal/store"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestHistoryScanSelectsOnlyApprovedVersions(t *testing.T) {
	m, dir := testRoot(t)
	c := Controller{roots: map[string]*rootMonitor{"root": m}}
	ctx := t.Context()
	for _, name := range []string{"home/live.MOV", "home/child/movie.mp4", "home/child/movie.mp4.uploading", "home/movie-out.mp4", "home2/outside.mov", "home/child/unknown.txt"} {
		full := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(full), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte("synthetic"), 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(full, time.Now(), time.Now().Add(-time.Hour)); err != nil {
			t.Fatal(err)
		}
	}
	r := config.AutomaticMedia{Directory: ".", Dispatch: "manual", MinBytes: 1, SkipBitrateBPS: 1, Exclude: "-out", Profile: config.MediaEncodingProfile{Name: "demo", Revision: strings.Repeat("a", 64)}}
	s := store.MediaAssessmentScope{RootID: "root", RootRevision: m.state.Revision, Rule: r, RuleRevision: r.Revision(), Policy: &r, ScopeRevision: "scope", ManualOnly: true}
	child := s
	child.Rule.Directory = "home/child"
	child.Rule.Dispatch = "automatic"
	child.RuleRevision = child.Rule.Revision()
	child.Policy = &child.Rule
	s.Children = []string{child.Rule.Directory}
	s.Variants = []store.MediaAssessmentScope{child}
	for _, count := range []int{2, 0} {
		var token string
		for {
			v, err := c.DiscoverHistory(ctx, s, "home", token, false)
			if err != nil {
				t.Fatal(err)
			}
			token = v.Next
			if token == "" {
				if v.Added != count {
					t.Fatal(v)
				}
				break
			}
		}
	}
	e, err := m.store.HistoryPage(ctx, s, "home", "preview", "", 0, false)
	if err != nil || e.Count != 2 || e.ManualConfirm != 2 || e.EncodeCount != 1 || len(e.Groups) != 2 {
		t.Fatal(err, e)
	}
	if _, err := m.store.HistoryPage(ctx, s, "home", "start", e.Proof, 0, false); !errors.Is(err, store.ErrConflict) {
		t.Fatal(err)
	}
	if _, err := m.store.HistoryPage(ctx, s, "home", "start", e.Proof, 0, true); err != nil {
		t.Fatal(err)
	}
	for _, part := range []store.MediaAssessmentScope{s, child} {
		check, err := m.store.ClaimNewMediaAssessment(ctx, "worker", 3, []store.MediaAssessmentScope{part}, 1, 100)
		if err != nil || check.ID == "" || check.Inputs.Assessment.Folder != part.Rule.Directory {
			t.Fatal(err, check.ID, part.Rule.Directory)
		}
	}
}
