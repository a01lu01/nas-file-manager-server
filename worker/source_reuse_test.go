package main

import (
	"context"
	"crypto/sha256"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func reusableTask(t *testing.T) (*workArea, activeCheck, *os.Root, *os.Root) {
	t.Helper()
	w := testNodeWork(t, "managed")
	w.c.CacheHours = 1
	if err := w.acceptReply(time.Now(), testInstance, allowedReply(w.node)); err != nil {
		t.Fatal(err)
	}
	task := sampleLease()
	task.Check.Kind = "encoding"
	task.Candidate = inputDescriptor{}
	task.Check.Profile = w.library.list()[0].profileReference
	task.Dispatch = &assignment{NodeID: testNode, SourceID: strings.Repeat("4", 64)}
	prior, err := w.attempt(task)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { prior.Close() })
	source := []byte("abcdefgh")
	sum := fmt.Sprintf("%x", sha256.Sum256(source))
	if prior.WriteFile("source.media", source, 0600) != nil {
		t.Fatal("fixture")
	}
	priorReport := checkReport{CheckID: task.Check.ID, AttemptID: task.AttemptID, Assessment: &assessmentResult{Source: reportInput{SizeBytes: 8, Version: task.Source.Version, DiskSHA: sum, TransferSHA: sum}}}
	if err := w.recordCacheReceipt(activeCheck{testInstance, task}, priorReport); err != nil {
		t.Fatal(err)
	}
	task.Dispatch.Reuse = &reuseGrant{task.Check.ID, task.AttemptID, sum}
	task.Check.ID = strings.Repeat("6", 32)
	task.AttemptID = strings.Repeat("b", 32)
	next, err := w.attempt(task)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { next.Close() })
	return w, activeCheck{testInstance, task}, prior, next
}
func TestAuthorizedLocalReuseAndFallback(t *testing.T) {
	for _, mode := range []string{"hit", "node", "identity", "version", "instance", "expired", "corrupt", "missing", "other-attempt", "disabled", "digest", "ungranted"} {
		t.Run(mode, func(t *testing.T) {
			w, active, prior, next := reusableTask(t)
			switch mode {
			case "node":
				w.node.identity.NodeID = strings.Repeat("3", 32)
			case "identity":
				active.Task.Dispatch.SourceID = strings.Repeat("0", 64)
			case "version":
				active.Task.Source.Version = strings.Repeat("5", 64)
			case "instance":
				active.Instance = strings.Repeat("a", 32)
			case "expired":
				var receipt cacheReceipt
				if found, err := readState(prior, cacheReceiptName, &receipt); !found || err != nil {
					t.Fatal(err)
				}
				receipt.AcceptedMS = time.Now().Add(-2 * time.Hour).UnixMilli()
				if err := writeState(prior, cacheReceiptName, receipt); err != nil {
					t.Fatal(err)
				}
			case "corrupt":
				before, err := prior.Stat("source.media")
				if err != nil {
					t.Fatal(err)
				}
				if err := prior.WriteFile("source.media", []byte("corrupt!"), 0600); err != nil {
					t.Fatal(err)
				}
				if err := os.Chtimes(filepath.Join(prior.Name(), "source.media"), before.ModTime(), before.ModTime()); err != nil {
					t.Fatal(err)
				}
			case "missing":
				if err := prior.Remove("source.media"); err != nil {
					t.Fatal(err)
				}
			case "other-attempt":
				active.Task.Dispatch.Reuse.Attempt = strings.Repeat("5", 32)
			case "disabled":
				w.c.CacheHours = 0
			case "digest":
				active.Task.Dispatch.Reuse.SHA = strings.Repeat("8", 64)
			case "ungranted":
				active.Task.Dispatch.Reuse = nil
			}
			var requests atomic.Int32
			api := testAPI(t, func(out http.ResponseWriter, r *http.Request) {
				if r.Header.Get("X-NFM-Media-Attempt") != active.Task.AttemptID {
					t.Error("old attempt")
				}
				requests.Add(1)
				rangeResponse(out, active.Task.Source, 0, "abcdefgh")
			})
			got, err := w.sourceInput(t.Context(), api, next, active, make([]byte, 8))
			if mode == "digest" {
				if codeOf(err) != "source_changed" {
					t.Fatal(err)
				}
				return
			}
			if err != nil || got.Bytes != 8 || got.DiskSHA256 != got.TransferSHA256 {
				t.Fatal(got, err)
			}
			if mode == "hit" && requests.Load() != 0 || mode != "hit" && requests.Load() != 1 {
				t.Fatal(requests.Load())
			}
			if mode == "hit" {
				if err := w.sweepCache(t.Context(), testInstance, time.Now().Add(2*time.Hour)); err != nil {
					t.Fatal(err)
				}
				if _, err := prior.Stat("source.media"); !os.IsNotExist(err) {
					t.Fatal("previous receipt not swept")
				}
				again, err := w.sourceInput(t.Context(), api, next, active, make([]byte, 8))
				if err != nil || again != got || requests.Load() != 0 {
					t.Fatal("restart", err)
				}
			}
		})
	}
}
func TestLocalReuseCancellationAndPartialIsolation(t *testing.T) {
	w, a, _, dir := reusableTask(t)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, _, err := w.copySource(ctx, dir, a, make([]byte, 1)); err == nil {
		t.Fatal("cancel ignored")
	}
	if _, err := dir.Stat("source.part"); !os.IsNotExist(err) {
		t.Fatal("staging not released")
	}
	if dir.WriteFile("source.part", []byte("abc"), 0600) != nil {
		t.Fatal("partial")
	}
	if _, ok, err := w.copySource(t.Context(), dir, a, make([]byte, 1)); ok || err != nil {
		t.Fatal(ok, err)
	}
	if b, err := dir.ReadFile("source.part"); err != nil || string(b) != "abc" {
		t.Fatal("partial overwritten")
	}
}
