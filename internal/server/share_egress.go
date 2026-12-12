package server

import (
	"context"
	"io"
	"net/http"
	"sync"
	"time"
)

const shareWriteChunk = 32 << 10

type shareByteBucket struct {
	tokens float64
	last   time.Time
	users  int
}

func (b *shareByteBucket) delay(now time.Time, rate int64, size int) time.Duration {
	if rate == 0 {
		return 0
	}
	if b.last.IsZero() {
		b.tokens = shareWriteChunk
	} else {
		b.tokens = min(shareWriteChunk, b.tokens+now.Sub(b.last).Seconds()*float64(rate))
	}
	b.last = now
	if shortage := float64(size) - b.tokens; shortage > 0 {
		return time.Duration(shortage/float64(rate)*float64(time.Second)) + time.Nanosecond
	}
	return 0
}

type shareEgressLimiter struct {
	mu       sync.Mutex
	instance shareByteBucket
	viewers  map[string]*shareByteBucket
}

func (l *shareEgressLimiter) attach(key string) (*shareByteBucket, func()) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.viewers == nil {
		l.viewers = make(map[string]*shareByteBucket)
	}
	bucket := l.viewers[key]
	if bucket == nil {
		// Start a new viewer without an extra burst, so reconnecting cannot reset
		// the viewer's limit. Keep counters only while a request is active.
		bucket = &shareByteBucket{last: time.Now()}
		l.viewers[key] = bucket
	}
	bucket.users++
	return bucket, func() {
		l.mu.Lock()
		defer l.mu.Unlock()
		bucket.users--
		if bucket.users == 0 {
			delete(l.viewers, key)
		}
	}
}

func (l *shareEgressLimiter) wait(ctx context.Context, viewer *shareByteBucket, instanceRate, viewerRate int64, size int) error {
	for ctx.Err() == nil {
		l.mu.Lock()
		now := time.Now()
		delay := max(l.instance.delay(now, instanceRate, size), viewer.delay(now, viewerRate, size))
		if delay == 0 {
			if instanceRate > 0 {
				l.instance.tokens -= float64(size)
			}
			if viewerRate > 0 {
				viewer.tokens -= float64(size)
			}
			l.mu.Unlock()
			return nil
		}
		l.mu.Unlock()
		timer := time.NewTimer(delay)
		select {
		case <-timer.C:
		case <-ctx.Done():
			timer.Stop()
		}
	}
	return ctx.Err()
}

type sharePacedWriter struct {
	http.ResponseWriter
	ctx                      context.Context
	limiter                  *shareEgressLimiter
	viewer                   *shareByteBucket
	instanceRate, viewerRate int64
}

func (w *sharePacedWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func (w *sharePacedWriter) Write(p []byte) (int, error) {
	written := 0
	for len(p) > 0 {
		size := min(len(p), shareWriteChunk)
		if err := w.limiter.wait(w.ctx, w.viewer, w.instanceRate, w.viewerRate, size); err != nil {
			return written, err
		}
		n, err := w.ResponseWriter.Write(p[:size])
		written += n
		if err != nil {
			return written, err
		}
		if n != size {
			return written, io.ErrShortWrite
		}
		p = p[n:]
	}
	return written, nil
}

// Wrap public media only after access, expiry and the exact asset version are
// verified. Anonymous traffic shares a per-link bucket without an identifier.
func (s *Server) shareMediaWriter(ctx context.Context, w http.ResponseWriter, r *http.Request, id string, viewer visitor, expires int64) (http.ResponseWriter, func()) {
	policy := s.config.VideoSharing
	if policy == nil {
		return w, func() {}
	}
	if policy.RevalidateRangeCache && r.URL.Query().Get("download") != "1" {
		w.Header().Set("Cache-Control", "private, no-cache")
		w.Header().Add("Vary", "Cookie")
	}
	if policy.EgressBytesPerSec == 0 && policy.ViewerBytesPerSec == 0 {
		return w, func() {}
	}
	ctx, cancel := context.WithDeadline(ctx, time.UnixMilli(expires))
	key := id + ":" + viewer.ID
	bucket, release := s.shareEgress.attach(key)
	return &sharePacedWriter{ResponseWriter: w, ctx: ctx, limiter: &s.shareEgress, viewer: bucket,
		instanceRate: policy.EgressBytesPerSec, viewerRate: policy.ViewerBytesPerSec}, func() {
		cancel()
		release()
	}
}
