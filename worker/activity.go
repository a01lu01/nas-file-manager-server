package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
)

const historyFile = "console-history.json"
const historyLimit = 256
const previewLimit = 48

// Optional display metadata. A missing or malformed number must not invalidate
// an otherwise valid lease, checkpoint or history file.
type taskNumber string

var numberPattern = regexp.MustCompile("^([MI])([0-9]{4})([0-9]{3,19})-([0-9]{4})$")

func (n *taskNumber) UnmarshalJSON(raw []byte) error {
	*n = ""
	var s string
	if json.Unmarshal(raw, &s) != nil {
		return nil
	}
	parts := numberPattern.FindStringSubmatch(s)
	if parts == nil || strings.Trim(parts[3], "0") == "" {
		return nil
	}
	if _, err := time.Parse("20060102", parts[4]+parts[2]); err == nil {
		*n = taskNumber(s)
	}
	return nil
}

// This view is deliberately independent of the wire protocol. No lease
// identifiers, credentials, names, URLs or file-system paths belong in it.
type activity struct {
	CanYield   bool              `json:"canYield,omitempty"`
	ETA        *timeRange        `json:"eta,omitempty"`
	Reviewed   int64             `json:"reviewed,omitempty"`
	Protected  bool              `json:"protected,omitempty"`
	TaskNumber taskNumber        `json:"taskNumber,omitempty"`
	Reused     int64             `json:"reusedBytes,omitempty"`
	Key        string            `json:"key"`
	ID         string            `json:"id"`
	Kind       string            `json:"kind"`
	Node       string            `json:"node"`
	Started    int64             `json:"started"`
	Ended      int64             `json:"ended,omitempty"`
	State      string            `json:"state"`
	Reason     string            `json:"reason,omitempty"`
	Phase      string            `json:"phase"`
	Spent      map[string]int64  `json:"spent"`
	Done       int64             `json:"done"`
	Total      int64             `json:"total"`
	Source     int64             `json:"source"`
	Output     int64             `json:"output,omitempty"`
	Profile    *profileReference `json:"profile,omitempty"`
	Execution  encodeExecution   `json:"execution"`
	Readback   bool              `json:"readback"`
}
type activityBoard struct {
	checkpoints *os.Root // Active work disk, distinct from the persistent history directory.
	secondWait  string
	diskMu      sync.Mutex
	protected   map[string]bool
	mu          sync.Mutex
	root        *os.Root
	node        string
	running     map[string]*attemptTrace
	history     []activity
	problems    map[string]string
	used        int64
	lastNAS     int64
	dirty       chan struct{}
	diskError   bool
}
type attemptTrace struct {
	stopWork context.CancelCauseFunc
	b        *activityBoard
	slot     string
	row      activity
	since    time.Time
}
type traceKey struct{}

func traceFrom(ctx context.Context) *attemptTrace {
	t, _ := ctx.Value(traceKey{}).(*attemptTrace)
	return t
}

func loadBoard(root *os.Root, node string) *activityBoard {
	b := &activityBoard{root: root, node: node, running: make(map[string]*attemptTrace), problems: make(map[string]string), dirty: make(chan struct{}, 1), used: -1, history: []activity{}}
	f, err := openRegular(root, historyFile, os.O_RDONLY)
	if errors.Is(err, fs.ErrNotExist) {
		return b
	}
	if err != nil {
		b.diskError = true
		return b
	}
	defer f.Close()
	var items []activity
	data, err := io.ReadAll(io.LimitReader(f, 1<<20+1))
	if err != nil || len(data) > 1<<20 || json.Unmarshal(data, &items) != nil || len(items) > historyLimit {
		// Leave damaged history untouched. It must never block an upload.
		b.diskError = true
		return b
	}
	for _, item := range items {
		if !hexToken(item.Key, 32) || (!hexToken(item.ID, 32) && !hexToken(item.ID, 64)) || item.Ended <= 0 || item.Spent == nil {
			b.diskError = true
			return b
		}
	}
	b.history = append(b.history, items...)
	b.protected, _ = b.pendingKeys()
	return b
}

// Only completed attempts reach disk. Coalesce writes for bursts of covers.
func (b *activityBoard) persist(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			select {
			case <-b.dirty:
				b.flush()
			default:
			}
			return
		case <-b.dirty:
			select {
			case <-ctx.Done():
				b.flush()
				return
			case <-time.After(time.Second):
			}
			b.flush()
		}
	}
}
func (b *activityBoard) flush() {
	b.diskMu.Lock()
	defer b.diskMu.Unlock()
	b.mu.Lock()
	if b.diskError {
		b.mu.Unlock()
		return
	}
	rows := slices.Clone(b.history)
	b.mu.Unlock()
	if err := writeState(b.root, historyFile, rows); err != nil {
		b.mu.Lock()
		b.diskError = true
		b.mu.Unlock()
	}
}
func historyKey(id, attempt string) string {
	key := sha256.Sum256([]byte(id + "/" + attempt))
	return hex.EncodeToString(key[:16])
}

func (t *attemptTrace) start(id, attempt, kind string, source int64, p profileReference) {
	t.startNumbered(id, attempt, kind, source, p, "")
}

func (t *attemptTrace) startNumbered(id, attempt, kind string, source int64, p profileReference, number taskNumber) {
	if t == nil {
		return
	}
	b := t.b
	b.mu.Lock()
	defer b.mu.Unlock()
	t.since = time.Now()
	t.row = activity{Key: historyKey(id, attempt), ID: id, Kind: kind, Node: b.node, Started: t.since.UnixMilli(), State: "running", Phase: "prepare", Spent: map[string]int64{}, Source: source}
	t.row.TaskNumber = number
	if number == "" {
		for _, row := range b.history {
			if row.ID == id && row.TaskNumber != "" {
				t.row.TaskNumber = row.TaskNumber
				break
			}
		}
	}
	if p.Name != "" {
		t.row.Profile = &p
	}
	b.running[t.slot] = t
	delete(b.problems, t.slot)
}
func (t *attemptTrace) startLease(l lease) {
	kind := l.Check.Kind
	if kind == "" {
		kind = "verification"
	}
	t.startNumbered(l.Check.ID, l.AttemptID, kind, l.Source.Bytes, l.Check.Profile, l.Check.TaskNumber)
}
func (t *attemptTrace) charge(now time.Time) {
	t.row.Spent[t.row.Phase] += max(0, now.Sub(t.since).Milliseconds())
	t.since = now
}
func (t *attemptTrace) update(fn func(*activity)) {
	if t == nil {
		return
	}
	t.b.mu.Lock()
	defer t.b.mu.Unlock()
	if t.b.running[t.slot] == t {
		fn(&t.row)
	}
}
func stage(ctx context.Context, phase string) {
	t := traceFrom(ctx)
	t.update(func(a *activity) {
		if a.Phase != phase {
			t.charge(time.Now())
			a.Phase = phase
			a.Done = 0
			a.Total = 0
		}
	})
}
func progress(ctx context.Context, done, total int64) {
	if total <= 0 {
		return
	}
	traceFrom(ctx).update(func(a *activity) { a.Done = max(0, min(done, total)); a.Total = total })
}
func (t *attemptTrace) record(report checkReport) {
	t.update(func(a *activity) {
		a.Execution = report.Execution
		a.Output = report.Candidate.Bytes.Bytes
		if report.Assessment != nil {
			a.Reason = report.Assessment.Reason
		}
		if report.FailureCode != "" {
			a.Reason = report.FailureCode
		}
		evidence := report.Candidate.Bytes
		a.Readback = a.Kind == "encoding" && a.Output > 0 && hexToken(evidence.DiskSHA256, 64) && evidence.DiskSHA256 == evidence.TransferSHA256
	})
}
func safeReason(err error) string {
	code := codeOf(err)
	if len(code) == 0 || len(code) > 64 || strings.Trim(code, "abcdefghijklmnopqrstuvwxyz0123456789_") != "" {
		return "worker_error"
	}
	return code
}
func (t *attemptTrace) complete(result runResult, err error) {
	b := t.b
	b.mu.Lock()
	defer b.mu.Unlock()
	if err == nil {
		delete(b.problems, t.slot)
	} else {
		b.problems[t.slot] = safeReason(err)
	}
	if b.running[t.slot] != t {
		return
	}
	delete(b.running, t.slot)
	now := time.Now()
	t.charge(now)
	a := t.row
	a.Ended = now.UnixMilli()
	switch {
	case err != nil:
		a.State = "interrupted"
		a.Reason = safeReason(err)
	case result.Status == "yielded":
		a.State = "yielded"
	case result.Status == "gallery_image_recorded":
		if a.Reason != "" {
			a.State = "failed"
		} else {
			a.State = "submitted"
		}
	case result.Status == "report_recorded":
		a.State = result.Outcome
	case result.Status == "report_stale" || result.Status == "previous_attempt_expired":
		a.State = "expired"
	default:
		a.State = "local"
	}
	// Same attempt can replay a saved report after a network interruption.
	// Preserve its work timings, and replace the provisional row.
	previews := 0
	if a.Kind == "preview" {
		previews++
	}
	rows := []activity{a}
	for _, prev := range b.history {
		if prev.Key == a.Key {
			rows[0].Started = prev.Started
			rows[0].Reused = max(rows[0].Reused, prev.Reused)
			for phase, ms := range prev.Spent {
				rows[0].Spent[phase] += ms
			}
			continue
		}
		if prev.Kind == "preview" {
			previews++
			if previews > previewLimit {
				continue
			}
		}
		if len(rows) < historyLimit {
			rows = append(rows, prev)
		}
	}
	b.history = rows
	b.protected, _ = b.pendingKeys()
	select {
	case b.dirty <- struct{}{}:
	default:
	}
}
func (w *workArea) observedSlot(ctx context.Context, api *apiClient, checkpoint string) (runResult, error) {
	a, done := w.beginSlot(checkpoint)
	if a == nil {
		return runResult{Status: "waiting", RetryAfter: 5}, nil
	}
	defer done()
	w = a
	if w.board == nil {
		return w.runSlot(ctx, api, checkpoint)
	}
	t := &attemptTrace{b: w.board, slot: checkpoint}
	result, err := w.runSlot(context.WithValue(ctx, traceKey{}, t), api, checkpoint)
	t.complete(result, err)
	result.TaskNumber = t.row.TaskNumber
	return result, err
}
func (b *activityBoard) observedNAS() {
	if b == nil {
		return
	}
	b.mu.Lock()
	b.lastNAS = time.Now().UnixMilli()
	b.mu.Unlock()
}
func (b *activityBoard) observedSize(used int64) {
	if b == nil {
		return
	}
	b.mu.Lock()
	b.used = used
	b.mu.Unlock()
}
