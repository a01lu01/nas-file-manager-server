package store

import (
	"errors"
	"testing"
)

func TestTargetImageRestrictsClaimAndCancellation(t *testing.T) {
	s, e := Open(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	ctx := t.Context()
	d := GalleryDerivative{ID: "one", RootID: "test", Owner: "oa", Variant: HEIFExport, Size: 10, TargetBindings: []string{"a", "b"}}
	if _, e = s.QueueGalleryDerivative(ctx, d, 10); e != nil {
		t.Fatal(e)
	}
	d.TargetBindings = nil
	if _, e = s.QueueGalleryDerivative(ctx, d, 11); !errors.Is(e, ErrConflict) {
		t.Fatal("changed pin", e)
	}
	if _, e = s.ClaimImageTask(ctx, "a", []string{"test"}, 12, 100, true); !errors.Is(e, ErrNotFound) {
		t.Fatal("legacy", e)
	}
	claim := func(id string) error {
		_, err := s.ClaimTargetImage(ctx, "worker", id, []string{"test"}, 13, 100, true, 100, nil, true)
		return err
	}
	if e = claim("c"); !errors.Is(e, ErrNotFound) {
		t.Fatal("non-target", e)
	}
	if e = claim("b"); e != nil {
		t.Fatal(e)
	}
	if s.CancelHEIF(ctx, "one", 14) == nil {
		t.Fatal("leased")
	}
	d.ID = "cancel"
	d.TargetBindings = []string{"gone"}
	if _, e = s.QueueGalleryDerivative(ctx, d, 15); e != nil {
		t.Fatal(e)
	}
	if e = s.CancelHEIF(ctx, "cancel", 16); e != nil {
		t.Fatal(e)
	}
	items, e := s.TargetHEIFQueue(ctx, "cancel")
	if e != nil || len(items) != 1 || items[0].State != "cancelled" || items[0].Bindings[0] != "gone" {
		t.Fatal(items, e)
	}
}
