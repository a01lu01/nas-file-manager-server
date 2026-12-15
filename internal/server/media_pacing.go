package server

import (
	"context"
	"io"
	"net/http"
	"sync"
	"time"

	"github.com/a01lu01/nas-file-manager-server/internal/config"
)

// A single budget for downloads, output writes and verification readbacks.
// Do not wrap NAS user traffic, control requests, renewals or health checks.
type mediaPacing struct {
	mu         sync.Mutex
	viewers    int
	busy, last time.Time
	bucket     shareEgressLimiter
}

func (p *mediaPacing) foreground(plan *config.MediaPlan) func() {
	if plan == nil || !plan.Adaptive {
		return func() {}
	}
	p.mu.Lock()
	p.viewers++
	if p.viewers >= plan.Busy {
		now := time.Now()
		if p.busy.IsZero() || now.Sub(p.last) > time.Duration(plan.Cool)*time.Second && p.viewers == plan.Busy {
			p.busy = now
		}
		p.last = now
	}
	p.mu.Unlock()
	return func() {
		p.mu.Lock()
		if p.viewers >= plan.Busy {
			p.last = time.Now()
		}
		p.viewers--
		p.mu.Unlock()
	}
}
func (p *mediaPacing) rate(plan *config.MediaPlan, now time.Time) int64 {
	if plan == nil || !plan.Adaptive {
		return 0
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	high, low := int64(plan.Ceiling)<<20, int64(plan.Floor)<<20
	if p.viewers >= plan.Busy {
		p.last = now
	}
	if p.busy.IsZero() || p.last.Sub(p.busy) < time.Second {
		return high
	}
	quiet := now.Sub(p.last) - time.Duration(plan.Cool)*time.Second
	if quiet <= 0 {
		return low
	}
	step := min(int64(4), int64(quiet/time.Second)+1)
	return low + (high-low)*step/4
}

type pacedMediaInput struct {
	ctx     context.Context
	src     io.Reader
	limiter *shareEgressLimiter
	rate    int64
	bucket  shareByteBucket
}

func (r *pacedMediaInput) Read(b []byte) (int, error) {
	n, err := r.src.Read(b[:min(len(b), shareWriteChunk)])
	if n > 0 {
		if wait := r.limiter.wait(r.ctx, &r.bucket, r.rate, 0, n); wait != nil {
			return 0, wait
		}
	}
	return n, err
}
func (s *Server) pacedInput(ctx context.Context, r io.Reader) io.Reader {
	rate := s.background.rate(s.mediaFilters.Options(), time.Now())
	if rate == 0 {
		return r
	}
	return &pacedMediaInput{ctx: ctx, src: r, limiter: &s.background.bucket, rate: rate}
}
func (s *Server) pacedOutput(ctx context.Context, w http.ResponseWriter) http.ResponseWriter {
	rate := s.background.rate(s.mediaFilters.Options(), time.Now())
	if rate == 0 {
		return w
	}
	return &sharePacedWriter{ResponseWriter: w, ctx: ctx, limiter: &s.background.bucket, viewer: &shareByteBucket{}, instanceRate: rate}
}
