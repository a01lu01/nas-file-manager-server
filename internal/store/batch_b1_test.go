package store

import (
	"errors"
	"testing"
	"time"
)

func TestHEIFAtomicResultAndOldWorkerCompatibility(t *testing.T) {
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ctx := t.Context()
	now := time.Now().UnixMilli()
	source := GalleryDerivative{ID: ID(), RootID: "test", Owner: "owner", Variant: HEIFExport, Version: "source-version", Size: 100}
	if _, err := s.QueueGalleryDerivative(ctx, source, now); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ClaimGalleryDerivative(ctx, "legacy", []string{"test"}, now, now+60_000); !errors.Is(err, ErrNotFound) {
		t.Fatal("legacy worker claimed export", err)
	}
	lease, err := s.ClaimImageTask(ctx, "updated", []string{"test"}, now, now+60_000, true)
	if err != nil {
		t.Fatal(err)
	}
	work := Job{Owner: source.Owner, Kind: "heif_export", Request: []byte(`{"root_id":"test"}`)}
	if _, err := s.FinishHEIFExport(ctx, lease, []byte{1, 2}, work, 0); !errors.Is(err, ErrQueueFull) {
		t.Fatal("full file queue should roll back image result", err)
	}
	if pending, err := s.GetGalleryDerivative(ctx, source.ID, source.Owner); err != nil || pending.State != "leased" {
		t.Fatal(pending, err)
	}
	job, err := s.FinishHEIFExport(ctx, lease, []byte{1, 2}, work, 1)
	if err != nil || job.ID == "" || lease.TaskNumber == "" || job.TaskNumber != lease.TaskNumber {
		t.Fatal(job, err)
	}
	if p, err := s.GalleryDerivativeBytes(ctx, source.ID); len(p) != 2 || err != nil {
		t.Fatal(p, err)
	}
	if _, err := s.FinishHEIFExport(ctx, lease, []byte{3}, work, 8); !errors.Is(err, ErrMediaLeaseLost) {
		t.Fatal("old lease replay changed image or submitted another job", err)
	}
}
