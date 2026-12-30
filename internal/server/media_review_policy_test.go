package server

import (
	"fmt"
	"testing"

	"github.com/a01lu01/nas-file-manager-server/internal/config"
)

func TestReviewPolicies023(t *testing.T) {
	on, off, min := true, false, 15
	o := config.MediaOptions{Saving: &on, Minimum: &min}
	for _, row := range []struct {
		src, out int64
		low      bool
	}{{100, 85, false}, {1000, 851, true}, {100, 84, false}, {101, 86, true}, {0, 100, true}, {1 << 62, 1 << 62, true}} {
		if belowMinimum(o, row.src, row.out) != row.low {
			t.Fatal(row)
		}
	}
	suffix, dest, mail := "_small", "output", "review@example.org"
	o.Naming, o.Destination, o.Suffix, o.Notify, o.To, o.NotifyOnlyIssues = &on, &dest, &suffix, &on, &mail, &on
	if name, dir := suggestedOutput(o, "x/Film.MOV"); name != "Film_small.mp4" || dir != "output" {
		t.Fatal(name, dir)
	}
	s := &Server{}
	if s.reviewRecipient(o, true) != "" {
		t.Fatal("notification enabled without an SMTP transport")
	}
	s.config.SMTP = &config.SMTP{Address: "smtp.example.invalid:465", From: "sender@example.invalid", ImplicitTLS: true}
	if s.reviewRecipient(o, false) != "" || s.reviewRecipient(o, true) != mail {
		t.Fatal("notification filter")
	}
	o.Notify = &off
	if s.reviewRecipient(o, true) != "" {
		t.Fatal("disabled")
	}
	p := config.MediaPlan{Global: config.MediaOptions{Cleanup: &on}}
	p.CleanupEpoch = cleanupEpoch(&p, nil)
	if cleanupEpoch(&p, &p) != p.CleanupEpoch || p.CleanupEpoch == "" {
		t.Fatal("stable cleanup")
	}
	q := config.MediaPlan{Global: config.MediaOptions{Cleanup: &off}}
	q.CleanupEpoch = cleanupEpoch(&q, &p)
	if cleanupEpoch(&p, &q) == p.CleanupEpoch {
		t.Fatal("retroactive cleanup")
	}
}
func TestAutomaticFilterRecognizesSuggestedOutput(t *testing.T) {
	naming, custom := true, "_交付"
	opts := config.MediaOptions{Naming: &naming, Suffix: &custom}
	defaultName, _ := suggestedOutput(config.MediaOptions{}, "课程.mov")
	customName, _ := suggestedOutput(opts, "课程.mov")
	if defaultName != "课程 · NFM.mp4" || customName != "课程_交付.mp4" {
		t.Fatal(defaultName, customName)
	}
	for _, disabled := range []bool{false, true} {
		rule := config.AutomaticMedia{NoCommonSuffixes: disabled}
		opts.Apply(&rule)
		for _, name := range []string{defaultName, "课程 · NFM (1).mp4", "课程 · nfm.MP4", customName} {
			if reason := rule.NameExclusion(name); reason != "output" {
				t.Errorf("disabled=%t, %q classified as %q, want output", disabled, name, reason)
			}
		}
		if rule.AcceptName("课程_压缩.mp4") != disabled || !rule.AcceptName("课程 (1).mp4") {
			t.Errorf("unexpected supplemental or numbering match, disabled=%t", disabled)
		}
	}
}

func TestMediaPageAcrossRoots023(t *testing.T) {
	p := mediaPage{limit: 40, seen: map[string]bool{}, search: "film"}
	for i := 0; i < 310; i++ {
		v := automaticMediaView{RootID: fmt.Sprint(i % 2), Path: "Film.MOV", OutputBytes: 1, mediaCheckView: mediaCheckView{ID: fmt.Sprintf("%03d", i), UpdatedMS: int64(i / 2)}}
		if i%10 == 0 {
			v.Path = "Other.mov"
		}
		p.add(v)
		p.add(v)
	}
	p.sort()
	if len(p.items) != 40 || p.total != 279 || p.pending != 310 || p.items[0].ID != "309" || p.items[1].ID != "308" {
		t.Fatal(p.total, p.pending)
	}
}
