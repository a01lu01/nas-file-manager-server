package store

import (
	"errors"
	"testing"
	"time"
)

func TestExplicitExportSurvivesUnrelatedPreviewAndReopen(t *testing.T) {
	dir := t.TempDir()
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	now := time.Now().UnixMilli()
	export := GalleryDerivative{ID: ID(), RootID: "photos", Path: "original.heic", Owner: "owner", Variant: HEIFExport, Size: 12}
	if _, err := s.QueueGalleryDerivative(ctx, export, now); err != nil {
		t.Fatal(err)
	}
	s.Close()
	s, err = Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	now += 3601000
	cover := GalleryDerivative{ID: ID(), RootID: "other", Owner: "reader", Variant: "cover", Size: 11}
	if _, err := s.QueueGalleryDerivative(ctx, cover, now); err != nil {
		t.Fatal(err)
	}
	p, err := s.GetGalleryDerivative(ctx, export.ID, export.Owner)
	if err != nil || p.State != "queued" {
		t.Fatal("queued export expired", p, err)
	}
	roots := []string{"other", "photos"}
	task, err := s.ClaimImageTask(ctx, "worker", roots, now, now+60000, true)
	if err != nil || task.ID != export.ID {
		t.Fatal(task, err)
	}
}

func TestImageLeaseExhaustionAndExplicitRetry(t *testing.T) {
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ctx := t.Context()
	now := time.Now().UnixMilli()
	photo := GalleryDerivative{ID: ID(), RootID: "photos", Owner: "nas-user", Variant: HEIFExport, Size: 200}
	if _, err := s.QueueGalleryDerivative(ctx, photo, now); err != nil {
		t.Fatal(err)
	}
	claim := func(maxInput int64, owners ...string) (GalleryDerivative, error) {
		return s.ClaimImageTaskWithin(ctx, "node", []string{"photos"}, now, now+60000, true, maxInput, owners)
	}
	if _, err := claim(200); !errors.Is(err, ErrNotFound) {
		t.Fatal("missing owner session", err)
	}
	if _, err := claim(199, photo.Owner); !errors.Is(err, ErrNotFound) {
		t.Fatal("insufficient disk", err)
	}
	var last GalleryDerivative
	for range 3 {
		last, err = claim(200, photo.Owner)
		if err != nil {
			t.Fatal(err)
		}
		now += 61000
	}
	if _, err := claim(200, photo.Owner); !errors.Is(err, ErrNotFound) {
		t.Fatal("fourth attempt granted", err)
	}
	p, err := s.GetGalleryDerivative(ctx, photo.ID, photo.Owner)
	if err != nil || p.State != "attempts_exhausted" || p.Attempt != "" || p.Worker != "" {
		t.Fatal(p, err)
	}
	if err := s.FinishGalleryDerivative(ctx, last, "failed", 0, 0, nil, now); !errors.Is(err, ErrMediaLeaseLost) {
		t.Fatal("stale result accepted", err)
	}
	if p, err := s.QueueGalleryDerivative(ctx, photo, now+7200000); err != nil || p.State != "attempts_exhausted" {
		t.Fatal("replayed request revived old job", p, err)
	}
	photo.ID = ID()
	if p, err := s.QueueGalleryDerivative(ctx, photo, now+7200001); err != nil || p.State != "queued" {
		t.Fatal("explicit retry blocked", p, err)
	}
}

func TestExportCanQueueWhenPreviewSlotsFull(t *testing.T) {
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ctx := t.Context()
	for i := 0; i < 64; i++ {
		if _, err := s.QueueGalleryDerivative(ctx, GalleryDerivative{ID: ID(), Variant: "cover"}, 10); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.QueueGalleryDerivative(ctx, GalleryDerivative{ID: ID(), Variant: "cover"}, 10); !errors.Is(err, ErrQueueFull) {
		t.Fatal(err)
	}
	if _, err := s.QueueGalleryDerivative(ctx, GalleryDerivative{ID: ID(), Variant: HEIFExport}, 10); err != nil {
		t.Fatal(err)
	}
}
