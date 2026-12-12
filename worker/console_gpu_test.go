package main

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

const sampleGPU = "0, NVIDIA GeForce RTX 3060, 0, 236, 8192, 38, 0\n"

func TestConsoleAdapterCounters(t *testing.T) {
	data := sampleGPU + "3, \"GPU, Lab\", 100, 0, 12288, N/A, 99\n" +
		"2, Example, [Not Supported], 1025, 1024, -1, 101\n" +
		"wrong\nx, GPU, 80, 1, 2, 50, 30\n0, duplicate, 2, 0, 0, 0, 0\n" +
		"4, Shared, 7, [N/A], 0, 5, N/A\n"
	rows := parseAdapters([]byte(data))
	if len(rows) != 4 {
		t.Fatalf("adapters: %+v", rows)
	}
	first := rows[0]
	if first.Index != 0 || first.Name != "NVIDIA GeForce RTX 3060" || *first.Load != 0 || *first.Total != 8<<30 || *first.Used != 236<<20 || *first.Encode != 38 || *first.Decode != 0 {
		t.Fatal("valid samples including zero must be preserved")
	}
	if rows[1].Index != 3 || rows[1].Name != "GPU, Lab" || *rows[1].Load != 100 || *rows[1].Used != 0 || rows[1].Encode != nil || *rows[1].Decode != 99 {
		t.Fatal("secondary GPU")
	}
	if rows[2].Used != nil || rows[2].Total != nil || rows[2].Load != nil || rows[2].Encode != nil || rows[2].Decode != nil {
		t.Fatal("invalid counters must not look idle")
	}
	if rows[3].Total != nil || rows[3].Used != nil || *rows[3].Load != 7 {
		t.Fatal("missing dedicated memory")
	}
	if gpuBytes("8796093022208") != nil || gpuBytes("-1") != nil || len(parseAdapters(nil)) != 0 {
		t.Fatal("out of range")
	}
}

func TestConsoleNodeProbeScope(t *testing.T) {
	c := consoleFixture(t)
	calls := 0
	c.samples.probe = func(ctx context.Context) []adapterSample {
		deadline, ok := ctx.Deadline()
		if !ok || time.Until(deadline) > 1200*time.Millisecond {
			t.Fatal("unbounded probe")
		}
		calls++
		return parseAdapters([]byte(sampleGPU))
	}
	callUI(t, c, "GET", "/api/overview?node=1", "", "", 401)
	token := loginUI(t, c, "")
	for _, path := range []string{"/api/info", "/api/overview", "/api/overview?history=all", "/api/profiles"} {
		got := callUI(t, c, "GET", path, token, "", 200)
		if calls != 0 || strings.Contains(got, "adapters") || strings.Contains(got, "\"nodes\"") {
			t.Fatal("unexpected probe", path)
		}
	}
	var view consoleView
	data := callUI(t, c, "GET", "/api/overview?node=1", token, "", 200)
	if json.Unmarshal([]byte(data), &view) != nil || len(view.Nodes) != 1 {
		t.Fatal("node inventory")
	}
	local := view.Nodes[0]
	if local.ID != "local" || local.Node != view.Node || !local.Online || local.Capacity != view.Capacity || local.System.SampledAt == 0 || len(local.System.Adapters) != 1 || len(view.System.Adapters) != 1 || view.GPU != "" || calls != 1 {
		t.Fatal("monitoring must not depend on encoder settings")
	}
	c.samples.last = time.Now().Add(-4 * time.Second)
	c.samples.probe = func(context.Context) []adapterSample { return nil }
	data = callUI(t, c, "GET", "/api/overview?node=1", token, "", 200)
	if strings.Contains(data, "RTX 3060") || !strings.Contains(data, "\"capacity\"") {
		t.Fatal("unavailable driver must not keep old counters or lose node")
	}
}

func TestConsoleNodeProbeShared(t *testing.T) {
	var calls atomic.Int32
	s := sampler{probe: func(context.Context) []adapterSample {
		calls.Add(1)
		return parseAdapters([]byte(sampleGPU))
	}}
	var group sync.WaitGroup
	for range 24 {
		group.Go(func() {
			if len(s.sample(t.Context()).Adapters) != 1 {
				t.Error("incomplete sample")
			}
		})
	}
	group.Wait()
	if calls.Load() != 1 {
		t.Fatal("concurrent tabs repeated the driver call")
	}
	ctx, stop := context.WithCancel(t.Context())
	stop()
	s.last = time.Time{}
	s.probe = func(ctx context.Context) []adapterSample {
		if ctx.Err() != context.Canceled {
			t.Error("cancellation did not propagate")
		}
		return nil
	}
	if s.sample(ctx).Adapters != nil {
		t.Fatal("cancelled sample")
	}
}

func TestConsoleCPUDeltas(t *testing.T) {
	var s sampler
	if s.cpuDelta(300, 100) != nil {
		t.Fatal("no first baseline")
	}
	if load := s.cpuDelta(400, 175); load == nil || *load != 25 {
		t.Fatal("load")
	}
	if load := s.cpuDelta(450, 225); load == nil || *load != 0 {
		t.Fatal("idle")
	}
	if load := s.cpuDelta(500, 225); load == nil || *load != 100 {
		t.Fatal("full")
	}
	if s.cpuDelta(1, 0) != nil || s.cpuDelta(1, 0) != nil || s.cpuDelta(3, 5) != nil {
		t.Fatal("counter reset")
	}
}
