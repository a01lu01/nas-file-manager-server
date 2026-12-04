package main

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

func TestEncodingRequiresAnExplicitConfiguredProfile(t *testing.T) {
	write := func(profiles string) string {
		name := filepath.Join(t.TempDir(), "config.json")
		content := `{"tool_version":"6.1.1","cpu_list":"0-3","decode_threads":4` + profiles + `}`
		if err := os.WriteFile(name, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		return name
	}
	settings, err := readSettings(write(""))
	if err != nil || len(settings.profileReferences()) != 0 {
		t.Fatal(settings, err)
	}
	if _, err := settings.selectProfile(""); codeOf(err) != "encoding_profile_required" {
		t.Fatal(err)
	}
	if _, err := settings.selectProfile("trial-avc"); codeOf(err) != "encoding_profile_unavailable" {
		t.Fatal(err)
	}
	next, err := readSettings(write(`,"encoding_profiles":{"trial-avc":{"encoder":"libx264","preset":"fast","crf":24}}`))
	if err != nil {
		t.Fatal(err)
	}
	selected, err := next.selectProfile("trial-avc")
	if err != nil || selected.Settings.Threads != 4 || *selected.Settings.CRF != 24 || !hexToken(selected.Revision, 64) {
		t.Fatal(selected, err)
	}
	oldJSON := `{"encoder":"libx264","preset":"fast","crf":24,"threads":4}`
	if selected.Revision != fmt.Sprintf("%x", sha256.Sum256([]byte(oldJSON))) {
		t.Fatal("legacy profile digest changed", selected)
	}
	changed, err := readSettings(write(`,"encoding_profiles":{"trial-avc":{"encoder":"libx264","preset":"medium","crf":23,"threads":2}}`))
	if err != nil {
		t.Fatal(err)
	}
	other, err := changed.selectProfile("trial-avc")
	if err != nil || selected.Revision == other.Revision || other.Settings.Threads != 2 || other.Settings.Preset != "medium" {
		t.Fatal(other, err)
	}
	course, err := readSettings(write(`,"encoding_profiles":{"course-avc":{"encoder":"libx264","preset":"fast","crf":27,"max_short_edge":1080,"max_fps":30,"keyframe_interval_seconds":2}}`))
	if err != nil {
		t.Fatal(err)
	}
	configured, err := course.selectProfile("course-avc")
	if err != nil || configured.Settings.MaxShortEdge != 1080 || configured.Settings.MaxFPS != 30 ||
		configured.Settings.KeyframeSeconds != 2 || *configured.Settings.CRF != 27 {
		t.Fatal(configured, err)
	}
	previousSettings, err := json.Marshal(configured.Settings)
	if err != nil || configured.Revision == fmt.Sprintf("%x", sha256.Sum256(previousSettings)) {
		t.Fatal("the frame limit must pin the selection rule", err)
	}
	withoutLimits := configured.Settings
	withoutLimits.MaxFPS, withoutLimits.MaxShortEdge, withoutLimits.KeyframeSeconds = 0, 0, 0
	course.EncodingProfiles["course-avc"] = withoutLimits
	unbounded, err := course.selectProfile("course-avc")
	if err != nil || configured.Revision == unbounded.Revision {
		t.Fatal("encoding limits must change the profile revision", err)
	}
	for _, profile := range []string{
		`{"encoder":"libx264","preset":"fast"}`,
		`{"encoder":"libx264","preset":"fast","crf":52}`,
		`{"encoder":"libx264","preset":"fast","crf":24,"threads":5}`,
		`{"encoder":"libx264","preset":"-i","crf":24}`,
		`{"encoder":"h264_nvenc","preset":"fast","crf":24}`,
		`{"encoder":"libx264","preset":"fast","crf":27,"max_short_edge":1081}`,
		`{"encoder":"libx264","preset":"fast","crf":27,"max_short_edge":-2}`,
		`{"encoder":"libx264","preset":"fast","crf":27,"max_fps":241}`,
		`{"encoder":"libx264","preset":"fast","crf":27,"keyframe_interval_seconds":-1}`,
	} {
		if _, err := readSettings(write(`,"encoding_profiles":{"invalid":` + profile + `}`)); codeOf(err) != "encoding_profiles_invalid" {
			t.Fatal(profile, err)
		}
	}
	if _, err := readSettings(write(`,"encoding_profiles":{"invalid":{"encoder":"libx264","preset":"fast","crf":24,"unrecognized":true}}`)); codeOf(err) != "config_invalid" {
		t.Fatal(err)
	}
}
