package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestManagedNVENCAndBusyFallback(t *testing.T) {
	media := os.Getenv("NFM_TEST_GPU_FIXTURE")
	ffmpeg := os.Getenv("NFM_TEST_NVENC_FFMPEG")
	if media == "" || ffmpeg == "" {
		t.Skip("requires an HDD fixture, NVENC FFmpeg, and a delegated service")
	}

	var busy atomic.Bool
	var releases atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/status"):
			fmt.Fprint(w, `{"numa0Busy":false,"numa1Busy":false}`)
		case strings.HasSuffix(r.URL.Path, "/borrow"):
			if busy.Load() {
				w.WriteHeader(http.StatusNoContent)
				return
			}
			var request struct {
				ID string `json:"requestId"`
			}
			if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
				t.Error(err)
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			now := time.Now().UTC()
			_ = json.NewEncoder(w).Encode(gpuGrant{request.ID, now.Add(30 * time.Second), now.Add(90 * time.Second)})
		case strings.HasSuffix(r.URL.Path, "/release"):
			releases.Add(1)
			w.WriteHeader(http.StatusNoContent)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()

	crf, cq := 27, 34.5
	c := settings{
		Mount: "/data", Directory: t.TempDir(), Quota: gibibyte, FreeReserve: gibibyte,
		FFmpeg: "/usr/bin/ffmpeg", FFprobe: "/usr/bin/ffprobe", ToolVersion: "6.1.1-3ubuntu5",
		DecodeLimitS: 60,
		EncodingProfiles: map[string]encodingProfile{
			"course": {Encoder: "libx264", Preset: "fast", CRF: &crf, Threads: 18, MaxFPS: 30, KeyframeSeconds: 2},
		},
		Shared: &resourceSettings{CoordinatorURL: server.URL, GPUFFmpeg: ffmpeg, GPUCQ: &cq, GPUHold: 90},
	}
	if err := c.Shared.configure(&c); err != nil {
		t.Fatal(err)
	}
	work, err := openWorkArea(c)
	if err != nil {
		t.Fatal(err)
	}
	defer work.close()
	work.shared, err = newSharedScheduler(c, strings.Repeat("t", 40))
	if err != nil {
		t.Fatal(err)
	}
	defer work.shared.close()
	profile, err := c.selectProfile("course")
	if err != nil {
		t.Fatal(err)
	}

	work.node = &nodeControl{protocol: "managed", status: "ready", execution: true, validUntil: time.Now().Add(5 * time.Minute), identity: nodeIdentity{NodeID: testNode}}
	work.c.local = &localSettings{GPU: true, Coordinate: true, NUMA: "auto"}
	l := sampleLease()
	l.Check.Kind = "encoding"
	l.Dispatch = &assignment{NodeID: testNode, Backends: []string{"cpu", "nvdec-nvenc"}}
	ctx := work.assignBackend(t.Context(), &apiClient{reportBackend: true}, l)
	first, err := work.encodeTrial(ctx, media, profile)
	if err != nil || first.Execution.Backend != "nvdec-nvenc" || first.Candidate.DecodedFrames <= 0 || releases.Load() != 1 {
		t.Fatalf("GPU outcome=%+v frames=%d releases=%d error=%v",
			first.Execution, first.Candidate.DecodedFrames, releases.Load(), err)
	}
	busy.Store(true)
	second, err := work.encodeTrial(ctx, media, profile)
	if err != nil || second.Execution.Backend != "cpu" || second.Execution.Fallback != "gpu_busy" ||
		second.Candidate.DecodedFrames != first.Candidate.DecodedFrames || releases.Load() != 1 {
		t.Fatalf("CPU outcome=%+v frames=%d releases=%d error=%v",
			second.Execution, second.Candidate.DecodedFrames, releases.Load(), err)
	}
}
