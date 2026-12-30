package server

import (
	"github.com/a01lu01/nas-file-manager-server/internal/config"
	"testing"
	"time"
)

func TestAdaptiveMediaSpeed(t *testing.T) {
	var b mediaPacing
	p := &config.MediaPlan{Adaptive: true, Floor: 2, Ceiling: 16, Busy: 1, Cool: 3}
	stop := b.foreground(p)
	now := time.Now()
	if b.rate(p, now) != 16<<20 || b.rate(p, now.Add(2*time.Second)) != 2<<20 {
		t.Fatal("throttle")
	}
	stop()
	b.last = now.Add(2 * time.Second)
	if b.rate(p, now.Add(3*time.Second)) != 2<<20 || b.rate(p, now.Add(9*time.Second)) != 16<<20 || b.rate(nil, now) != 0 {
		t.Fatal("cooldown")
	}
}
