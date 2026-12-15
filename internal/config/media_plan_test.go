package config

import (
	"strings"
	"testing"
)

func TestMediaPlansAndBoundaries(t *testing.T) {
	on, off := true, false
	min, max := int64(9), int64(0)
	p := &MediaPlan{Global: MediaOptions{History: &on, Size: &MediaFilter{MinBytes: &min}}, Folders: []FolderPlan{
		{Root: "r", Directory: "course/child", Options: MediaOptions{Early: &on, Size: &MediaFilter{MaxBytes: &max}}},
		{Root: "r", Directory: "course", Options: MediaOptions{History: &off}},
	}}
	v := p.Resolve("r", "course/child/a.mov")
	if !p.valid() || Flag(v.History) || !Flag(v.Early) || *v.Size.MaxBytes != 0 || *v.Size.MinBytes != 9 || !Flag(p.Resolve("r", "course2").History) || !Flag(p.Resolve("else", "course").History) {
		t.Fatal(v)
	}
	for _, path := range []string{"../x", ".nfm-internal", "x/../z", "/path", "a/", "x/#recycle"} {
		if CleanMediaPath(path) {
			t.Fatal(path)
		}
	}
	p.Folders = append(p.Folders, p.Folders[0])
	if p.valid() {
		t.Fatal("duplicate")
	}
	r := AutomaticMedia{Exclude: "_small,-done", Extension: "mov"}
	if !r.AcceptName("A.MOV") || r.AcceptName("A_SMALL.Mov") || r.AcceptName("A.mp4") {
		t.Fatal(r)
	}
	c := VideoCriteria{MinSeconds: 5, MaxSeconds: 50, Rate: "required", Match: "all", Triggers: 6}
	for _, tt := range []struct {
		ms, rate int64
		fast     bool
		want     string
	}{{5000, 5000, true, "bitrate_filter"}, {4999, 5001, true, "duration_filter"}, {5000, 5001, true, "rule_matched"}, {50000, 5001, false, "rule_not_matched"}} {
		if _, reason := c.Decision(tt.ms, tt.rate, 5000, "hevc", true, tt.fast, true); reason != tt.want {
			t.Fatal(tt, reason)
		}
	}
	c.Match = "any"
	if out, _ := c.Decision(5000, 5001, 5000, "hevc", true, false, false); !strings.HasPrefix(out, "encode") {
		t.Fatal(out)
	}
}
