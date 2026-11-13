package store

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"testing"
)

func TestConcurrentIdempotencyAndRecovery(t *testing.T) {
	directory := t.TempDir()
	s, err := Open(directory)
	if err != nil {
		t.Fatal(err)
	}
	instance := s.InstanceID
	ctx := context.Background()
	j := Job{Owner: "oa", Kind: "delete", Request: json.RawMessage(`{"path":"test"}`), RootRevision: "original"}
	var wg sync.WaitGroup
	ids := make(chan string, 12)
	for range 12 {
		wg.Go(func() {
			got, _, err := s.Submit(ctx, j, "same-key", "same-body", 10)
			if err != nil {
				t.Error(err)
				return
			}
			ids <- got.ID
		})
	}
	wg.Wait()
	close(ids)
	first := ""
	for id := range ids {
		if first == "" {
			first = id
		}
		if id != first {
			t.Fatal("duplicate task")
		}
	}
	if _, _, err := s.Submit(ctx, j, "same-key", "different-body", 10); !errors.Is(err, ErrConflict) {
		t.Fatal(err)
	}
	claimed, err := s.Claim(ctx)
	if err != nil || claimed.ID != first {
		t.Fatal(claimed, err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err = Open(directory)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	got, err := s.GetJob(ctx, first, "oa")
	if err != nil {
		t.Fatal(err)
	}
	if got.State != "needs_verification" || got.ErrorCode != "process_interrupted" || s.InstanceID != instance {
		t.Fatal(got, s.InstanceID)
	}
	if _, err := s.GetJob(ctx, first, "someone-else"); !errors.Is(err, ErrNotFound) {
		t.Fatal(err)
	}
	if _, err := s.Claim(ctx); !errors.Is(err, ErrNotFound) {
		t.Fatal("replayed an interrupted write", err)
	}
}

func TestCancelQueuedAndQueueLimit(t *testing.T) {
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ctx := context.Background()
	j := Job{Owner: "oa", Kind: "copy", Request: json.RawMessage(`{}`), RootRevision: "root"}
	one, _, err := s.Submit(ctx, j, "one", "one", 1)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.Submit(ctx, j, "two", "two", 1); !errors.Is(err, ErrQueueFull) {
		t.Fatal(err)
	}
	got, err := s.Cancel(ctx, one.ID, "someone-else")
	if !errors.Is(err, ErrNotFound) {
		t.Fatal(got, err)
	}
	got, err = s.Cancel(ctx, one.ID, "oa")
	if err != nil || got.State != "stopped" {
		t.Fatal(got, err)
	}
	if _, err := s.Claim(ctx); !errors.Is(err, ErrNotFound) {
		t.Fatal(err)
	}
	if _, _, err := s.Submit(ctx, j, "two", "two", 1); err != nil {
		t.Fatal(err)
	}
}
