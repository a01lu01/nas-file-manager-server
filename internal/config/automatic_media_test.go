package config

import (
	"strings"
	"testing"
)

func TestAutomaticMediaRequiresExplicitRootAndProfile(t *testing.T) {
	cfg := testConfig(t.TempDir())
	cfg.FileMonitoring = &FileMonitoring{Roots: []MonitorRoot{{RootID: "test", Path: cfg.Roots[0].Path,
		AutomaticMedia: &AutomaticMedia{Directory: "录像", MinBytes: 1, SkipBitrateBPS: 2_000_000,
			Profile: MediaEncodingProfile{Name: "course-avc", Revision: strings.Repeat("b", 64)}},
	}}}
	cfg.FileMonitoring.Defaults()
	if err := cfg.Validate(); err == nil {
		t.Fatal("assessment scope enabled without any worker")
	}
	cfg.Principals = append(cfg.Principals, Principal{ID: "media", Kind: "worker", KeySHA256: KeyHash("fixture-secret"), Enabled: true})
	cfg.MediaVerification = &MediaVerification{Workers: []MediaVerificationWorker{{PrincipalID: "media", RootIDs: []string{"test"}}}}
	if err := cfg.Validate(); err != nil {
		t.Fatal(err)
	}
	rule := cfg.FileMonitoring.AutomaticMediaFor("test")
	if !rule.Includes("录像/课程.MOV", 1) || rule.Includes("录像备份/课程.MOV", 1) {
		t.Fatal("wrong directory boundary")
	}
	copied := cfg.Snapshot()
	copied.FileMonitoring.Roots[0].AutomaticMedia.Directory = "../outside"
	if err := copied.Validate(); err == nil || !rule.Includes("录像/课程.MOV", 1) {
		t.Fatal("invalid prefix or shared config mutation", err)
	}
}
