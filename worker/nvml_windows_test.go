package main

import (
	"context"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

func TestWindowsHandleDriverSession(t *testing.T) {
	gcc, err := exec.LookPath("gcc")
	if err != nil {
		t.Skip("the native NVML fixture requires a C compiler")
	}
	path := filepath.Join(t.TempDir(), "fixture.dll")
	if out, err := exec.Command(gcc, "-shared", "testdata/nvml.c", "-o", path).CombinedOutput(); err != nil {
		t.Fatalf("build driver fixture: %v %s", err, out)
	}
	ref, err := syscall.LoadDLL(path)
	if err != nil {
		t.Fatal(err)
	}
	defer ref.Release()
	opened, err := ref.FindProc("fixtureIsOpen")
	if err != nil {
		t.Fatal(err)
	}
	m := adapterMonitor{open: func() adapterReader {
		dll, _ := syscall.LoadDLL(path)
		return bindNVML(dll)
	}}
	defer m.shutdown()
	checkHandleGrowth(t, 4096, func(_ int) {
		cards := m.read(t.Context())
		if len(cards) != 2 || cards[0].Index != 0 || cards[1].Index != 2 || cards[0].Name != "Fixture" ||
			*cards[0].Total != 8<<30 || *cards[0].Used != 2<<30 || *cards[0].Load != 12 || *cards[0].Encode != 49 ||
			cards[0].Decode != nil || cards[1].Load != nil || cards[1].Encode != nil || cards[1].Used != nil || cards[1].Total != nil {
			t.Fatalf("invalid driver counters %+v", cards)
		}
	})
	if n, _, _ := opened.Call(); n != 1 {
		t.Fatal("driver must initialize only once")
	}
	m.shutdown()
	if n, _, _ := opened.Call(); n != 0 {
		t.Fatal("driver must shut down once")
	}
}

type stuckDriver struct{ entered, release, closed chan struct{} }

func (d *stuckDriver) sample(context.Context) []adapterSample {
	close(d.entered)
	<-d.release
	return []adapterSample{{Index: 3}}
}
func (d *stuckDriver) close() { close(d.closed) }

func TestWindowsHandleBlockedDriver(t *testing.T) {
	d := &stuckDriver{make(chan struct{}), make(chan struct{}), make(chan struct{})}
	m := adapterMonitor{open: func() adapterReader { return d }}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan []adapterSample, 1)
	go func() { done <- m.read(ctx) }()
	select {
	case <-d.entered:
	case <-time.After(2 * time.Second):
		t.Fatal("driver never started")
	}
	cancel()
	select {
	case rows := <-done:
		if len(rows) != 0 {
			t.Fatal("late results reused")
		}
	case <-time.After(time.Second):
		t.Fatal("cancellation blocked")
	}
	for range 5 {
		probe, stop := context.WithTimeout(t.Context(), 8*time.Millisecond)
		if m.read(probe) != nil || probe.Err() == nil {
			t.Fatal("blocked driver spawned more work")
		}
		stop()
	}
	close(d.release)
	m.shutdown()
	select {
	case <-d.closed:
	default:
		t.Fatal("driver still open")
	}
	if m.read(t.Context()) != nil {
		t.Fatal("monitor restarted after shutdown")
	}
}

func TestWindowsHandleNoDriver(t *testing.T) {
	calls := 0
	m := adapterMonitor{open: func() adapterReader { calls++; return nil }}
	for range 500 {
		if m.read(t.Context()) != nil {
			t.Fatal("unavailable driver produced measurements")
		}
	}
	m.shutdown()
	if calls != 1 {
		t.Fatal("driver lookup retried without backoff", calls)
	}
}
