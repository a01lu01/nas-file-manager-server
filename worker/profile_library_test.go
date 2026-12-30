package main

import (
	"os"
	"strings"
	"sync"
	"testing"
)

func profileWork(t *testing.T) *workArea {
	w, _ := testWork(t, sampleLease())
	q := 27
	w.c.CPUList = "0-3"
	w.c.EncodingProfiles = map[string]encodingProfile{"course": {Encoder: "libx264", Preset: "fast", CRF: &q, Threads: 4, MaxShortEdge: 1080, MaxFPS: 30}}
	w.library = loadLibrary(w.root, w.c)
	return w
}
func TestProfilePinsOldAndNewRevisions(t *testing.T) {
	w := profileWork(t)
	old := w.library.list()[0]
	edit := profileEdit{Name: old.Name, Base: old.Revision, Settings: old.Settings}
	v := 29
	edit.Settings.CRF = &v
	supported := []string{"libx264"}
	saved, err := w.library.save(edit, supported)
	if err != nil || saved.Revision == old.Revision {
		t.Fatal(saved, err)
	}
	again, err := w.library.save(edit, supported)
	if err != nil || again.Revision != saved.Revision {
		t.Fatal(again, err)
	}
	edit.Settings.Preset = "slow"
	if _, err = w.library.save(edit, supported); codeOf(err) != "profile_stale" {
		t.Fatal(err)
	}
	w.library = loadLibrary(w.root, w.c)
	if len(w.profileRefs()) != 2 {
		t.Fatal(w.profileRefs())
	}
	for _, expected := range []selectedProfile{old, saved} {
		got, err := w.boundProfile(expected.profileReference)
		if err != nil || *got.Settings.CRF != *expected.Settings.CRF {
			t.Fatal(got, err)
		}
	}
	if _, err := w.boundProfile(profileReference{"course", strings.Repeat("a", 64)}); err == nil {
		t.Fatal("unknown revision")
	}
}
func TestProfileLimitsAndRecovery(t *testing.T) {
	w := profileWork(t)
	enc := parseEncoders(" V....D libx264 AVC\n V..... libx264rgb\n V....D h264_nvenc\n A....D libx265\n")
	if len(enc) != 1 || enc[0] != "libx264" {
		t.Fatal(enc)
	}
	edit := profileEdit{Name: "more", Settings: w.library.list()[0].Settings}
	invalid := edit
	invalid.Settings.MaxShortEdge = 719
	if _, err := w.library.save(invalid, enc); codeOf(err) != "profile_invalid" {
		t.Fatal(err)
	}
	if _, err := w.library.save(edit, nil); codeOf(err) != "encoder_unavailable" {
		t.Fatal(err)
	}
	var g sync.WaitGroup
	for range 6 {
		g.Go(func() {
			if _, err := w.library.save(edit, enc); err != nil {
				t.Error(err)
			}
		})
	}
	g.Wait()
	if len(w.profileRefs()) != 2 {
		t.Fatal("double submit")
	}
	for i := 2; i < profileLimit; i++ {
		edit.Name = strings.Repeat("a", i)
		if _, err := w.library.save(edit, enc); err != nil {
			t.Fatal(err)
		}
	}
	edit.Name = "full"
	if _, err := w.library.save(edit, enc); codeOf(err) != "profile_limit" {
		t.Fatal(err)
	}
	if err := os.WriteFile(w.root.Name()+"/"+profilesFile, []byte("broken"), 0600); err != nil {
		t.Fatal(err)
	}
	w.library = loadLibrary(w.root, w.c)
	if len(w.profileRefs()) != 1 || !w.library.broken {
		t.Fatal("damaged sidecar")
	}
	if _, err := w.library.save(edit, enc); codeOf(err) != "profile_storage" {
		t.Fatal(err)
	}
}
