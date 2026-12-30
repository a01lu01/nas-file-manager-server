package main

import (
	"context"
	"math"
	"strconv"
	"strings"
)

// FFmpeg's progress stream is separate from the media output. Consume it in
// constant space and never treat encoder time as a percentage of the job.
type encodeProgress struct {
	ctx        context.Context
	durationUS int64
	line       [128]byte
	length     int
}

func (p *encodeProgress) Write(data []byte) (int, error) {
	for _, c := range data {
		if c != '\n' {
			if p.length < len(p.line) {
				p.line[p.length] = c
				p.length++
			}
			continue
		}
		if p.length < len(p.line) {
			if v, ok := strings.CutPrefix(string(p.line[:p.length]), "out_time_us="); ok {
				if us, err := strconv.ParseInt(strings.TrimSpace(v), 10, 64); err == nil && us >= 0 {
					progress(p.ctx, us, p.durationUS)
				}
			}
		}
		p.length = 0
	}
	return len(data), nil
}
func (c settings) runEncoder(ctx context.Context, dir, tool, backend, duration string, args []string) error {
	if t := traceFrom(ctx); t != nil {
		stage(ctx, "encode")
		t.update(func(a *activity) { a.Execution.Backend = backend })
		if seconds, err := strconv.ParseFloat(duration, 64); err == nil && !math.IsNaN(seconds) && seconds > 0 && seconds < 1e10 {
			c.progressSink = &encodeProgress{ctx: ctx, durationUS: int64(seconds * 1e6)}
			args = append([]string{"-nostats", "-progress", "pipe:1"}, args...)
		}
	}
	_, err := c.runTool(ctx, dir, tool, 1024, args...)
	return err
}
