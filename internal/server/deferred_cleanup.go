package server

import (
	"context"
	"errors"
	"net/http"
	"os"
	"path"
	"time"

	"github.com/a01lu01/nas-file-manager-server/internal/files"
	"github.com/a01lu01/nas-file-manager-server/internal/store"
)

type deferredCleanupInput struct {
	Ticket            string `json:"ticket"`
	ReplacementTicket string `json:"replacement_ticket,omitempty"`
}

func cleanupView(u store.ProtocolUpload) map[string]any {
	state := u.DeferredCleanup
	if u.CleanupError != "" || state == "removing" {
		state = "needs_verification"
	}
	return map[string]any{"id": u.ID, "state": state, "error_code": u.CleanupError}
}

func (s *Server) cleanupDeferredUpload(w http.ResponseWriter, r *http.Request) {
	auth, ok := s.authenticate(w, r)
	if !ok {
		return
	}
	var input deferredCleanupInput
	if !decode(w, r, &input) {
		return
	}
	old, ok := s.decodeUploadTicket(input.Ticket)
	if !ok || old.Protocol != "webdav" || old.Owner != auth.principal.ID || old.UID != auth.uid {
		fail(w, r, "permission_denied")
		return
	}
	binding, code := s.deferredBinding(auth, old.deferredUploadInput)
	if code != "" || old.Binding != binding {
		fail(w, r, "permission_denied")
		return
	}
	ctx, stop := files.Deadline(r.Context())
	defer stop()
	unlock, err := s.rootSlot(ctx, old.RootID)
	if err != nil {
		fail(w, r, files.Code(err))
		return
	}
	defer unlock()
	u, err := s.store.GetProtocolUpload(ctx, old.ID, old.Owner)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		fail(w, r, "storage_failure")
		return
	}
	if u.ID != "" && u.DeferredCleanup == "" {
		fail(w, r, "conflict")
		return
	}
	if u.ID == "" && (old.Expires <= time.Now().UnixMilli() || input.ReplacementTicket != "") {
		fail(w, r, "not_found")
		return
	}
	if u.ID != "" && (input.ReplacementTicket == "" || u.DeferredCleanup == "cleaned" || u.DeferredCleanup == "already_missing") {
		send(w, http.StatusOK, cleanupView(u))
		return
	}
	if !s.active(auth, old.RootID, "upload") {
		fail(w, r, "permission_denied")
		return
	}
	local := s.delegates[old.RootID]
	remote, release, err := s.openRoot(ctx, auth.principal, old.RootID)
	if err != nil {
		fail(w, r, files.Code(err))
		return
	}
	defer release()
	if u.ID == "" {
		u, err = s.recordAbandonedUpload(ctx, old, local, remote)
		if err != nil {
			fail(w, r, files.Code(err))
			return
		}
		send(w, http.StatusCreated, cleanupView(u))
		return
	}
	replacement, ok := s.decodeUploadTicket(input.ReplacementTicket)
	if !ok || replacement.ID == old.ID || replacement.Owner != old.Owner || replacement.UID != old.UID ||
		replacement.Binding != binding || replacement.deferredUploadInput != old.deferredUploadInput {
		fail(w, r, "permission_denied")
		return
	}
	result, err := s.store.GetProtocolUpload(ctx, replacement.ID, old.Owner)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		fail(w, r, "storage_failure")
		return
	}
	if !validCleanupReplacement(u, result) {
		fail(w, r, "precondition_failed")
		return
	}
	final, err := remote.Stat(result.FinalPath)
	if err != nil || final.Directory || final.Size != replacement.Size || final.Identity != result.RemoteDataIdentity || final.Version != result.FinalVersion {
		fail(w, r, "precondition_failed")
		return
	}
	err = s.removeAbandonedUpload(ctx, &u, local, remote, func() bool { return s.active(auth, old.RootID, "upload") })
	if err != nil {
		u.CleanupError = files.Code(err)
		if s.persistProtocol(&u) != nil {
			fail(w, r, "storage_failure")
			return
		}
	}
	send(w, http.StatusOK, cleanupView(u))
}

func validCleanupReplacement(old, next store.ProtocolUpload) bool {
	return next.ID != "" && next.ID != old.ID && next.Deferred && next.DeferredCleanup == "" &&
		next.State == "completed" && next.ACLRestored && next.Owner == old.Owner && next.UID == old.UID &&
		next.RootID == old.RootID && next.RootRevision == old.RootRevision && next.LocalRevision == old.LocalRevision &&
		next.Protocol == old.Protocol && next.Path == old.Path && next.ParentIdentity == old.ParentIdentity &&
		next.FinalPath != "" && next.FinalVersion != "" && next.RemoteDataIdentity != "" && next.DataIdentity != "" && next.DataIdentity != old.DataIdentity
}

// Registration is requested after the client has closed the failed writer and
// before a successor writes. Capture the actual partial object, not its intended size.
func (s *Server) recordAbandonedUpload(ctx context.Context, ticket uploadTicket, local, remote *files.Root) (store.ProtocolUpload, error) {
	parentName := path.Dir(ticket.Target)
	parent, err := local.Stat(parentName)
	if err != nil {
		return store.ProtocolUpload{}, err
	}
	if !parent.Directory || parent.Identity == "" {
		return store.ProtocolUpload{}, files.ErrChanged
	}
	u := store.ProtocolUpload{ID: ticket.ID, Deferred: true, Owner: ticket.Owner, UID: ticket.UID,
		RootID: ticket.RootID, Protocol: ticket.Protocol, Path: ticket.Target, Namespace: ticket.temporary(),
		RootRevision: remote.Revision, LocalRevision: local.Revision, ParentIdentity: parent.Identity,
		DeferredCleanup: "awaiting_replacement"}
	if err := local.Check(u.Namespace); err != nil && !errors.Is(err, os.ErrNotExist) {
		return u, err
	}
	raw, err := local.FS.Lstat(u.Namespace)
	switch {
	case errors.Is(err, os.ErrNotExist):
		u.DeferredCleanup = "already_missing"
	case err != nil:
		return u, err
	default:
		if err := checkPayload(raw, ticket.UID); err != nil {
			return u, err
		}
		localInfo := files.Describe(raw)
		remoteInfo, err := remote.Stat(u.Namespace)
		if err != nil || remoteInfo.Directory || remoteInfo.Identity == "" || remoteInfo.Size != localInfo.Size ||
			localInfo.Identity == "" || localInfo.Size > ticket.Size {
			return u, files.ErrChanged
		}
		u.DataIdentity, u.ExpectedSize, u.DataModifiedNS = localInfo.Identity, localInfo.Size, raw.ModTime().UnixNano()
		u.RemoteDataIdentity = remoteInfo.Identity
	}
	saved, _, err := s.store.RegisterProtocolUpload(ctx, u, "deferred-cleanup-"+ticket.ID, ticket.Binding, s.config.MaxActiveUploads)
	return saved, err
}

// Stage under a private directory before removal. A racing replacement may be
// staged by rename, but is restored without overwrite and never removed.
func (s *Server) removeAbandonedUpload(ctx context.Context, u *store.ProtocolUpload, local, remote *files.Root, active func() bool) error {
	if err := protocolParent(local, remote, *u); err != nil {
		return err
	}
	if ctx.Err() != nil || !active() {
		return os.ErrPermission
	}
	if u.StageDirectory == "" {
		directory, err := local.PrepareInternal("cleanup", u.ID)
		if err != nil {
			return err
		}
		u.StageDirectory, u.StagedNamespace = directory, path.Join(directory, protocolPayload)
		if err := s.persistProtocol(u); err != nil {
			_ = local.FS.Remove(directory)
			return err
		}
	}
	directory, err := local.FS.Lstat(u.StageDirectory)
	if err != nil || !directory.IsDir() || !local.PrivateDirectory(u.StageDirectory, directory) || local.Check(u.StageDirectory) != nil {
		return files.ErrOutcomeUncertain
	}
	_, err = protocolData(local, u.StagedNamespace, *u)
	if errors.Is(err, os.ErrNotExist) && u.DeferredCleanup != "removing" {
		if _, err = protocolData(local, u.Namespace, *u); err != nil {
			if errors.Is(err, os.ErrNotExist) {
				return s.finishAbandonedCleanup(u, local, "already_missing")
			}
			return err
		}
		current, err := remote.Stat(u.Namespace)
		if err != nil || current.Identity != u.RemoteDataIdentity || current.Size != u.ExpectedSize {
			return files.ErrChanged
		}
		if ctx.Err() != nil || !active() {
			return os.ErrPermission
		}
		if err = local.RenameExclusive(u.Namespace, u.StagedNamespace); err != nil {
			return err
		}
		if _, err = protocolData(local, u.StagedNamespace, *u); err != nil {
			_ = local.RenameExclusiveWithParent(u.StagedNamespace, u.Namespace, u.ParentIdentity)
			return files.ErrChanged
		}
	} else if errors.Is(err, os.ErrNotExist) && u.DeferredCleanup == "removing" {
		return s.finishAbandonedCleanup(u, local, "cleaned")
	} else if err != nil {
		return err
	}
	if ctx.Err() != nil || !active() {
		return os.ErrPermission
	}
	u.DeferredCleanup = "removing"
	if err := s.persistProtocol(u); err != nil {
		return err
	}
	if _, err := protocolData(local, u.StagedNamespace, *u); err != nil {
		return err
	}
	if err := local.FS.Remove(u.StagedNamespace); err != nil {
		return err
	}
	return s.finishAbandonedCleanup(u, local, "cleaned")
}

func (s *Server) finishAbandonedCleanup(u *store.ProtocolUpload, local *files.Root, result string) error {
	if err := local.SyncDirectory(u.StageDirectory); err != nil {
		return err
	}
	if err := local.SyncDirectory(path.Dir(u.Namespace)); err != nil {
		return err
	}
	u.DeferredCleanup, u.CleanupError = result, ""
	if err := s.persistProtocol(u); err != nil {
		return err
	}
	_ = local.FS.Remove(u.StageDirectory)
	return nil
}
