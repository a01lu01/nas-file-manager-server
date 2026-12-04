package store

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"
)

func removeUploadEventSchema(t *testing.T, s *Store) {
	t.Helper()
	_, err := s.db.Exec(`DROP TABLE upload_events; DROP TABLE upload_event_retention;
	 ALTER TABLE uploads DROP COLUMN final_version;
	 ALTER TABLE uploads DROP COLUMN final_modified_ms;
	 ALTER TABLE uploads DROP COLUMN event_sequence;`)
	if err != nil {
		t.Fatal(err)
	}
}

func newEventStore(t *testing.T, maximum int) *Store {
	t.Helper()
	s, err := OpenWithUploadEvents(t.TempDir(), UploadEventPolicy{RootIDs: []string{"root", "other"}, MaxRecords: maximum, RetentionDays: 7})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func registeredEventUpload(t *testing.T, s *Store, owner string) Upload {
	t.Helper()
	u, _, err := s.RegisterUpload(context.Background(), Upload{ID: ID(), Owner: owner, RootID: "root", RootRevision: "root-version", Path: "目录/movie.mp4", Identity: "private-identity", ExpectedSize: 4}, ID(), "fingerprint", 128)
	if err != nil {
		t.Fatal(err)
	}
	u.FinalPath = u.Path
	u.FinalVersion = "file-version"
	u.FinalModifiedMS = 123456
	u.State = "completed"
	return u
}

func TestUploadEventAtomicCompletionAndReplay(t *testing.T) {
	s := newEventStore(t, 10)
	ctx := context.Background()
	u := registeredEventUpload(t, s, "owner")
	if _, err := s.db.Exec(`CREATE TRIGGER fail_event BEFORE INSERT ON upload_events BEGIN SELECT RAISE(ABORT,'injected_failure'); END;`); err != nil {
		t.Fatal(err)
	}
	if s.SaveUpload(ctx, u) == nil {
		t.Fatal("accepted failed journal write")
	}
	before, _ := s.GetUpload(ctx, u.ID, u.Owner)
	if before.State != "preparing" || before.EventSequence != 0 {
		t.Fatal("completion escaped the transaction", before.State)
	}
	s.db.Exec("DROP TRIGGER fail_event")
	var workers sync.WaitGroup
	for range 5 {
		workers.Go(func() {
			if err := s.SaveUpload(ctx, u); err != nil {
				t.Error(err)
			}
		})
	}
	workers.Wait()
	page, err := s.ListUploadEvents(ctx, u.Owner, u.RootID, 0, 10)
	if err != nil || len(page.Events) != 1 {
		t.Fatal(page, err)
	}
	event := page.Events[0]
	if event.SourceKind != "http_upload" || event.Path != u.FinalPath || event.Version != u.FinalVersion || event.ObjectID == u.Identity || event.ModifiedMS != u.FinalModifiedMS {
		t.Fatal(event)
	}
	stored, _ := s.GetUpload(ctx, u.ID, u.Owner)
	if stored.EventSequence != event.Sequence || stored.State != "completed" {
		t.Fatal(stored.State, stored.EventSequence)
	}
}

func TestUploadEventFeedScopesPaginationAndExpiry(t *testing.T) {
	s := newEventStore(t, 3)
	ctx := context.Background()
	first := registeredEventUpload(t, s, "owner")
	s.SaveUpload(ctx, first)
	foreign := registeredEventUpload(t, s, "foreign")
	s.SaveUpload(ctx, foreign)
	second := registeredEventUpload(t, s, "owner")
	s.SaveUpload(ctx, second)
	page, err := s.ListUploadEvents(ctx, "owner", "root", 0, 1)
	if err != nil || len(page.Events) != 1 || !page.More || page.Events[0].SourceID != first.ID {
		t.Fatal(page, err)
	}
	cursor := page.NextAfter
	page, err = s.ListUploadEvents(ctx, "owner", "root", cursor, 10)
	if err != nil || len(page.Events) != 1 || page.Events[0].SourceID != second.ID || page.More {
		t.Fatal(page, err)
	}
	if page, err = s.ListUploadEvents(ctx, "owner", "other", 0, 10); err != nil || len(page.Events) != 0 {
		t.Fatal(page, err)
	}
	for range 3 {
		u := registeredEventUpload(t, s, "owner")
		if err = s.SaveUpload(ctx, u); err != nil {
			t.Fatal(err)
		}
	}
	page, err = s.ListUploadEvents(ctx, "owner", "root", cursor, 10)
	if !errors.Is(err, ErrEventCursorExpired) {
		t.Fatal(page, err)
	}
	page, err = s.ListUploadEvents(ctx, "owner", "root", 0, 10)
	if err != nil || len(page.Events) != 3 || page.RemovedCount != 2 {
		t.Fatal(page, err)
	}
	if err = s.SaveUpload(ctx, first); err != nil {
		t.Fatal(err)
	}
	page, err = s.ListUploadEvents(ctx, "owner", "root", 0, 10)
	if err != nil || len(page.Events) != 3 || page.Events[0].SourceID == first.ID {
		t.Fatal("pruned source was emitted twice", page, err)
	}
	if _, err = s.ListUploadEvents(ctx, "owner", "root", 1000000, 10); !errors.Is(err, ErrEventCursorExpired) {
		t.Fatal(err)
	}
}

func TestUploadEventTimeRetentionAndDisabledRoots(t *testing.T) {
	s := newEventStore(t, 10)
	ctx := context.Background()
	u := registeredEventUpload(t, s, "owner")
	s.SaveUpload(ctx, u)
	if _, err := s.db.Exec("UPDATE upload_events SET committed_ms=?", time.Now().Add(-8*24*time.Hour).UnixMilli()); err != nil {
		t.Fatal(err)
	}
	page, err := s.ListUploadEvents(ctx, u.Owner, u.RootID, 0, 10)
	if err != nil || len(page.Events) != 0 || page.RemovedCount != 1 {
		t.Fatal(page, err)
	}
	plain, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer plain.Close()
	u = registeredEventUpload(t, plain, "owner")
	if err = plain.SaveUpload(ctx, u); err != nil {
		t.Fatal(err)
	}
	var count int
	plain.db.QueryRow("SELECT count(*) FROM upload_events").Scan(&count)
	if count != 0 {
		t.Fatal(count)
	}
}

func TestProtocolEventRequiresVerifiedACLAndPreservesSequence(t *testing.T) {
	s := newEventStore(t, 10)
	ctx := context.Background()
	u, _, err := s.RegisterProtocolUpload(ctx, ProtocolUpload{ID: ID(), Owner: "owner", RootID: "root", RootRevision: "revision", Protocol: "webdav", Path: "video.mp4", ExpectedSize: 4}, ID(), "fingerprint", 10)
	if err != nil {
		t.Fatal(err)
	}
	u.State = "completed"
	u.FinalPath = u.Path
	u.DataIdentity = "data"
	u.RemoteDataIdentity = "remote-data"
	u.FinalVersion = "version"
	if s.SaveProtocolUpload(ctx, u) == nil {
		t.Fatal("emitted before ACL verification")
	}
	u.ACLRestored = true
	if err = s.SaveProtocolUpload(ctx, u); err != nil {
		t.Fatal(err)
	}
	u.CleanupError = "cleanup_pending"
	if err = s.SaveProtocolUpload(ctx, u); err != nil {
		t.Fatal(err)
	}
	page, err := s.ListUploadEvents(ctx, u.Owner, u.RootID, 0, 10)
	if err != nil || len(page.Events) != 1 || page.Events[0].SourceKind != "protocol_upload" || page.Events[0].TransportHint != "webdav" {
		t.Fatal(page, err)
	}
	if page.Events[0].ObjectID != eventObject(u.RootRevision, u.RemoteDataIdentity) {
		t.Fatal("event identity differs from the NAS backend")
	}
	stored, _ := s.GetProtocolUpload(ctx, u.ID, u.Owner)
	if stored.EventSequence != page.Events[0].Sequence {
		t.Fatal(stored.EventSequence)
	}
}

func TestSchemaThreeMigrationKeepsTasksWithoutInventingEvents(t *testing.T) {
	directory := t.TempDir()
	s, err := Open(directory)
	if err != nil {
		t.Fatal(err)
	}
	u := registeredEventUpload(t, s, "owner")
	s.SaveUpload(context.Background(), u)
	p, _, err := s.RegisterProtocolUpload(context.Background(), ProtocolUpload{ID: ID(), Owner: "owner", RootID: "root"}, ID(), "fingerprint", 10)
	if err != nil {
		t.Fatal(err)
	}
	instance := s.InstanceID
	removeUploadEventSchema(t, s)
	s.db.Exec("PRAGMA user_version=3")
	s.Close()
	s, err = OpenWithUploadEvents(directory, UploadEventPolicy{RootIDs: []string{"root"}, MaxRecords: 10, RetentionDays: 7})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	kept, err := s.GetUpload(context.Background(), u.ID, u.Owner)
	if err != nil || kept.State != "completed" || s.InstanceID != instance {
		t.Fatal(kept.State, err)
	}
	if _, err = s.GetProtocolUpload(context.Background(), p.ID, p.Owner); err != nil {
		t.Fatal(err)
	}
	page, err := s.ListUploadEvents(context.Background(), u.Owner, u.RootID, 0, 10)
	if err != nil || len(page.Events) != 0 {
		t.Fatal(page, err)
	}
}
