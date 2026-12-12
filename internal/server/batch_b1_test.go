package server

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http/httptest"
	"os"
	"slices"
	"testing"
	"time"

	"github.com/a01lu01/nas-file-manager-server/internal/config"
	"github.com/a01lu01/nas-file-manager-server/internal/files"
	"github.com/a01lu01/nas-file-manager-server/internal/store"
)

func TestAbandonedWebDAVUploadOnlyRemovesRecordedPartialObject(t *testing.T) {
	f, local, remote, _, _ := protocolFixture(t)
	ticket := uploadTicket{ID: store.ID(), Owner: "oa", UID: uint32(os.Getuid()), Binding: "scope",
		deferredUploadInput: deferredUploadInput{RootID: "test", Target: "new.jpg", Protocol: "webdav", Size: 10}}
	ctx := t.Context()
	old := ticket.temporary()
	if err := local.FS.WriteFile(old, []byte("part"), 0600); err != nil {
		t.Fatal(err)
	}
	before, err := f.app.recordAbandonedUpload(ctx, ticket, local, remote)
	if err != nil || before.ExpectedSize != 4 || before.DeferredCleanup != "awaiting_replacement" {
		t.Fatal(before, err)
	}
	duplicate, err := f.app.recordAbandonedUpload(ctx, ticket, local, remote)
	if err != nil || duplicate.DataIdentity != before.DataIdentity {
		t.Fatal(duplicate, err)
	}
	next := before
	next.ID, next.DeferredCleanup, next.State = store.ID(), "", "completed"
	next.ACLRestored, next.FinalPath, next.FinalVersion = true, ticket.Target, "final-version"
	next.RemoteDataIdentity, next.DataIdentity = "replacement-remote", "replacement-local"
	if !validCleanupReplacement(before, next) {
		t.Fatal("valid successor rejected")
	}
	next.UID++
	if validCleanupReplacement(before, next) {
		t.Fatal("successor from another account accepted")
	}
	if err := local.FS.WriteFile(ticket.Target, []byte("new file"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := local.FS.WriteFile(old, []byte("still writing"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := f.app.removeAbandonedUpload(ctx, &before, local, remote, func() bool { return true }); !errors.Is(err, files.ErrChanged) {
		t.Fatal("modified old object must stay in place", err)
	}
	if result, _ := local.FS.ReadFile(old); string(result) != "still writing" {
		t.Fatal("changed upload was removed")
	}
	another := ticket
	another.ID = store.ID()
	if err := local.FS.WriteFile(another.temporary(), []byte("part"), 0600); err != nil {
		t.Fatal(err)
	}
	item, err := f.app.recordAbandonedUpload(ctx, another, local, remote)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.app.removeAbandonedUpload(ctx, &item, local, remote, func() bool { return true }); err != nil {
		t.Fatal(err)
	}
	persisted, err := f.app.store.GetProtocolUpload(ctx, item.ID, item.Owner)
	if err != nil || persisted.DeferredCleanup != "cleaned" {
		t.Fatal(persisted, err)
	}
	if _, err := local.Stat(another.temporary()); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("old partial still present", err)
	}
	if result, _ := local.FS.ReadFile(ticket.Target); string(result) != "new file" {
		t.Fatal("verified replacement was altered")
	}
}

func TestPlacementUsesReadbackAndKeepsExistingNames(t *testing.T) {
	f := newFixture(t)
	root := f.app.roots["test"]
	payload := []byte("sealed media")
	digest := sha256.Sum256(payload)
	args := jobRequest{RootID: "test", Source: "photo.heic", TargetParent: ".", TargetName: "photo.jpg"}
	if err := root.FS.WriteFile("photo.heic", []byte("original"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := root.FS.WriteFile("photo.jpg", []byte("existing"), 0600); err != nil {
		t.Fatal(err)
	}
	execute := func(data []byte) (*execution, error) {
		x := &execution{server: f.app, ctx: t.Context(), root: root, request: args,
			job: store.Job{ID: store.ID(), Owner: "oa", Kind: "copy"}, lastPoll: time.Now()}
		err := x.placeMediaFile(bytes.NewReader(data), int64(len(data)), hex.EncodeToString(digest[:]), func() error { return nil })
		return x, err
	}
	x, err := execute([]byte("wrong digest"))
	if err == nil || x.result.TargetPath != "" {
		t.Fatal("accepted damaged data", err, x.result)
	}
	x, err = execute(payload)
	if err != nil || x.result.TargetPath != "photo (1).jpg" || x.result.TargetVersion == "" {
		t.Fatal(err, x.result)
	}
	for name, expected := range map[string]string{"photo.heic": "original", "photo.jpg": "existing", x.result.TargetPath: string(payload)} {
		if got, err := root.FS.ReadFile(name); err != nil || string(got) != expected {
			t.Fatalf("unexpected %s: %q, %v", name, got, err)
		}
	}
}

func TestShareEgressWaitCancelsAndCountersAreReleased(t *testing.T) {
	s := &Server{config: config.Config{VideoSharing: &config.VideoSharing{
		EgressBytesPerSec: 64 << 10, ViewerBytesPerSec: 64 << 10, RevalidateRangeCache: true,
	}}}
	r := httptest.NewRequest("GET", "/play/token", nil)
	w := httptest.NewRecorder()
	ctx, cancel := context.WithCancel(t.Context())
	wrapped, release := s.shareMediaWriter(ctx, w, r, "share", visitor{ID: "viewer"}, time.Now().Add(time.Minute).UnixMilli())
	if w.Header().Get("Cache-Control") != "private, no-cache" {
		t.Fatal("authenticated response cannot revalidate")
	}
	cancel()
	if _, err := wrapped.Write(make([]byte, shareWriteChunk)); !errors.Is(err, context.Canceled) || w.Body.Len() != 0 {
		t.Fatal("cancelled playback wrote bytes", err)
	}
	release()
	if len(s.shareEgress.viewers) != 0 {
		t.Fatal("viewer counter outlived request")
	}
}

func TestDDNSCandidatesKeepHTTPSPortAndProxyPath(t *testing.T) {
	records, err := parseDDNSRecords([]byte(`{"records":[{"hostname":"NAS.example.org."},{"hostname":"nas.example.org"},
		{"hostname":"disabled.example.org","enabled":false},{"hostname":"example.org:5050"},{"hostname":"192.0.2.4"},
		{"hostname":"escape.example.org/path"},{"hostname":"user@host.example.org"}]}`))
	if err != nil {
		t.Fatal(err)
	}
	result := ddnsCandidates("https://local.example.org:5301/nfm-dev/", records)
	if !slices.Equal(result, []string{"https://nas.example.org:5301/nfm-dev/"}) {
		t.Fatal(result)
	}
}
