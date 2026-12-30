package server

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path"
	"strings"
	"time"

	"github.com/a01lu01/nas-file-manager-server/internal/files"
	"github.com/a01lu01/nas-file-manager-server/internal/store"
)

const protocolPayload = "content.uploading"

type protocolUploadView struct {
	TaskNumber    string `json:"task_number,omitempty"`
	ID            string `json:"id"`
	RootID        string `json:"root_id"`
	Protocol      string `json:"protocol"`
	Path          string `json:"path"`
	TemporaryPath string `json:"temporary_path"`
	ExpectedSize  int64  `json:"expected_size"`
	ReceivedBytes int64  `json:"received_bytes"`
	State         string `json:"state"`
	FinalPath     string `json:"final_path,omitempty"`
	ErrorCode     string `json:"error_code,omitempty"`
	CleanupError  string `json:"cleanup_error_code,omitempty"`
	CreatedMS     int64  `json:"created_ms"`
	UpdatedMS     int64  `json:"updated_ms"`
}

func (s *Server) persistProtocol(u *store.ProtocolUpload) error {
	u.UpdatedMS = time.Now().UnixMilli()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	return s.store.SaveProtocolUpload(ctx, *u)
}

func protocolView(u store.ProtocolUpload, root *files.Root) protocolUploadView {
	view := protocolUploadView{TaskNumber: u.TaskNumber, ID: u.ID, RootID: u.RootID, Protocol: u.Protocol, Path: u.Path, ExpectedSize: u.ExpectedSize, State: u.State, FinalPath: u.FinalPath, ErrorCode: u.ErrorCode, CleanupError: u.CleanupError, CreatedMS: u.CreatedMS, UpdatedMS: u.UpdatedMS}
	if u.State == "registered" {
		view.TemporaryPath = path.Join(u.Namespace, protocolPayload)
	}
	if u.State == "completed" {
		view.ReceivedBytes = u.ExpectedSize
		return view
	}
	if u.Deferred || u.State == "failed" || u.State == "cancelled" || root == nil {
		return view
	}
	if u.FinalPath != "" && u.DataIdentity != "" {
		if _, err := protocolData(root, u.FinalPath, u); err == nil {
			view.ReceivedBytes = u.ExpectedSize
			return view
		}
	}
	location := u.Namespace
	if u.StagedNamespace != "" {
		if _, err := root.FS.Lstat(u.StagedNamespace); err == nil {
			location = u.StagedNamespace
		}
	}
	if err := checkNamespace(root, location, u); err != nil {
		view.State = "needs_verification"
		view.ErrorCode = "upload_result_uncertain"
		return view
	}
	info, err := root.FS.Lstat(path.Join(location, protocolPayload))
	if errors.Is(err, os.ErrNotExist) {
		return view
	}
	if err != nil || checkPayload(info, u.UID) != nil {
		view.State = "needs_verification"
		view.ErrorCode = "upload_result_uncertain"
		return view
	}
	view.ReceivedBytes = info.Size()
	return view
}

func checkPayload(info os.FileInfo, uid uint32) error {
	owner, links, ok := files.LocalOwnership(info)
	if !ok || !info.Mode().IsRegular() || owner != uid || links != 1 {
		return files.ErrChanged
	}
	return nil
}

func checkNamespace(root *files.Root, name string, u store.ProtocolUpload) error {
	if root == nil || root.Revision != u.LocalRevision {
		return files.ErrChanged
	}
	if err := root.Check(name); err != nil {
		return err
	}
	info, err := root.FS.Lstat(name)
	if err != nil {
		return err
	}
	owner, _, ok := files.LocalOwnership(info)
	if !ok || !info.IsDir() || owner != u.UID || files.Describe(info).Identity != u.NamespaceIdentity {
		return files.ErrChanged
	}
	return nil
}

func (s *Server) protocolAccess(w http.ResponseWriter, r *http.Request, permission string) (store.ProtocolUpload, *files.Root, requestAuth, func(), bool) {
	auth, ok := s.authenticate(w, r)
	if !ok {
		return store.ProtocolUpload{}, nil, requestAuth{}, nil, false
	}
	if auth.token == "" || !s.validSessionUID(auth.uid) {
		fail(w, r, "permission_denied")
		return store.ProtocolUpload{}, nil, requestAuth{}, nil, false
	}
	u, err := s.store.GetProtocolUpload(r.Context(), r.PathValue("id"), auth.principal.ID)
	if err != nil {
		fail(w, r, "not_found")
		return store.ProtocolUpload{}, nil, requestAuth{}, nil, false
	}
	root := s.delegates[u.RootID]
	definition, exists := s.definition(u.RootID)
	if root == nil || !exists || definition.ReadOnly || !permitted(auth.principal, u.RootID, "upload") || !u.Deferred && permission != "" && !permitted(auth.principal, u.RootID, permission) {
		fail(w, r, "permission_denied")
		return store.ProtocolUpload{}, nil, requestAuth{}, nil, false
	}
	if u.Deferred && (auth.clientID == "" || !s.protocolMapped(auth, u.RootID, u.Protocol) || permission == "upload_finalize") {
		fail(w, r, "capability_unavailable")
		return store.ProtocolUpload{}, nil, requestAuth{}, nil, false
	}
	if u.UID != auth.uid || u.LocalRevision != root.Revision {
		fail(w, r, "upload_result_uncertain")
		return store.ProtocolUpload{}, nil, requestAuth{}, nil, false
	}
	release := func() {}
	if permission != "" {
		unlock, err := s.uploadLocks.acquire(r.Context(), "protocol-"+u.ID)
		if err != nil {
			fail(w, r, files.Code(err))
			return store.ProtocolUpload{}, nil, requestAuth{}, nil, false
		}
		rootUnlock, err := s.rootSlot(r.Context(), u.RootID)
		if err != nil {
			unlock()
			fail(w, r, files.Code(err))
			return store.ProtocolUpload{}, nil, requestAuth{}, nil, false
		}
		release = func() { rootUnlock(); unlock() }
		u, err = s.store.GetProtocolUpload(r.Context(), u.ID, auth.principal.ID)
		if err != nil {
			release()
			fail(w, r, "storage_failure")
			return store.ProtocolUpload{}, nil, requestAuth{}, nil, false
		}
	}
	return u, root, auth, release, true
}

func (s *Server) listProtocolUploads(w http.ResponseWriter, r *http.Request) {
	auth, ok := s.authenticate(w, r)
	if !ok {
		return
	}
	uploads, err := s.store.ListProtocolUploads(r.Context(), auth.principal.ID)
	if err != nil {
		fail(w, r, "storage_failure")
		return
	}
	views := []protocolUploadView{}
	for _, u := range uploads {
		views = append(views, protocolView(u, s.delegates[u.RootID]))
	}
	send(w, http.StatusOK, map[string]any{"uploads": views})
}

func (s *Server) getProtocolUpload(w http.ResponseWriter, r *http.Request) {
	u, root, _, release, ok := s.protocolAccess(w, r, "")
	if !ok {
		return
	}
	defer release()
	send(w, http.StatusOK, protocolView(u, root))
}

func (s *Server) registerProtocolUpload(w http.ResponseWriter, r *http.Request) {
	auth, ok := s.authenticate(w, r)
	if !ok {
		return
	}
	var input struct {
		RootID   string `json:"root_id"`
		Path     string `json:"path"`
		Size     int64  `json:"size_bytes"`
		Protocol string `json:"protocol"`
	}
	if !decode(w, r, &input) {
		return
	}
	definition, exists := s.definition(input.RootID)
	local := s.delegates[input.RootID]
	if !exists || !s.protocolDelegationAllowed(auth, definition) || !permitted(auth.principal, input.RootID, "upload_finalize") {
		fail(w, r, "permission_denied")
		return
	}
	if _, err := files.Path(input.Path, false); err != nil {
		fail(w, r, "invalid_path")
		return
	}
	if input.Protocol != "smb" && input.Protocol != "webdav" {
		fail(w, r, "invalid_request")
		return
	}
	if !s.protocolMapped(auth, input.RootID, input.Protocol) {
		fail(w, r, "capability_unavailable")
		return
	}
	if input.Size < 0 || input.Size > s.config.MaxUploadBytes {
		fail(w, r, "too_large")
		return
	}
	key := r.Header.Get("Idempotency-Key")
	if len(key) < 8 || len(key) > 128 || strings.ContainsAny(key, "\r\n\x00") {
		fail(w, r, "invalid_request")
		return
	}
	unlock, err := s.rootSlot(r.Context(), input.RootID)
	if err != nil {
		fail(w, r, files.Code(err))
		return
	}
	defer unlock()
	remote, release, err := s.openRoot(r.Context(), auth.principal, input.RootID)
	if err != nil {
		fail(w, r, files.Code(err))
		return
	}
	defer release()
	parent, err := local.Stat(path.Dir(input.Path))
	if err != nil || !parent.Directory {
		if err == nil {
			err = files.ErrInvalidPath
		}
		fail(w, r, files.Code(err))
		return
	}
	id := store.ID()
	u := store.ProtocolUpload{ID: id, Owner: auth.principal.ID, ClientID: auth.clientID, RootID: input.RootID, Protocol: input.Protocol, Path: input.Path, ExpectedSize: input.Size, UID: auth.uid, RootRevision: remote.Revision, LocalRevision: local.Revision, ParentIdentity: parent.Identity, Namespace: path.Join(path.Dir(input.Path), files.UploadPrefix+id)}
	body, _ := json.Marshal(input)
	sum := sha256.Sum256([]byte(remote.Revision + local.Revision + auth.clientID + string(body)))
	u, created, err := s.store.RegisterProtocolUpload(r.Context(), u, key, hex.EncodeToString(sum[:]), s.config.MaxActiveUploads)
	if err != nil {
		code := "storage_failure"
		if errors.Is(err, store.ErrConflict) {
			code = "idempotency_conflict"
		}
		if errors.Is(err, store.ErrQueueFull) {
			code = "queue_full"
		}
		fail(w, r, code)
		return
	}
	if !created {
		send(w, http.StatusOK, protocolView(u, local))
		return
	}
	if err = s.prepareProtocolNamespace(remote, local, &u); err != nil {
		u.State = "needs_verification"
		u.ErrorCode = files.Code(err)
		if _, check := local.FS.Lstat(u.Namespace); errors.Is(check, os.ErrNotExist) && u.ProbePath == "" {
			u.State = "failed"
		}
		s.persistProtocol(&u)
		fail(w, r, u.ErrorCode)
		return
	}
	u.State = "registered"
	if err = s.persistProtocol(&u); err != nil {
		fail(w, r, "storage_failure")
		return
	}
	send(w, http.StatusCreated, protocolView(u, local))
}

func (s *Server) prepareProtocolNamespace(remote, local *files.Root, u *store.ProtocolUpload) error {
	acl, owner, err := s.protocolTemplate(remote, local, u)
	if err != nil {
		return err
	}
	u.TemplateACL = acl
	if err = remote.FS.Mkdir(u.Namespace, 0700); err != nil {
		return err
	}
	remoteInfo, err := remote.Stat(u.Namespace)
	if err != nil {
		return err
	}
	info, err := local.FS.Lstat(u.Namespace)
	if err != nil {
		return err
	}
	uid, _, valid := files.LocalOwnership(info)
	if !valid || !info.IsDir() || uid != u.UID {
		return files.ErrChanged
	}
	u.NamespaceIdentity = files.Describe(info).Identity
	u.RemoteNamespaceIdentity = remoteInfo.Identity
	if err = s.persistProtocol(u); err != nil {
		return err
	}
	marker := path.Join(u.Namespace, "owner.probe")
	var nonce [32]byte
	if _, err = rand.Read(nonce[:]); err != nil {
		return err
	}
	file, err := local.FS.OpenFile(marker, os.O_CREATE|os.O_EXCL|os.O_RDWR, 0644)
	if err != nil {
		return err
	}
	markerInfo, err := file.Stat()
	if err != nil {
		file.Close()
		return err
	}
	u.MarkerIdentity = files.Describe(markerInfo).Identity
	if err = s.persistProtocol(u); err != nil {
		file.Close()
		return err
	}
	_, writeErr := file.Write(nonce[:])
	syncErr := file.Sync()
	file.Close()
	if writeErr != nil {
		return writeErr
	}
	if syncErr != nil {
		return syncErr
	}
	reader, _, err := remote.OpenRegular(marker)
	if err != nil {
		return err
	}
	data, err := io.ReadAll(io.LimitReader(reader, 33))
	reader.Close()
	if err != nil {
		return err
	}
	if !bytes.Equal(data, nonce[:]) {
		return files.ErrChanged
	}
	security, err := remote.SecuritySnapshot(marker)
	if err != nil {
		return err
	}
	serviceSID, err := files.SecurityOwner(security)
	if err != nil {
		return err
	}
	if err = removeClaimedProbe(local, marker, u.MarkerIdentity); err != nil {
		return err
	}
	u.MarkerIdentity = ""
	if err = remote.ProtectUploadNamespace(u.Namespace, owner, serviceSID); err != nil {
		return err
	}
	if err = checkNamespace(local, u.Namespace, *u); err != nil {
		return err
	}
	confirmed, err := remote.Stat(u.Namespace)
	if err != nil {
		return err
	}
	if confirmed.Identity != u.RemoteNamespaceIdentity {
		return files.ErrChanged
	}
	return nil
}

// The template is created with the caller's NAS identity in the destination
// parent. Its data proves the local mapping and its ACL captures current policy.
func (s *Server) protocolTemplate(remote, local *files.Root, u *store.ProtocolUpload) ([]byte, string, error) {
	if err := s.cleanupProtocolProbe(local, u); err != nil {
		return nil, "", err
	}
	name := path.Join(path.Dir(u.Path), files.UploadPrefix+"probe-"+u.ID)
	u.ProbePath = name
	if err := s.persistProtocol(u); err != nil {
		return nil, "", err
	}
	var nonce [32]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		return nil, "", err
	}
	file, err := remote.FS.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_RDWR, 0600)
	if err != nil {
		return nil, "", err
	}
	_, err = file.Write(nonce[:])
	if err == nil {
		err = file.Sync()
	}
	file.Close()
	if err != nil {
		return nil, "", err
	}
	info, err := remote.Stat(name)
	if err != nil {
		return nil, "", err
	}
	reader, localInfo, err := local.OpenRegular(name)
	if err != nil {
		return nil, "", err
	}
	actual, readErr := io.ReadAll(io.LimitReader(reader, 33))
	reader.Close()
	if readErr != nil {
		return nil, "", readErr
	}
	physical, err := local.FS.Lstat(name)
	if err != nil {
		return nil, "", err
	}
	if checkPayload(physical, u.UID) != nil || !bytes.Equal(actual, nonce[:]) {
		return nil, "", files.ErrChanged
	}
	again, err := remote.Stat(name)
	if err != nil || again.Identity != info.Identity {
		if err != nil {
			return nil, "", err
		}
		return nil, "", files.ErrChanged
	}
	u.ProbeIdentity = localInfo.Identity
	if err = s.persistProtocol(u); err != nil {
		return nil, "", err
	}
	acl, err := remote.SecuritySnapshot(name)
	if err != nil {
		return nil, "", err
	}
	owner, err := files.SecurityOwner(acl)
	if err != nil {
		return nil, "", err
	}
	if err = s.cleanupProtocolProbe(local, u); err != nil {
		return nil, "", err
	}
	return acl, owner, nil
}

func (s *Server) cleanupProtocolProbe(local *files.Root, u *store.ProtocolUpload) error {
	if u.ProbePath == "" {
		return nil
	}
	if _, err := local.FS.Lstat(u.ProbePath); errors.Is(err, os.ErrNotExist) {
		u.ProbePath = ""
		u.ProbeIdentity = ""
		return s.persistProtocol(u)
	}
	if u.ProbeIdentity == "" {
		return files.ErrChanged
	}
	if err := removeClaimedProbe(local, u.ProbePath, u.ProbeIdentity); err != nil {
		return err
	}
	u.ProbePath = ""
	u.ProbeIdentity = ""
	return s.persistProtocol(u)
}

func removeClaimedProbe(root *files.Root, name, identity string) error {
	directory, err := root.PrepareInternal("cleanup", store.ID())
	if err != nil {
		return err
	}
	defer root.FS.Remove(directory)
	claimed := path.Join(directory, "probe")
	if err = root.RenameExpected(name, claimed, "", identity); err != nil {
		return err
	}
	info, err := root.Stat(claimed)
	if err != nil || info.Identity != identity {
		root.RenameExclusive(claimed, name)
		if err != nil {
			return err
		}
		return files.ErrChanged
	}
	return root.FS.Remove(claimed)
}
