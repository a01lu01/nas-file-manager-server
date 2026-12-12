package main

import (
	"bytes"
	"net/http/httptest"
	"os"
	"os/exec"
	"regexp"
	"runtime"
	"strings"
	"testing"
)

func TestConsoleEmbeddedEntryAndAssets(t *testing.T) {
	c := consoleFixture(t)
	c.assets = consoleAssets()
	html := callUI(t, c, "GET", "/", "", "", 200)
	if !strings.Contains(html, "NFM Media") || strings.Contains(html, "https://") || strings.Contains(html, "/src/") {
		t.Fatal("missing self-contained production entry")
	}
	resources := regexp.MustCompile(`(?:src|href)="(/[^"]+)"`).FindAllStringSubmatch(html, -1)
	types := map[string]bool{"javascript": false, "image/png": false, "text/css": false}
	for _, resource := range resources {
		req := httptest.NewRequest("GET", "http://localhost:4198"+resource[1], nil)
		w := httptest.NewRecorder()
		c.ServeHTTP(w, req)
		if w.Code != 200 || w.Body.Len() == 0 || bytes.Contains(w.Body.Bytes(), []byte("http://localhost:5173")) {
			t.Fatalf("resource %s failed", resource[1])
		}
		for kind := range types {
			if strings.Contains(w.Header().Get("Content-Type"), kind) {
				types[kind] = true
			}
		}
	}
	for kind, seen := range types {
		if !seen {
			t.Errorf("missing %s asset", kind)
		}
	}
	callUI(t, c, "GET", "/console-history.json", "", "", 404)
	callUI(t, c, "GET", "/assets/", "", "", 404)
}

func TestConsoleRealEncoderProgress(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("Linux tool isolation required")
	}
	ffmpeg, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("FFmpeg unavailable")
	}
	raw, err := os.ReadFile("/proc/self/status")
	if err != nil {
		t.Fatal(err)
	}
	_, mask, ok := strings.Cut(string(raw), "\nCpus_allowed_list:")
	if !ok {
		t.Fatal("missing CPU list")
	}
	mask, _, _ = strings.Cut(mask, "\n")
	first, _, _ := strings.Cut(strings.TrimSpace(mask), ",")
	cpu, _, _ := strings.Cut(first, "-")
	w := profileWork(t)
	tools := settings{CPUList: cpu, Directory: w.c.Directory, FFmpeg: ffmpeg}
	board := loadBoard(w.root, "test")
	ctx, trace := testTrace(board, "active.json")
	trace.startLease(sampleLease())
	args := []string{"-hide_banner", "-nostdin", "-v", "error", "-f", "lavfi", "-i", "testsrc2=s=64x48:r=10:d=1", "-threads", "1", "-f", "null", "-"}
	if err := tools.runEncoder(ctx, tools.Directory, ffmpeg, "cpu", "1", args); err != nil {
		t.Fatal(err)
	}
	a := board.snapshot(1).Running[0]
	if a.Total != 1_000_000 || a.Done <= 0 || a.Done > a.Total || a.Phase != "encode" || a.Execution.Backend != "cpu" {
		t.Fatal(a)
	}
	t.Logf("FFmpeg position %d/%d µs, CPU encoders %v", a.Done, a.Total, tools.availableEncoders(t.Context()))
}
