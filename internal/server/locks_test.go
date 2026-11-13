package server

import (
	"context"
	"errors"
	"testing"
)

func TestCancelledWaitAndLockEntryCleanup(t *testing.T) {
	locks := lockSet{}
	for range 100 {
		release, err := locks.acquire(context.Background(), "upload")
		if err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		if _, err = locks.acquire(ctx, "upload"); !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
		release()
		release()
	}
	if len(locks.entries) != 0 {
		t.Fatal("retained lock entries", len(locks.entries))
	}
}
