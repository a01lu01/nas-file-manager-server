package nas

import (
	"context"
	"errors"
	"net"
	"testing"
	"time"

	"github.com/a01lu01/nas-file-manager-server/internal/config"
)

func TestIdlePoolCapacityDoesNotBlockAnotherLogin(t *testing.T) {
	m := New(config.NAS{MaxConnections: 1})
	defer m.Close()
	local, remote := net.Pipe()
	defer remote.Close()
	a := &actor{expires: time.Now().Add(time.Minute), connections: 1, idle: []*connection{{Conn: local, lastUsed: time.Now()}}}
	m.actors["nas-first"] = a
	m.slots <- struct{}{}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if err := m.reserve(ctx); err != nil {
		t.Fatal(err)
	}
	if a.connections != 0 || len(a.idle) != 0 {
		t.Fatal("idle connection was not reclaimed")
	}
	<-m.slots
}

func TestCancelledPoolWaitKeepsLeasedSlots(t *testing.T) {
	m := New(config.NAS{MaxConnections: 2})
	defer m.Close()
	a := &actor{expires: time.Now().Add(time.Minute), connections: 2}
	m.actors["nas-one"] = a
	m.slots <- struct{}{}
	m.slots <- struct{}{}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, _, err := m.acquire(ctx, "nas-one"); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if a.connections != 2 || len(m.slots) != 2 {
		t.Fatal("waiting cancellation changed active leases")
	}
	<-m.slots
	<-m.slots
	a.connections = 0
}
