package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"
)

func TestSharedResourceLimitsAndNodePreference(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/enterprise/v1/media-resources/status" {
			t.Error("unexpected resource request")
			w.WriteHeader(http.StatusNotFound)
			return
		}
		fmt.Fprint(w, `{"numa0Busy":false,"numa1Busy":true}`)
	}))
	defer server.Close()
	c := settings{Shared: &resourceSettings{CoordinatorURL: server.URL + "/enterprise/v1"}}
	if err := c.Shared.configure(&c); err != nil {
		t.Fatal(err)
	}
	work := workArea{c: c, shared: &sharedScheduler{
		client: newResourceClient(c.Shared.CoordinatorURL, strings.Repeat("t", 40)),
		cpu:    make(chan struct{}, 1), transfer: make(chan struct{}, 1),
	}}
	tools, releaseCPU, err := work.cpuTools(t.Context())
	if err != nil || tools.CPUList != numa0Default || tools.Threads != 36 {
		t.Fatalf("unexpected CPU slot: mask=%q threads=%d err=%v", tools.CPUList, tools.Threads, err)
	}
	defer releaseCPU()
	ctx, cancel := context.WithTimeout(t.Context(), 25*time.Millisecond)
	defer cancel()
	if _, _, err := work.cpuTools(ctx); err != context.DeadlineExceeded {
		t.Fatalf("second CPU slot error = %v", err)
	}
	releaseTransfer, err := work.transferSlot(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer releaseTransfer()
	ctx, cancelTransfer := context.WithTimeout(t.Context(), 25*time.Millisecond)
	defer cancelTransfer()
	if _, err := work.transferSlot(ctx); err != context.DeadlineExceeded {
		t.Fatalf("second transfer slot error = %v", err)
	}
}

func TestBorrowUsesServerTimeAndExplicitRelease(t *testing.T) {
	serverClock := time.Date(2012, 1, 1, 1, 0, 0, 0, time.UTC)
	hold := time.Duration(gpuMaxHold) * time.Second
	issuedAt := serverClock.Add(1500 * time.Millisecond)
	released := make(chan string, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-NFM-Resource-Key") != strings.Repeat("t", 40) {
			t.Error("coordinator key missing")
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		w.Header().Set("Date", serverClock.Format(http.TimeFormat))
		if strings.HasSuffix(r.URL.Path, "/borrow") {
			var request struct {
				ID string `json:"requestId"`
			}
			if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
				t.Error(err)
			}
			_ = json.NewEncoder(w).Encode(gpuGrant{request.ID, issuedAt.Add(30 * time.Second), issuedAt.Add(hold)})
			return
		}
		if strings.HasSuffix(r.URL.Path, "/renew") {
			id := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/media-resources/gpu/"), "/renew")
			_ = json.NewEncoder(w).Encode(gpuGrant{id, issuedAt.Add(40 * time.Second), issuedAt.Add(hold)})
			return
		}
		released <- r.URL.Path
		w.WriteHeader(http.StatusNoContent)
	}))
	defer server.Close()
	client := newResourceClient(server.URL, strings.Repeat("t", 40))
	id, err := grantID()
	if err != nil {
		t.Fatal(err)
	}
	grant, ok, err := client.borrow(t.Context(), id, gpuMaxHold)
	if err != nil || !ok {
		t.Fatalf("grant = %+v, %v, %v", grant, ok, err)
	}
	if ttl, limit := time.Until(grant.Expires), time.Until(grant.Deadline); ttl < 25*time.Second || ttl > 30*time.Second || limit < hold-5*time.Second || limit > hold {
		t.Fatalf("clock-adjusted grant expires in %s and ends in %s", ttl, limit)
	}
	if expires, err := client.renew(t.Context(), id); err != nil || time.Until(expires) < 35*time.Second {
		t.Fatalf("renewal = %s, %v", expires, err)
	}
	client.release(id)
	select {
	case path := <-released:
		if path != "/media-resources/gpu/"+id+"/release" {
			t.Fatalf("release request = %q", path)
		}
	default:
		t.Fatal("release request not received")
	}
}

func TestGPUWindowAndVFRFrameSelection(t *testing.T) {
	config := settings{Shared: &resourceSettings{Window: &gpuWindow{Start: "22:00", End: "06:00", Timezone: "UTC"}}}
	if err := config.Shared.configure(&config); err != nil {
		t.Fatal(err)
	}
	nearEnd := time.Date(2026, 11, 20, 5, 50, 0, 0, time.UTC)
	if n := config.Shared.holdBudget(nearEnd); n != 10*time.Minute {
		t.Fatalf("end-of-window budget = %v", n)
	}
	if n := config.Shared.holdBudget(nearEnd.Add(20 * time.Minute)); n != 0 {
		t.Fatalf("outside window budget = %v", n)
	}
	source := []int64{0, 1000, 3000, 6000, 6100, 9000}
	if !timelineMatches("1/90000", source, "1/90000", []int64{0, 3000, 6000, 9000}, 30) ||
		timelineMatches("1/90000", source, "1/90000", []int64{0, 6000, 6001, 9000}, 30) {
		t.Fatal("VFR verification lost the original presentation timestamps")
	}
}

func TestSquarePixelAspectDefaultsMatchNVENC(t *testing.T) {
	source := streamReport{Width: 1920, Height: 1080}
	gpu := streamReport{Width: 1920, Height: 1080, Ratio: "1:1"}
	if !(picturePlan{}).matchesGeometry(source, gpu) {
		t.Fatal("an implicit square pixel must match the explicit NVENC 1:1 value")
	}
	gpu.Ratio = "2:1"
	if (picturePlan{}).matchesGeometry(source, gpu) {
		t.Fatal("different display geometry must still fail")
	}
}

func TestDelegatedResourceGroups(t *testing.T) {
	if os.Getenv("NFM_TEST_DELEGATED_CGROUP") == "" {
		t.Skip("requires a delegated Linux service cgroup")
	}
	cpu, gpu, err := openResourceGroups()
	if err != nil {
		t.Fatal(err)
	}
	defer cpu.Close()
	defer gpu.Close()
	for _, group := range []*os.File{cpu, gpu} {
		tools := settings{CPUList: numa1Default, toolGroup: group}
		out, err := tools.runTool(t.Context(), t.TempDir(), "/usr/bin/cat", 1024, "/proc/self/cgroup")
		if err != nil || "/sys/fs/cgroup"+strings.TrimPrefix(strings.TrimSpace(string(out)), "0::") != group.Name() {
			t.Fatalf("wrong subprocess cgroup: %q, %v", out, err)
		}
	}
}
