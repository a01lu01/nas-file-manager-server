package store

import (
	"errors"
	"testing"
)

func TestGalleryDerivativeLeaseIsScopedAndVersioned(t *testing.T) {
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ctx := t.Context()
	input := GalleryDerivative{ID: "source-and-variant", RootID: "test", Owner: "reader", Variant: "reading", Version: "file-version", Size: 120}
	for range 2 {
		if job, err := s.QueueGalleryDerivative(ctx, input, 10); err != nil || job.State != "queued" {
			t.Fatal(job, err)
		}
	}
	if _, err := s.ClaimGalleryDerivative(ctx, "worker-a", []string{"another-root"}, 12, 100); !errors.Is(err, ErrNotFound) {
		t.Fatal("worker obtained a source outside its scope", err)
	}
	a, err := s.ClaimGalleryDerivative(ctx, "worker-a", []string{"test"}, 12, 100)
	if err != nil || a.Version != input.Version {
		t.Fatal(a, err)
	}
	if _, err := s.GalleryDerivativeLease(ctx, a.ID, "worker-b", a.Attempt, 14); !errors.Is(err, ErrNotFound) {
		t.Fatal("another worker obtained an active lease", err)
	}
	b, err := s.ClaimGalleryDerivative(ctx, "worker-b", []string{"test"}, 101, 300)
	if err != nil || a.Attempt == b.Attempt {
		t.Fatal(b, err)
	}
	if err := s.FinishGalleryDerivative(ctx, a, "ready", 20, 40, []byte{7}, 102); !errors.Is(err, ErrMediaLeaseLost) {
		t.Fatal("expired attempt overwrote its successor", err)
	}
	if err := s.FinishGalleryDerivative(ctx, b, "ready", 20, 40, []byte{9}, 103); err != nil {
		t.Fatal(err)
	}
	image, err := s.GalleryDerivativeBytes(ctx, b.ID)
	if err != nil || len(image) != 1 || image[0] != 9 {
		t.Fatal(image, err)
	}
}
