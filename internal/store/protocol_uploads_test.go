package store

import (
	"context"
	"errors"
	"testing"
)

func TestProtocolUploadIdempotencyCapacityAndRestart(t *testing.T) {
	directory := t.TempDir()
	db, err := Open(directory)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	u, created, err := db.RegisterProtocolUpload(ctx, ProtocolUpload{ID: ID(), Owner: "nas-user", RootID: "root", Path: "movie.mp4"}, "same-key", "fingerprint", 1)
	if err != nil || !created {
		t.Fatal(created, err)
	}
	previous, created, err := db.RegisterProtocolUpload(ctx, ProtocolUpload{ID: ID(), Owner: "nas-user"}, "same-key", "fingerprint", 1)
	if err != nil || created || previous.ID != u.ID {
		t.Fatal(previous.ID, created, err)
	}
	if _, _, err = db.RegisterProtocolUpload(ctx, ProtocolUpload{ID: ID(), Owner: "nas-user"}, "same-key", "changed", 1); !errors.Is(err, ErrConflict) {
		t.Fatal(err)
	}
	if _, _, err = db.RegisterUpload(ctx, Upload{ID: ID(), Owner: "oa"}, "http-key", "http-fingerprint", 1); !errors.Is(err, ErrQueueFull) {
		t.Fatal(err)
	}
	if _, err = db.GetProtocolUpload(ctx, u.ID, "other"); !errors.Is(err, ErrNotFound) {
		t.Fatal(err)
	}
	u.State = "committing"
	u.DataIdentity = "object"
	u.TemplateACL = []byte{1, 2, 3}
	if err = db.SaveProtocolUpload(ctx, u); err != nil {
		t.Fatal(err)
	}
	db.Close()
	db, err = Open(directory)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	u, err = db.GetProtocolUpload(ctx, u.ID, u.Owner)
	if err != nil || u.State != "committing" || u.DataIdentity != "object" || len(u.TemplateACL) != 3 {
		t.Fatal(u.State, err)
	}
	if active, err := db.HasActiveUpload(ctx, "root", "movie.mp4"); err != nil || !active {
		t.Fatal(active, err)
	}
	u.State = "completed"
	db.SaveProtocolUpload(ctx, u)
	if _, _, err = db.RegisterUpload(ctx, Upload{ID: ID(), Owner: "oa"}, "http-key", "http-fingerprint", 1); err != nil {
		t.Fatal(err)
	}
}

func TestSchemaTwoMigrationPreservesHTTPUploads(t *testing.T) {
	directory := t.TempDir()
	db, err := Open(directory)
	if err != nil {
		t.Fatal(err)
	}
	u, _, err := db.RegisterUpload(context.Background(), Upload{ID: ID(), Owner: "oa", Path: "keep"}, "key", "fingerprint", 10)
	if err != nil {
		t.Fatal(err)
	}
	removeUploadEventSchema(t, db)
	if _, err = db.db.Exec("DROP TABLE protocol_uploads; PRAGMA user_version=2;"); err != nil {
		t.Fatal(err)
	}
	db.Close()
	db, err = Open(directory)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	kept, err := db.GetUpload(context.Background(), u.ID, u.Owner)
	if err != nil || kept.Path != "keep" {
		t.Fatal(kept.Path, err)
	}
	var schema int
	db.db.QueryRow("PRAGMA user_version").Scan(&schema)
	if schema != schemaVersion {
		t.Fatal(schema)
	}
	if _, err = db.ListProtocolUploads(context.Background(), "oa"); err != nil {
		t.Fatal(err)
	}
}
