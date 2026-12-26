package main

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"
)

func testTrace(b *activityBoard, slot string) (context.Context, *attemptTrace) {
	t := &attemptTrace{b: b, slot: slot}
	return context.WithValue(context.Background(), traceKey{}, t), t
}
func TestActivityTracksProgressAndReplay(t *testing.T) {
	l := sampleLease()
	l.Check.TaskNumber = "M1224001-2026"
	w, _ := testWork(t, l)
	b := loadBoard(w.root, "nfm")
	ctx, trace := testTrace(b, "active.json")
	trace.startLease(l)
	stage(ctx, "source")
	progress(ctx, 2, 8)
	first := b.snapshot(5)
	if first.Running[0].Done != 2 || first.Running[0].Total != 8 || first.Running[0].Phase != "source" {
		t.Fatal(first)
	}
	stage(ctx, "encode")
	sink := encodeProgress{ctx: ctx, durationUS: 10_000_000}
	for _, part := range []string{strings.Repeat("x", 150) + "\nout_time_", "us=3200000\nprogress=continue\n", "out_time_us=N/A\n"} {
		sink.Write([]byte(part))
	}
	if a := b.snapshot(5).Running[0]; a.Done != 3200000 || a.Total != 10000000 {
		t.Fatal(a)
	}
	if _, ok := first.Running[0].Spent["encode"]; ok {
		t.Fatal("old snapshot mutated")
	}
	trace.complete(runResult{}, fault("interruption with /private/data"))
	data, _ := json.Marshal(b.snapshot(5))
	if strings.Contains(string(data), l.AttemptID) || strings.Contains(string(data), "private/data") || strings.Contains(string(data), l.Source.Version) {
		t.Fatal("sensitive data in snapshot")
	}
	b.flush()
	b = loadBoard(w.root, "nfm")
	if a := b.snapshot(5); len(a.History) != 1 || a.History[0].State != "interrupted" {
		t.Fatal(a)
	}
	_, next := testTrace(b, "active.json")
	if b.history[0].TaskNumber != "M1224001-2026" {
		t.Fatal("lost persisted task number")
	}
	l.Check.TaskNumber = ""
	next.startLease(l)
	if b.snapshot(5).Running[0].TaskNumber != "M1224001-2026" {
		t.Fatal("lost replayed task number")
	}
	if len(b.snapshot(5).History) > 0 {
		t.Fatal("duplicated current attempt")
	}
	next.complete(runResult{Status: "report_recorded", Outcome: "needs_review"}, nil)
	if a := b.snapshot(5); len(a.History) != 1 || a.History[0].State != "needs_review" || a.History[0].Started != first.Running[0].Started {
		t.Fatal(a)
	}
}
func TestActivityHistoryBoundAndCorruption(t *testing.T) {
	w, _ := testWork(t, sampleLease())
	b := loadBoard(w.root, "local")
	for i := range historyLimit + 100 {
		_, trace := testTrace(b, "active-2.json")
		kind := "heif"
		if i >= historyLimit {
			kind = "preview"
		}
		trace.start(strings.Repeat("2", 64), time.Unix(int64(i), 0).String(), kind, 12, profileReference{})
		trace.complete(runResult{Status: "gallery_image_recorded"}, nil)
	}
	summary := b.snapshot(500)
	n := 0
	for _, v := range summary.History {
		if v.Kind == "preview" {
			n++
		}
	}
	if len(summary.History) != historyLimit || n != previewLimit {
		t.Fatal(len(summary.History), n)
	}
	truncated := b.snapshot(3)
	if len(truncated.History) != 3 || truncated.Summary == nil || truncated.Summary.Total != historyLimit || truncated.Summary.Completed != historyLimit || truncated.Summary.Attention != 0 || truncated.Summary.Running != 0 {
		t.Fatalf("unexpected truncated summary: len=%d summary=%+v", len(truncated.History), truncated.Summary)
	}
	b.flush()
	if n := len(loadBoard(w.root, "local").history); n != historyLimit {
		t.Fatal(n)
	}
	if err := w.root.WriteFile(historyFile, []byte("bad"), 0600); err != nil {
		t.Fatal(err)
	}
	b = loadBoard(w.root, "local")
	b.flush()
	raw, err := os.ReadFile(w.root.Name() + "/" + historyFile)
	if err != nil || string(raw) != "bad" || !b.diskError {
		t.Fatal(err)
	}
}
func TestActivityIsolation(t *testing.T) {
	w, _ := testWork(t, sampleLease())
	b := loadBoard(w.root, "node")
	a, x := testTrace(b, "active.json")
	c, y := testTrace(b, "active-2.json")
	x.startLease(sampleLease())
	y.start(strings.Repeat("5", 64), "b", "heif", 500, profileReference{})
	done := make(chan struct{})
	go func() {
		for i := range 1000 {
			progress(a, int64(i), 1000)
		}
		close(done)
	}()
	stage(c, "convert")
	for range 100 {
		v := b.snapshot(5)
		if len(v.Running) != 2 || v.Running[1].Phase != "convert" || v.Running[1].Total != 0 {
			t.Fatal(v)
		}
	}
	<-done
	y.complete(runResult{}, context.Canceled)
	progress(c, 300, 500)
	if b.snapshot(5).Running[0].Done != 999 {
		t.Fatal("late update")
	}
}

func TestOptionalTaskNumber(t *testing.T) {
	for raw, want := range map[string]taskNumber{
		`"M1224001-2026"`: "M1224001-2026", `"I02291000-2024"`: "I02291000-2024",
		`"I0229001-2026"`: "", `"M1224000-2026"`: "", `"../secret"`: "", `42`: "", `null`: "",
	} {
		var gallery galleryImageTask
		var task lease
		if err := json.Unmarshal([]byte(`{"task_number":`+raw+`}`), &gallery); err != nil || gallery.TaskNumber != want {
			t.Fatal(raw, err)
		}
		if err := json.Unmarshal([]byte(`{"check":{"task_number":`+raw+`}}`), &task); err != nil || task.Check.TaskNumber != want {
			t.Fatal(raw, err)
		}
	}
}
