package config

import (
	"path/filepath"
	"slices"
	"testing"
)

func TestVideoRegistrationPerRootAndLiteralSuffixes(t *testing.T) {
	cfg := testConfig(t.TempDir())
	rules := &VideoRegistration{OutputSuffixes: []string{"_压缩", "-1", "_1"}}
	cfg.FileMonitoring = &FileMonitoring{
		Roots: []MonitorRoot{{RootID: "test", Path: cfg.Roots[0].Path, VideoRegistration: rules}},
	}
	cfg.FileMonitoring.Defaults()
	if err := cfg.Validate(); err != nil {
		t.Fatal(err)
	}
	copied := cfg.Snapshot().FileMonitoring
	rules.OutputSuffixes[0] = "-压缩"
	if got := copied.VideoRegistrationFor("test").SourceStems("培训/课程-1_压缩.Mp4"); !slices.Equal(got, []string{"培训/课程-1_压缩", "培训/课程-1"}) {
		t.Fatal("rules must be copied and applied once", got)
	}
	if got := rules.SourceStems("培训/..mp4"); !slices.Equal(got, []string{"培训/."}) {
		t.Fatal("literal stem must stay in the same directory", got)
	}
	if got := (&VideoRegistration{}).SourceStems("lesson.mp4"); !slices.Equal(got, []string{"lesson"}) {
		t.Fatal("empty rule list must retain same-stem matching", got)
	}
	if copied.VideoRegistrationFor("other") != nil || rules.SourceStems("source.mov") != nil {
		t.Fatal("rules must belong to the selected share and apply to MP4 outputs")
	}
	for _, suffixes := range [][]string{{""}, {" "}, {"a/b"}, {"a\\b"}, {"\x00"}, {"-1", "-1"}} {
		rules.OutputSuffixes = suffixes
		if err := cfg.Validate(); err == nil || err.Error() != "config_invalid_video_output_suffix" {
			t.Fatalf("accepted invalid suffixes %q: %v", suffixes, err)
		}
	}
	for _, name := range []string{"no-extension", "course.mp4.uploading", "img.jpg", ".mp4"} {
		if extension := RecordingExtension(name); extension != "" {
			t.Fatalf("unexpected recording extension for %q: %q", name, extension)
		}
	}
}

func TestScopedWatchAndOutputDirectoryConfiguration(t *testing.T) {
	cfg := nasConfig(t)
	base := t.TempDir()
	cfg.FileMonitoring = &FileMonitoring{
		Roots: []MonitorRoot{{
			RootID: "test", OnDemand: true,
			WatchDirectories: []WatchDirectory{
				{Prefix: "原片", Path: filepath.Join(base, "source")},
				{Prefix: "成品", Path: filepath.Join(base, "output")},
			},
			VideoRegistration: &VideoRegistration{
				OutputSuffixes:    []string{"_压缩"},
				OutputDirectories: []VideoOutputDirectory{{SourceDirectory: "原片", OutputDirectory: "成品"}},
			},
		}},
	}
	cfg.FileMonitoring.Defaults()
	if err := cfg.Validate(); err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name string
		edit func(*MonitorRoot)
	}{
		{"whole share", func(root *MonitorRoot) { root.WatchDirectories[0].Prefix = "." }},
		{"nested scope", func(root *MonitorRoot) { root.WatchDirectories[1].Prefix = "原片/子目录" }},
		{"same mount", func(root *MonitorRoot) { root.WatchDirectories[1].Path = root.WatchDirectories[0].Path }},
		{"absolute output", func(root *MonitorRoot) { root.VideoRegistration.OutputDirectories[0].OutputDirectory = "/成品" }},
		{"parent traversal", func(root *MonitorRoot) {
			root.VideoRegistration.OutputDirectories[0].SourceDirectory = "原片/../其他"
		}},
		{"private output", func(root *MonitorRoot) {
			root.VideoRegistration.OutputDirectories[0].OutputDirectory = "成品/.nfm-internal"
		}},
		{"duplicate output", func(root *MonitorRoot) {
			root.VideoRegistration.OutputDirectories = append(root.VideoRegistration.OutputDirectories, VideoOutputDirectory{
				SourceDirectory: "其他", OutputDirectory: "成品",
			})
		}},
		{"non SMB observation", func(root *MonitorRoot) { root.OnDemand = false }},
		{"missing registration", func(root *MonitorRoot) { root.VideoRegistration = nil }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			snapshot := cfg.Snapshot()
			tt.edit(&snapshot.FileMonitoring.Roots[0])
			if err := snapshot.Validate(); err == nil {
				t.Fatal("invalid watch or output configuration accepted")
			}
		})
	}
	root := cfg.FileMonitoring.Roots[0]
	if root.WatchDirectories[0].Prefix != "原片" || root.VideoRegistration.OutputDirectories[0].SourceDirectory != "原片" {
		t.Fatal("editing a snapshot changed the running policy")
	}
	want := []string{"成品/课程_压缩", "成品/课程", "原片/课程_压缩", "原片/课程"}
	if got := root.VideoRegistration.SourceStems("成品/课程_压缩.MP4"); !slices.Equal(got, want) {
		t.Fatal("unexpected cross-directory matches", got)
	}
	want = []string{"成品/其他/课程_压缩", "成品/其他/课程"}
	if got := root.VideoRegistration.SourceStems("成品/其他/课程_压缩.mp4"); !slices.Equal(got, want) {
		t.Fatal("extended the rule to a different directory", got)
	}
}

func TestAutomaticVideoReplacementNeedsExplicitWatchedDirectories(t *testing.T) {
	cfg := nasConfig(t)
	cfg.VideoSharing = &VideoSharing{RootIDs: []string{"test"}}
	root := MonitorRoot{
		RootID: "test", OnDemand: true,
		WatchDirectories: []WatchDirectory{
			{Prefix: "原片", Path: filepath.Join(t.TempDir(), "original")},
			{Prefix: "成品", Path: filepath.Join(t.TempDir(), "output")},
		},
		VideoRegistration: &VideoRegistration{
			OutputSuffixes: []string{"_压缩"},
			AutomaticReplacements: []VideoOutputDirectory{
				{SourceDirectory: "原片", OutputDirectory: "原片"},
				{SourceDirectory: "原片", OutputDirectory: "成品"},
			},
		},
	}
	cfg.FileMonitoring = &FileMonitoring{Roots: []MonitorRoot{root}}
	cfg.FileMonitoring.Defaults()
	if err := cfg.Validate(); err != nil {
		t.Fatal(err)
	}
	local, mapped := root.VideoRegistration.AutomaticOutputStems("原片/课.mov")
	if !slices.Equal(local, []string{"原片/课", "原片/课_压缩"}) || !slices.Equal(mapped, []string{"成品/课", "成品/课_压缩"}) {
		t.Fatal(local, mapped)
	}
	local, mapped = root.VideoRegistration.AutomaticOutputStems("原片归档/课.mov")
	if len(local)+len(mapped) != 0 {
		t.Fatal("matched a prefix outside the rule", local, mapped)
	}
	snapshot := cfg.Snapshot()
	snapshot.FileMonitoring.Roots[0].VideoRegistration.AutomaticReplacements[1].OutputDirectory = "普通目录"
	if err := snapshot.Validate(); err == nil {
		t.Fatal("allowed automatic replacement outside the monitored directory")
	}
	if err := cfg.Validate(); err != nil {
		t.Fatal("snapshot changed the original rule", err)
	}
}
