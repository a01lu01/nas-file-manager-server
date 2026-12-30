package config

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestMedia029NamingAndKeywordScope(t *testing.T) {
	r := AutomaticMedia{Directory: ".", MinBytes: 1, Exclude: "-old", ExcludeTerms: "样片, TEST , ,", OutputSuffix: "·已处理"}
	for _, n := range []string{"目录/课程_压缩 (1).mp4", "课程-Compressed.mp4", "课 · NFM (88).mp4", "课·已处理 (1).mp4", "课-OLD.mov", "XteSt01.mp4", "课程样片A.MOV"} {
		if r.AcceptName(n) {
			t.Errorf("accepted %q", n)
		}
	}
	for _, n := range []string{"课程_1.mp4", "课-1.mov", "课 (1).mp4", "样片/正常.mp4", "课程-old-2.mp4", "原片.mp4", "课_压缩-2.mp4"} {
		if !r.AcceptName(n) {
			t.Errorf("rejected %q", n)
		}
	}
	r.ExcludeTerms = "mp4"
	if !r.AcceptName("mp4/课程.MP4") {
		t.Fatal("matched directory or extension")
	}
	r.OutputSuffix = "_1"
	if !r.AcceptName("课程_1.mp4") {
		t.Fatal("generic numbering")
	}
}

func TestMedia029SaveInheritanceAndLimits(t *testing.T) {
	var f MediaFilters
	if err := json.Unmarshal([]byte(`{"plan":{"global":{"save_mode":"directory","save_directory":"out","exclude_terms":"draft","size":{"max_bytes":100}},"folders":[{"root":"a","directory":"in","options":{"auto_save_source":false,"destination":"never"}},{"root":"a","directory":"in/sub","options":{"save_mode":"source","size":{"max_bytes":0},"exclude_terms":""}}]}}`), &f); err != nil {
		t.Fatal(err)
	}
	if !f.Plan.valid() {
		t.Fatal("valid plan")
	}
	for path, want := range map[string]string{"course.mp4": "directory", "in/course.mp4": "stage", "in/sub/course.mp4": "source"} {
		if opt := f.Plan.Resolve("a", path); opt.ResolvedSaveMode() != want {
			t.Fatal(path, opt.ResolvedSaveMode())
		}
	}
	opt := f.Plan.Resolve("a", "in/sub/course.mp4")
	if *opt.Size.MaxBytes != 0 || *opt.ExcludeTerms != "" {
		t.Fatal("lost zero/empty override")
	}
	for _, raw := range []string{`{"save_mode":"publish"}`, `{"save_mode":"directory"}`, `{"save_directory":"../outside"}`, `{"exclude_terms":"bad/path"}`, `{"exclude_terms":"bad\nterm"}`} {
		var p MediaPlan
		if json.Unmarshal([]byte(raw), &p.Global) != nil || p.valid() {
			t.Errorf("invalid option %s", raw)
		}
	}
	value := strings.Repeat("字", 342)
	if (MediaOptions{ExcludeTerms: &value}).valid() {
		t.Fatal("byte limit")
	}
}

func TestMedia029CapacityDefault(t *testing.T) {
	for _, tc := range []struct {
		raw  string
		want int64
	}{{`{"reserve_bytes":1}`, 10 << 30}, {`{"capacity_bytes":123,"reserve_bytes":1}`, 123}, {`{"capacity_bytes":0,"reserve_bytes":1}`, 0}} {
		var cfg MediaOutputStorage
		if err := json.Unmarshal([]byte(tc.raw), &cfg); err != nil || cfg.CapacityBytes != tc.want {
			t.Fatal(tc, err, cfg)
		}
	}
	var cfg MediaOutputStorage
	if json.Unmarshal([]byte(`{"typo":1}`), &cfg) == nil {
		t.Fatal("unknown field")
	}
}
