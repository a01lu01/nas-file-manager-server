package server

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path"
	"strings"
	"time"

	"github.com/a01lu01/nas-file-manager-server/internal/config"
	"github.com/a01lu01/nas-file-manager-server/internal/files"
	"github.com/a01lu01/nas-file-manager-server/internal/store"
)

type deferredUploadInput struct {
	RootID   string `json:"root_id"`
	Target   string `json:"path"`
	Protocol string `json:"protocol"`
	Size     int64  `json:"size_bytes"`
}

type uploadTicket struct {
	deferredUploadInput
	ID, Owner, Binding string
	UID                uint32
	Expires            int64
}

func (ticket uploadTicket) temporary() string {
	return path.Join(path.Dir(ticket.Target), files.UploadPrefix+"deferred-"+ticket.ID+".uploading")
}

func (s *Server) uploadProof(data []byte) []byte {
	key := hmac.New(sha256.New, s.deferredKey)
	key.Write(data)
	return key.Sum(nil)
}

func (s *Server) encodeUploadTicket(ticket uploadTicket) string {
	data, _ := json.Marshal(ticket)
	return base64.RawURLEncoding.EncodeToString(data) + "." + base64.RawURLEncoding.EncodeToString(s.uploadProof(data))
}

func (s *Server) decodeUploadTicket(value string) (uploadTicket, bool) {
	var ticket uploadTicket
	if len(value) > 8192 || len(s.deferredKey) != 32 {
		return ticket, false
	}
	left, right, ok := strings.Cut(value, ".")
	data, first := base64.RawURLEncoding.DecodeString(left)
	proof, second := base64.RawURLEncoding.DecodeString(right)
	if !ok || first != nil || second != nil || !hmac.Equal(proof, s.uploadProof(data)) {
		return ticket, false
	}
	if json.Unmarshal(data, &ticket) != nil || !validVideoToken(ticket.ID, 32) {
		return uploadTicket{}, false
	}
	return ticket, true
}

func (s *Server) deferredBinding(auth requestAuth, input deferredUploadInput) (string, string) {
	definition, exists := s.definition(input.RootID)
	local := s.delegates[input.RootID]
	if auth.clientID == "" || !exists || definition.Backend != "nas_smb" || local == nil ||
		len(s.deferredKey) != 32 || !s.protocolDelegationAllowed(auth, definition) {
		return "", "permission_denied"
	}
	if _, err := files.Path(input.Target, false); err != nil || !sharePathAllowed(input.Target) {
		return "", "invalid_path"
	}
	if input.Protocol != "smb" && input.Protocol != "webdav" || !s.protocolMapped(auth, input.RootID, input.Protocol) {
		return "", "capability_unavailable"
	}
	if input.Size < 0 || input.Size > s.config.MaxUploadBytes {
		return "", "too_large"
	}
	mapping, _ := json.Marshal(definition)
	return config.KeyHash(local.Revision + string(mapping)), ""
}

func (s *Server) issueDeferredUpload(w http.ResponseWriter, r *http.Request) {
	auth, ok := s.authenticate(w, r)
	if !ok {
		return
	}
	var input deferredUploadInput
	if !decode(w, r, &input) {
		return
	}
	binding, code := s.deferredBinding(auth, input)
	if code != "" {
		fail(w, r, code)
		return
	}
	ticket := uploadTicket{deferredUploadInput: input, ID: store.ID(), Owner: auth.principal.ID, UID: auth.uid,
		Binding: binding, Expires: time.Now().Add(7 * 24 * time.Hour).UnixMilli()}
	send(w, http.StatusCreated, map[string]any{"id": ticket.ID, "ticket": s.encodeUploadTicket(ticket),
		"temporary_path": ticket.temporary(), "expires_ms": ticket.Expires})
}

func (s *Server) completeDeferredUpload(w http.ResponseWriter, r *http.Request) {
	auth, ok := s.authenticate(w, r)
	if !ok {
		return
	}
	var input struct {
		Ticket string `json:"ticket"`
		Reason string `json:"reason"`
	}
	if !decode(w, r, &input) {
		return
	}
	ticket, ok := s.decodeUploadTicket(input.Ticket)
	if !ok || ticket.Owner != auth.principal.ID || ticket.UID != auth.uid || input.Reason != "rename_permission_denied" {
		fail(w, r, "permission_denied")
		return
	}
	binding, code := s.deferredBinding(auth, ticket.deferredUploadInput)
	if code != "" || binding != ticket.Binding {
		fail(w, r, "permission_denied")
		return
	}
	ctx, stop := files.Deadline(r.Context())
	defer stop()
	unlock, err := s.rootSlot(ctx, ticket.RootID)
	if err != nil {
		fail(w, r, files.Code(err))
		return
	}
	defer unlock()
	local := s.delegates[ticket.RootID]
	current, err := s.store.GetProtocolUpload(ctx, ticket.ID, ticket.Owner)
	if errors.Is(err, store.ErrNotFound) && ticket.Expires <= time.Now().UnixMilli() {
		fail(w, r, "not_found")
		return
	}
	if current.DeferredCleanup != "" {
		fail(w, r, "conflict")
		return
	}
	if err == nil && (current.State == "completed" || current.State == "cancelled") {
		send(w, http.StatusOK, protocolView(current, local))
		return
	}
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		fail(w, r, "storage_failure")
		return
	}
	if current.State == "cancelling" {
		fail(w, r, "conflict")
		return
	}
	remote, release, err := s.openRoot(ctx, auth.principal, ticket.RootID)
	if err != nil {
		fail(w, r, files.Code(err))
		return
	}
	defer release()
	active := func() bool { return s.active(auth, ticket.RootID, "upload") }
	if current.ID == "" {
		current, code = s.startDeferred(ctx, ticket, local, remote)
		if code != "" {
			fail(w, r, code)
			return
		}
	}
	err = s.finishDeferred(ctx, &current, local, remote, active)
	if err != nil {
		code := files.Code(err)
		if errors.Is(err, files.ErrOutcomeUncertain) || current.FinalPath != "" || current.StagedNamespace != "" {
			code = "upload_result_uncertain"
			current.State = "needs_verification"
		} else {
			current.State = "failed"
		}
		current.ErrorCode = code
		_ = s.persistProtocol(&current)
		fail(w, r, code)
		return
	}
	send(w, http.StatusOK, protocolView(current, local))
}

func deferredObject(local *files.Root, name string, uid uint32, size int64) (files.Info, int64, error) {
	if err := local.Check(name); err != nil {
		return files.Info{}, 0, err
	}
	raw, err := local.FS.Lstat(name)
	if err != nil {
		return files.Info{}, 0, err
	}
	if err := checkPayload(raw, uid); err != nil {
		return files.Info{}, 0, err
	}
	if raw.Size() != size {
		return files.Info{}, 0, errProtocolIncomplete
	}
	return files.Describe(raw), raw.ModTime().UnixNano(), nil
}

func (s *Server) startDeferred(ctx context.Context, ticket uploadTicket, local, remote *files.Root) (store.ProtocolUpload, string) {
	temp := ticket.temporary()
	parent, err := local.Stat(path.Dir(ticket.Target))
	if err != nil {
		return store.ProtocolUpload{}, files.Code(err)
	}
	if !parent.Directory {
		return store.ProtocolUpload{}, "invalid_path"
	}
	info, modified, err := deferredObject(local, temp, ticket.UID, ticket.Size)
	if errors.Is(err, errProtocolIncomplete) {
		return store.ProtocolUpload{}, "upload_incomplete"
	}
	if err != nil {
		// No task is created for an already completed ordinary upload.
		return store.ProtocolUpload{}, files.Code(err)
	}
	remoteInfo, err := remote.Stat(temp)
	if err != nil || remoteInfo.Directory || remoteInfo.Size != info.Size || remoteInfo.Identity == "" {
		return store.ProtocolUpload{}, "source_changed"
	}
	u := store.ProtocolUpload{ID: ticket.ID, Deferred: true, Owner: ticket.Owner, RootID: ticket.RootID,
		Protocol: ticket.Protocol, UID: ticket.UID, Path: ticket.Target, ExpectedSize: ticket.Size,
		RootRevision: remote.Revision, LocalRevision: local.Revision, ParentIdentity: parent.Identity, Namespace: temp,
		DataIdentity: info.Identity, DataModifiedNS: modified, RemoteDataIdentity: remoteInfo.Identity}
	saved, _, err := s.store.RegisterProtocolUpload(ctx, u, "deferred-"+ticket.ID, ticket.Binding, s.config.MaxActiveUploads)
	if errors.Is(err, store.ErrQueueFull) {
		return store.ProtocolUpload{}, "queue_full"
	}
	if err != nil {
		return store.ProtocolUpload{}, "storage_failure"
	}
	return saved, ""
}

func (s *Server) finishDeferred(ctx context.Context, u *store.ProtocolUpload, local, remote *files.Root, active func() bool) error {
	if !u.Deferred || !active() || u.State == "cancelled" || u.State == "cancelling" {
		return os.ErrPermission
	}
	if err := protocolParent(local, remote, *u); err != nil {
		return err
	}
	if u.FinalPath != "" {
		_, err := protocolData(local, u.FinalPath, *u)
		if err == nil {
			return s.confirmDeferred(u, local, remote)
		}
		if err != nil && !errors.Is(err, os.ErrNotExist) && !errors.Is(err, files.ErrChanged) {
			return files.ErrOutcomeUncertain
		}
	}
	if u.StagedNamespace == "" {
		return s.beginDeferredRename(ctx, u, local, remote, active)
	}
	return s.publishDeferred(ctx, u, local, remote, active)
}

func (s *Server) beginDeferredRename(ctx context.Context, u *store.ProtocolUpload, local, remote *files.Root, active func() bool) error {
	if _, err := protocolData(local, u.Namespace, *u); err != nil {
		return err
	}
	proof, err := remote.Stat(u.Namespace)
	if err != nil || proof.Identity != u.RemoteDataIdentity || proof.Size != u.ExpectedSize {
		return files.ErrChanged
	}
	parent, err := remote.Stat(path.Dir(u.Path))
	if err != nil {
		return err
	}
	// Prove SMB and the local mapping agree and the current account can still create files.
	if _, _, err = s.protocolTemplate(remote, local, u); err != nil {
		return err
	}
	u.TemplateACL, err = remote.SecuritySnapshot(u.Namespace)
	if err != nil {
		return err
	}
	if _, err = files.SecurityProtected(u.TemplateACL); err != nil {
		return err
	}
	if _, err = protocolData(local, u.Namespace, *u); err != nil || !active() || ctx.Err() != nil {
		return files.ErrChanged
	}
	u.State = "committing"
	for number := 0; number < 100; number++ {
		if ctx.Err() != nil || !active() {
			return files.ErrOutcomeUncertain
		}
		u.FinalPath = path.Join(path.Dir(u.Path), numberedName(path.Base(u.Path), number, false))
		if err := s.persistProtocol(u); err != nil {
			return err
		}
		err = remote.RenameExpected(u.Namespace, u.FinalPath, parent.Identity, u.RemoteDataIdentity)
		if errors.Is(err, os.ErrExist) {
			u.FinalPath = ""
			continue
		}
		break
	}
	if err == nil {
		return s.confirmDeferred(u, local, remote)
	}
	if !errors.Is(err, os.ErrPermission) {
		return err
	}
	// Only the NAS's definite permission denial permits a delegated local rename.
	if _, err := protocolData(local, u.Namespace, *u); err != nil {
		return err
	}
	if err := protocolParent(local, remote, *u); err != nil || !active() {
		return files.ErrChanged
	}
	directory, err := local.PrepareInternal("deferred", u.ID)
	if err != nil {
		return err
	}
	u.StageDirectory = directory
	u.StagedNamespace = path.Join(directory, "payload")
	if err = s.persistProtocol(u); err != nil {
		return err
	}
	return s.publishDeferred(ctx, u, local, remote, active)
}

func (s *Server) publishDeferred(ctx context.Context, u *store.ProtocolUpload, local, remote *files.Root, active func() bool) error {
	info, err := local.FS.Lstat(u.StageDirectory)
	if err != nil || !info.IsDir() || info.Mode().Perm()&0077 != 0 || local.Check(u.StageDirectory) != nil {
		return files.ErrOutcomeUncertain
	}
	if _, err = protocolData(local, u.StagedNamespace, *u); errors.Is(err, os.ErrNotExist) {
		if _, err = protocolData(local, u.Namespace, *u); err != nil || ctx.Err() != nil || !active() {
			return files.ErrOutcomeUncertain
		}
		if err = local.RenameExclusive(u.Namespace, u.StagedNamespace); err != nil {
			return err
		}
	}
	if _, err := protocolData(local, u.StagedNamespace, *u); err != nil {
		// A changed source is never published. Preserve it for reconciliation.
		_ = local.RenameExclusive(u.StagedNamespace, u.Namespace)
		return files.ErrOutcomeUncertain
	}
	if err := protocolParent(local, remote, *u); err != nil || !active() || ctx.Err() != nil {
		return files.ErrOutcomeUncertain
	}
	// Publication remains in the original parent so the uploaded file retains its
	// NAS owner and inherited ACL. Nothing writes an existing destination.
	for number := 0; number < 100; number++ {
		name := path.Join(path.Dir(u.Path), numberedName(path.Base(u.Path), number, false))
		u.FinalPath = name
		if err := s.persistProtocol(u); err != nil {
			return err
		}
		err = local.RenameExpected(u.StagedNamespace, name, u.ParentIdentity, u.DataIdentity)
		if errors.Is(err, os.ErrExist) {
			continue
		}
		if err != nil {
			return err
		}
		return s.confirmDeferred(u, local, remote)
	}
	return files.ErrOutcomeUncertain
}

func (s *Server) confirmDeferred(u *store.ProtocolUpload, local, remote *files.Root) error {
	if _, err := protocolData(local, u.FinalPath, *u); err != nil {
		return files.ErrOutcomeUncertain
	}
	final, err := remote.Stat(u.FinalPath)
	if err != nil || final.Identity != u.RemoteDataIdentity || final.Size != u.ExpectedSize || final.Directory {
		return files.ErrOutcomeUncertain
	}
	acl, err := remote.SecuritySnapshot(u.FinalPath)
	if err != nil || files.VerifyUnchangedACL(u.TemplateACL, acl) != nil {
		return files.ErrOutcomeUncertain
	}
	if err := local.SyncDirectory(path.Dir(u.FinalPath)); err != nil {
		return files.ErrOutcomeUncertain
	}
	u.State, u.ErrorCode, u.ACLRestored = "completed", "", true
	u.FinalVersion, u.FinalModifiedMS = final.Version, final.ModifiedMS
	if err := s.persistProtocol(u); err != nil {
		return files.ErrOutcomeUncertain
	}
	if u.StageDirectory != "" {
		if err := local.FS.Remove(u.StageDirectory); err != nil && !errors.Is(err, os.ErrNotExist) {
			u.CleanupError = "cleanup_pending"
			_ = s.persistProtocol(u)
		}
	}
	return nil
}

// Only payload already claimed into a service-private workspace is removed by
// cancellation. An ordinary upload's original temporary path stays with its caller.
func (s *Server) cancelDeferred(u *store.ProtocolUpload, local *files.Root) error {
	if u.FinalPath != "" {
		if info, err := local.Stat(u.FinalPath); err == nil && info.Identity == u.DataIdentity ||
			err != nil && !errors.Is(err, os.ErrNotExist) {
			return files.ErrOutcomeUncertain
		}
	}
	if u.StagedNamespace != "" {
		directory, err := local.FS.Lstat(u.StageDirectory)
		if err != nil || !directory.IsDir() || directory.Mode().Perm()&0077 != 0 || local.Check(u.StageDirectory) != nil {
			return files.ErrOutcomeUncertain
		}
		_, err = protocolData(local, u.StagedNamespace, *u)
		if err == nil {
			u.State = "cancelling"
			if err := s.persistProtocol(u); err != nil {
				return err
			}
			if err := local.FS.Remove(u.StagedNamespace); err != nil {
				return err
			}
		} else if !errors.Is(err, os.ErrNotExist) || u.State != "cancelling" {
			return err
		}
	}
	if err := s.cleanupProtocolProbe(local, u); err != nil {
		return err
	}
	u.State, u.ErrorCode = "cancelled", ""
	if err := s.persistProtocol(u); err != nil {
		return err
	}
	if u.StageDirectory != "" {
		if err := local.FS.Remove(u.StageDirectory); err != nil && !errors.Is(err, os.ErrNotExist) {
			u.CleanupError = "cleanup_pending"
			return s.persistProtocol(u)
		}
	}
	return nil
}
