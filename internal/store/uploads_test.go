package store

import (
	"context"
	"strings"
	"testing"
)

func TestSingleProcessDataLock(t *testing.T) {
	directory := t.TempDir()
	first, err := Open(directory)
	if err != nil {
		t.Fatal(err)
	}
	if second, err := Open(directory); err == nil {
		second.Close()
		t.Fatal("opened a shared live data directory")
	}
	if err := first.Close(); err != nil {
		t.Fatal(err)
	}
	second, err := Open(directory)
	if err != nil {
		t.Fatal(err)
	}
	defer second.Close()
}

func TestUploadIdempotencyAndUnicodeCoordination(t *testing.T) {
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ctx := context.Background()
	u := Upload{ID: ID(), Owner: "oa", RootID: "root", RootRevision: "rev", ParentIdentity: "parent", Path: "中文%/file", TempPath: "temp", ExpectedSize: 3}
	first, created, err := s.RegisterUpload(ctx, u, "same-key", "same-fingerprint", 5)
	if err != nil || !created {
		t.Fatal(first, created, err)
	}
	second, created, err := s.RegisterUpload(ctx, u, "same-key", "same-fingerprint", 5)
	if err != nil || created || first.ID != second.ID {
		t.Fatal(second, created, err)
	}
	for _, source := range []string{"中文%", "中文_"} {
		active, err := s.HasActiveUpload(ctx, "root", source)
		if err != nil || active != strings.HasSuffix(source, "%") {
			t.Fatal(source, active, err)
		}
	}
}

func TestUpgradeFromFoundationDatabase(t *testing.T) {
	directory := t.TempDir()
	s, err := Open(directory)
	if err != nil {
		t.Fatal(err)
	}
	instance := s.InstanceID
	removeUploadEventSchema(t, s)
	_, err = s.db.Exec(`DROP INDEX uploads_idempotency;
	ALTER TABLE uploads DROP COLUMN idempotency_key;
	ALTER TABLE uploads DROP COLUMN fingerprint;
	ALTER TABLE uploads DROP COLUMN parent_identity;
	PRAGMA user_version=1;`)
	if err != nil {
		t.Fatal(err)
	}
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err = Open(directory)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if s.InstanceID != instance {
		t.Fatal("instance identity changed during migration")
	}
	_, _, err = s.RegisterUpload(context.Background(), Upload{ID: ID(), Owner: "oa", RootID: "root", RootRevision: "revision", ParentIdentity: "parent", Path: "file", TempPath: "temp"}, "migration-key", "fingerprint", 10)
	if err != nil {
		t.Fatal(err)
	}
}
