package server

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/a01lu01/nas-file-manager-server/internal/files"
	"github.com/a01lu01/nas-file-manager-server/internal/store"
)

type uploadRequest struct {
	RootID string `json:"root_id"`
	Path   string `json:"path"`
	Size   int64  `json:"size_bytes"`
}
type uploadAccess struct {
	upload  store.Upload
	root    *files.Root
	auth    requestAuth
	release func()
}
type uploadView struct {
	store.Upload
	*store.IntakePolicy
	SessionExpires int64  `json:"session_expires_ms,omitempty"`
	ReadyExpires   int64  `json:"ready_expires_ms,omitempty"`
	IdleExpires    int64  `json:"idle_expires_ms,omitempty"`
	Size           int64  `json:"size_bytes,omitempty"`
	Version        string `json:"version,omitempty"`
	Completed      int64  `json:"completed_ms,omitempty"`
	Retryable      bool   `json:"retryable"`
	ReceivedBytes  int64  `json:"received_bytes"`
	Integrity      string `json:"integrity"`
}

func (s *Server) listUploads(w http.ResponseWriter, r *http.Request) {
	auth, ok := s.authenticate(w, r)
	if !ok {
		return
	}
	uploads, err := s.store.ListUploads(r.Context(), auth.principal.ID)
	if err != nil {
		fail(w, r, "storage_failure")
		return
	}
	visible := uploads[:0]
	for _, u := range uploads {
		if u.Policy != nil {
			if !s.intakeAccess(auth, u) {
				continue
			}
			u.TempPath = ""
		}
		visible = append(visible, u)
	}
	send(w, http.StatusOK, map[string]any{"uploads": visible})
}

func (s *Server) rootSlot(ctx context.Context, rootID string) (func(), error) {
	select {
	case s.rootSlots[rootID] <- struct{}{}:
		return func() { <-s.rootSlots[rootID] }, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (s *Server) persistUpload(u *store.Upload) error {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	u.UpdatedMS = time.Now().UnixMilli()
	return s.store.SaveUpload(ctx, *u)
}

func (s *Server) uploadState(u store.Upload, root *files.Root) uploadView {
	view := uploadView{Upload: u, Integrity: "length_identity_and_fsync"}
	if u.Policy != nil {
		policy := *u.Policy
		policy.Seal, policy.WatchRoot, policy.WatchRevision = "", "", ""
		view.IntakePolicy = &policy
		view.TempPath = ""
		view.SessionExpires = u.CreatedMS + 7*dayMS
		view.IdleExpires = min(view.SessionExpires, policy.Last+dayMS)
		if policy.Ready != 0 {
			view.ReadyExpires = min(view.SessionExpires, policy.Ready+dayMS)
			view.IdleExpires = 0
		}
		if u.State == "completed" {
			view.Version = u.FinalVersion
			view.Completed = u.UpdatedMS
		}
		if u.State == "ready" || u.State == "completed" {
			view.Size = u.ExpectedSize
		}
		if u.State == "expired" || u.State == "cancelling" || u.State == "validating" || u.State == "committing" || u.State == "needs_verification" {
			return view
		}
		view.Retryable = u.State == "receiving" && policy.Mode == "resumable"
	}
	if root.Remote {
		view.Integrity = "length_identity_and_smb_flush"
	}
	if u.State == "completed" {
		view.ReceivedBytes = u.ExpectedSize
		return view
	}
	if u.State == "cancelled" || u.State == "failed" {
		return view
	}
	info, err := root.Stat(u.TempPath)
	if err != nil || u.Identity == "" || info.Identity != u.Identity || info.Directory {
		view.State = "needs_verification"
		view.ErrorCode = "upload_result_uncertain"
		return view
	}
	view.ReceivedBytes = info.Size
	return view
}

func (s *Server) loadUpload(w http.ResponseWriter, r *http.Request, write ...bool) (uploadAccess, bool) {
	auth, ok := r.Context().Value(directUploadContext{}).(requestAuth)
	if !ok {
		auth, ok = s.authenticate(w, r)
	}
	if !ok {
		return uploadAccess{}, false
	}
	if auth.principal.Kind == "worker" {
		setCallPermissionDeny(r, "application_grant", "check_app_grant")
		fail(w, r, "permission_denied")
		return uploadAccess{}, false
	}
	u, err := s.store.GetUpload(r.Context(), r.PathValue("id"), auth.principal.ID)
	if err != nil {
		fail(w, r, "not_found")
		return uploadAccess{}, false
	}
	setCallRoot(r, u.RootID)
	definition, exists := s.definition(u.RootID)
	if !exists || !permitted(auth.principal, u.RootID, "upload") {
		cause, hint := s.classifyRootDeny(auth, u.RootID, "upload")
		setCallPermissionDeny(r, cause, hint)
		fail(w, r, "permission_denied")
		return uploadAccess{}, false
	}
	unlock := func() {}
	if len(write) > 0 && write[0] {
		if definition.ReadOnly {
			setCallPermissionDeny(r, "read_only_root", "check_read_only_root")
			fail(w, r, "permission_denied")
			return uploadAccess{}, false
		}
		uploadUnlock, err := s.uploadLocks.acquire(r.Context(), u.ID)
		if err != nil {
			fail(w, r, files.Code(err))
			return uploadAccess{}, false
		}
		// New intake bodies only touch per-upload private staging. Serialize
		// publication separately so one slow client cannot stall the entire root.
		rootUnlock := func() {}
		if u.Policy == nil || !strings.HasSuffix(r.URL.Path, "/content") && r.Context().Value(directUploadContext{}) == nil {
			rootUnlock, err = s.rootSlot(r.Context(), u.RootID)
		}
		if err != nil {
			uploadUnlock()
			fail(w, r, files.Code(err))
			return uploadAccess{}, false
		}
		unlock = func() { rootUnlock(); uploadUnlock() }
		u, err = s.store.GetUpload(r.Context(), u.ID, auth.principal.ID)
		if err != nil {
			unlock()
			fail(w, r, "storage_failure")
			return uploadAccess{}, false
		}
	}
	root, release, err := s.openRoot(r.Context(), auth.principal, u.RootID)
	if err != nil {
		unlock()
		if files.Code(err) == "permission_denied" {
			setCallPermissionDeny(r, "service_account_fs", "check_service_account_acl")
		}
		fail(w, r, files.Code(err))
		return uploadAccess{}, false
	}
	cleanup := func() { release(); unlock() }
	if root.Revision != u.RootRevision {
		cleanup()
		fail(w, r, "upload_result_uncertain")
		return uploadAccess{}, false
	}
	if !s.active(auth, u.RootID, "upload") {
		cleanup()
		cause, hint := s.classifyRootDeny(auth, u.RootID, "upload")
		setCallPermissionDeny(r, cause, hint)
		fail(w, r, "permission_denied")
		return uploadAccess{}, false
	}
	if u.Policy != nil && !s.intakeAccess(auth, u) {
		cleanup()
		fail(w, r, "permission_denied")
		return uploadAccess{}, false
	}
	return uploadAccess{upload: u, root: root, auth: auth, release: cleanup}, true
}

func (s *Server) lockedUpload(w http.ResponseWriter, r *http.Request) (uploadAccess, func(), bool) {
	access, ok := s.loadUpload(w, r, true)
	return access, access.release, ok
}

func (s *Server) registerUpload(w http.ResponseWriter, r *http.Request) {
	auth, ok := s.authenticate(w, r)
	if !ok {
		return
	}
	setCallOperation(r, "upload_register")
	setCallStage(r, "register")
	// Preserve the existing canonical fingerprint, including an explicit zero.
	var input struct {
		RootID string `json:"root_id"`
		Path   string `json:"path"`
		Size   *int64 `json:"size_bytes"`
	}
	if !decode(w, r, &input) {
		return
	}
	setCallRoot(r, input.RootID)
	if input.RootID == "" {
		failField(w, r, "invalid_request", "root_id", "required")
		return
	}
	if input.Size == nil || *input.Size < 0 {
		failField(w, r, "invalid_request", "size_bytes", "non_negative_integer")
		return
	}
	request := uploadRequest{RootID: input.RootID, Path: input.Path, Size: *input.Size}
	definition, exists := s.definition(request.RootID)
	if auth.principal.Kind == "worker" || !exists || definition.ReadOnly || !permitted(auth.principal, request.RootID, "upload") {
		cause, hint := s.classifyRootDeny(auth, request.RootID, "upload")
		setCallPermissionDeny(r, cause, hint)
		fail(w, r, "permission_denied")
		return
	}
	if _, err := files.Path(request.Path, false); err != nil || s.invalidMountPath(request.RootID, request.Path) {
		failField(w, r, "invalid_path", "path", "relative_file")
		return
	}
	if request.Size > s.config.MaxUploadBytes {
		failField(w, r, "too_large", "size_bytes", "max_upload_bytes")
		return
	}
	key := r.Header.Get("Idempotency-Key")
	if len(key) < 8 || len(key) > 128 || strings.ContainsAny(key, "\r\n\x00") {
		failField(w, r, "invalid_request", "Idempotency-Key", "invalid_key")
		return
	}
	ctx, cancel := files.Deadline(r.Context())
	defer cancel()
	release, err := s.rootSlot(ctx, request.RootID)
	if err != nil {
		fail(w, r, files.Code(err))
		return
	}
	defer release()
	if !s.active(auth, request.RootID, "upload") {
		cause, hint := s.classifyRootDeny(auth, request.RootID, "upload")
		setCallPermissionDeny(r, cause, hint)
		fail(w, r, "permission_denied")
		return
	}
	root, releaseRoot, err := s.openRoot(ctx, auth.principal, request.RootID)
	if err != nil {
		if files.Code(err) == "permission_denied" {
			setCallPermissionDeny(r, "service_account_fs", "check_service_account_acl")
		}
		fail(w, r, files.Code(err))
		return
	}
	defer releaseRoot()
	parent, err := root.Stat(path.Dir(request.Path))
	if err != nil {
		if files.Code(err) == "permission_denied" {
			setCallPermissionDeny(r, "service_account_fs", "check_service_account_acl")
		}
		fail(w, r, files.Code(err))
		return
	}
	if !parent.Directory {
		fail(w, r, "invalid_path")
		return
	}
	id := store.ID()
	temporary := path.Join(path.Dir(request.Path), files.UploadPrefix+id+".uploading")
	body, _ := json.Marshal(request)
	fingerprint := sha256.Sum256(append([]byte(root.Revision), body...))
	u, created, err := s.store.RegisterUpload(ctx, store.Upload{ID: id, Owner: auth.principal.ID, RootID: request.RootID, RootRevision: root.Revision, ParentIdentity: parent.Identity, Path: request.Path, TempPath: temporary, ExpectedSize: request.Size}, key, hex.EncodeToString(fingerprint[:]), s.config.MaxActiveUploads)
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
		send(w, http.StatusOK, s.uploadState(u, root))
		return
	}
	setCallStage(r, "open_temp")
	f, err := root.FS.OpenFile(temporary, os.O_CREATE|os.O_EXCL|os.O_RDWR, 0666)
	if err != nil {
		u.State = "needs_verification"
		u.ErrorCode = files.Code(err)
		if u.ErrorCode == "permission_denied" {
			setCallPermissionDeny(r, "service_account_fs", "check_temp_file_acl")
		}
		if _, check := root.FS.Lstat(temporary); errors.Is(check, os.ErrNotExist) {
			u.State = "failed"
		}
		s.persistUpload(&u)
		fail(w, r, files.Code(err))
		return
	}
	setCallStage(r, "readback")
	info, err := f.Stat()
	if err == nil {
		u.Identity = files.Describe(info).Identity
		err = f.Sync()
	}
	f.Close()
	if err == nil {
		err = root.SyncDirectory(path.Dir(temporary))
	}
	if err != nil {
		u.State = "needs_verification"
		u.ErrorCode = files.Code(err)
		s.persistUpload(&u)
		fail(w, r, u.ErrorCode)
		return
	}
	u.State = "registered"
	if request.Size == 0 {
		u.State = "ready"
	}
	if err = s.persistUpload(&u); err != nil {
		fail(w, r, "storage_failure")
		return
	}
	send(w, http.StatusCreated, s.uploadState(u, root))
}

func (s *Server) getUpload(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := files.Deadline(r.Context())
	defer cancel()
	r = r.WithContext(ctx)
	access, ok := s.loadUpload(w, r)
	if !ok {
		return
	}
	defer access.release()
	setCallStage(r, "status")
	send(w, http.StatusOK, s.uploadState(access.upload, access.root))
}

func (s *Server) writeUpload(w http.ResponseWriter, r *http.Request) {
	access, release, ok := s.lockedUpload(w, r)
	if !ok {
		return
	}
	defer release()
	setCallStage(r, "open_temp")
	u, root := access.upload, access.root
	if u.Policy != nil {
		s.intakeReceive(w, r, access)
		return
	}
	if u.State != "registered" && u.State != "receiving" && u.State != "ready" {
		fail(w, r, "upload_result_uncertain")
		return
	}
	offset, err := strconv.ParseInt(r.URL.Query().Get("offset"), 10, 64)
	if err != nil || offset < 0 || r.ContentLength < 0 || r.ContentLength > 8<<20 || r.ContentLength > u.ExpectedSize-offset {
		fail(w, r, "invalid_request")
		return
	}
	info, err := root.Stat(u.TempPath)
	if err != nil || info.Identity != u.Identity || info.Directory {
		fail(w, r, "upload_result_uncertain")
		return
	}
	if info.Size != offset {
		fail(w, r, "offset_mismatch")
		return
	}
	f, err := root.FS.OpenFile(u.TempPath, os.O_WRONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		if files.Code(err) == "permission_denied" {
			setCallPermissionDeny(r, "service_account_fs", "check_temp_file_acl")
		}
		fail(w, r, files.Code(err))
		return
	}
	defer f.Close()
	opened, err := f.Stat()
	if err != nil {
		if files.Code(err) == "permission_denied" {
			setCallPermissionDeny(r, "service_account_fs", "check_temp_file_acl")
		}
		fail(w, r, files.Code(err))
		return
	}
	if files.Describe(opened).Identity != u.Identity || opened.Size() != offset {
		fail(w, r, "upload_result_uncertain")
		return
	}
	if _, err = f.Seek(offset, io.SeekStart); err != nil {
		if files.Code(err) == "permission_denied" {
			setCallPermissionDeny(r, "service_account_fs", "check_temp_file_acl")
		}
		fail(w, r, files.Code(err))
		return
	}
	setCallStage(r, "write_chunk")
	ctx, cancel := files.Deadline(r.Context())
	defer cancel()
	deadline, _ := ctx.Deadline()
	controller := http.NewResponseController(w)
	controller.SetReadDeadline(deadline)
	defer controller.SetReadDeadline(time.Time{})
	r.Body = http.MaxBytesReader(w, r.Body, 8<<20)
	buffer := make([]byte, 64<<10)
	var written int64
	var transferErr error
	bodyInterrupted := false
	grantRevoked := false
	for {
		if ctx.Err() != nil {
			transferErr = ctx.Err()
			break
		}
		if !s.active(access.auth, u.RootID, "upload") {
			transferErr = os.ErrPermission
			grantRevoked = true
			break
		}
		n, readErr := r.Body.Read(buffer)
		if n > 0 {
			if !s.active(access.auth, u.RootID, "upload") {
				transferErr = os.ErrPermission
				grantRevoked = true
				break
			}
			if written+int64(n) > r.ContentLength {
				transferErr = io.ErrUnexpectedEOF
				break
			}
			count, writeErr := f.Write(buffer[:n])
			written += int64(count)
			if writeErr != nil {
				transferErr = writeErr
				break
			}
			if count != n {
				transferErr = io.ErrShortWrite
				break
			}
		}
		if readErr != nil {
			if !errors.Is(readErr, io.EOF) {
				transferErr = readErr
				bodyInterrupted = true
			}
			break
		}
	}
	if syncErr := f.Sync(); syncErr != nil {
		transferErr = syncErr
	}
	u.State = "receiving"
	u.ErrorCode = ""
	if transferErr != nil {
		u.ErrorCode = files.Code(transferErr)
		if grantRevoked {
			setCallPermissionDeny(r, "application_grant", "check_app_grant")
		} else if u.ErrorCode == "permission_denied" {
			setCallPermissionDeny(r, "service_account_fs", "check_temp_file_acl")
		}
		if bodyInterrupted && u.ErrorCode == "storage_failure" {
			u.ErrorCode = "request_interrupted"
		}
	} else if written != r.ContentLength {
		u.ErrorCode = "upload_incomplete"
	} else {
		setCallStage(r, "readback")
	}
	current, checkErr := root.Stat(u.TempPath)
	if checkErr != nil || current.Identity != u.Identity || current.Size != offset+written {
		u.State = "needs_verification"
		u.ErrorCode = "upload_result_uncertain"
		s.persistUpload(&u)
		fail(w, r, u.ErrorCode)
		return
	}
	if offset+written == u.ExpectedSize && transferErr == nil {
		u.State = "ready"
	}
	if err = s.persistUpload(&u); err != nil {
		fail(w, r, "storage_failure")
		return
	}
	if transferErr != nil {
		fail(w, r, u.ErrorCode)
		return
	}
	if written != r.ContentLength {
		fail(w, r, "upload_incomplete")
		return
	}
	send(w, http.StatusOK, s.uploadState(u, root))
}

func (s *Server) stageUpload(u store.Upload, root *files.Root, before files.Info) (store.Upload, error) {
	if files.IsCommitPath(u.TempPath) {
		return u, nil
	}
	original := u.TempPath
	directory, err := root.PrepareInternal("commits", store.ID(), path.Dir(u.Path))
	if err != nil {
		return u, err
	}
	u.TempPath = path.Join(directory, "content")
	u.State = "committing"
	if err = s.persistUpload(&u); err != nil {
		root.FS.Remove(directory)
		return u, err
	}
	if err = root.RenameExpected(original, u.TempPath, "", u.Identity); err != nil {
		if errors.Is(err, files.ErrOutcomeUncertain) {
			u.ErrorCode = files.Code(err)
			s.persistUpload(&u)
			return u, err
		}
		u.TempPath = original
		u.State = "needs_verification"
		u.ErrorCode = files.Code(err)
		s.persistUpload(&u)
		root.FS.Remove(directory)
		return u, err
	}
	staged, err := root.Stat(u.TempPath)
	if err != nil || staged.Identity != u.Identity || staged.Version != before.Version {
		if restoreErr := root.RenameExclusive(u.TempPath, original); restoreErr == nil {
			u.TempPath = original
			root.FS.Remove(directory)
		}
		u.State = "needs_verification"
		u.ErrorCode = "upload_result_uncertain"
		s.persistUpload(&u)
		return u, files.ErrChanged
	}
	if err = root.SyncDirectory(path.Dir(original)); err != nil {
		return u, err
	}
	if err = root.SyncDirectory(directory); err != nil {
		return u, err
	}
	return u, nil
}

func (s *Server) completeUpload(w http.ResponseWriter, r *http.Request) {
	access, release, ok := s.lockedUpload(w, r)
	if !ok {
		return
	}
	defer release()
	if u := access.upload; u.Policy != nil {
		if r.Context().Value(directUploadContext{}) != nil {
			fail(w, r, "permission_denied")
			return
		}
		if u.State != "completed" && u.State != "committing" && u.State != "ready" {
			fail(w, r, "conflict")
			return
		}
	}
	s.completeLocked(w, r, access)
}
func (s *Server) completeLocked(w http.ResponseWriter, r *http.Request, access uploadAccess) {
	setCallStage(r, "commit")
	u, root := access.upload, access.root
	if u.State == "completed" {
		send(w, http.StatusOK, s.uploadState(u, root))
		return
	}
	if u.Policy != nil && u.State != "committing" && time.Now().UnixMilli() >= intakeExpiry(u) {
		fail(w, r, "session_expired")
		return
	}
	if u.State == "cancelled" || u.State == "failed" || u.State == "cancelling" {
		fail(w, r, "conflict")
		return
	}
	ctx, cancel := files.Deadline(r.Context())
	defer cancel()
	parent, err := root.Stat(path.Dir(u.Path))
	if err != nil || u.ParentIdentity == "" || parent.Identity != u.ParentIdentity {
		fail(w, r, "upload_result_uncertain")
		return
	}
	if u.State == "committing" && u.FinalPath != "" {
		if info, err := root.Stat(u.FinalPath); err == nil && info.Identity == u.Identity && info.Size == u.ExpectedSize {
			if err := root.SyncDirectory(path.Dir(u.FinalPath)); err != nil {
				fail(w, r, files.Code(err))
				return
			}
			u.State = "completed"
			u.FinalVersion = info.Version
			u.FinalModifiedMS = info.ModifiedMS
			u.ErrorCode = ""
			if err := s.persistUpload(&u); err != nil {
				fail(w, r, "storage_failure")
				return
			}
			if files.IsCommitPath(u.TempPath) {
				root.FS.Remove(path.Dir(u.TempPath))
			}
			send(w, http.StatusOK, s.uploadState(u, root))
			return
		}
	}
	// The durable staging intent may precede the first rename after a crash.
	if u.Policy == nil && u.State == "committing" && u.FinalPath == "" && files.IsCommitPath(u.TempPath) {
		if _, err := root.FS.Lstat(u.TempPath); errors.Is(err, os.ErrNotExist) {
			original := path.Join(path.Dir(u.Path), files.UploadPrefix+u.ID+".uploading")
			if info, check := root.Stat(original); check == nil && info.Identity == u.Identity && info.Size == u.ExpectedSize {
				if err := root.RenameExclusive(original, u.TempPath); err != nil {
					fail(w, r, files.Code(err))
					return
				}
				if err := root.SyncDirectory(path.Dir(original)); err != nil {
					fail(w, r, files.Code(err))
					return
				}
				if err := root.SyncDirectory(path.Dir(u.TempPath)); err != nil {
					fail(w, r, files.Code(err))
					return
				}
			}
		}
	}
	file, info, err := root.OpenRegularWithFlags(u.TempPath, os.O_RDWR)
	if err != nil {
		fail(w, r, "upload_result_uncertain")
		return
	}
	defer file.Close()
	if u.Identity == "" || info.Identity != u.Identity {
		fail(w, r, "upload_result_uncertain")
		return
	}
	if info.Size != u.ExpectedSize {
		fail(w, r, "upload_incomplete")
		return
	}
	if err = file.Sync(); err != nil {
		if files.Code(err) == "permission_denied" {
			setCallPermissionDeny(r, "service_account_fs", "check_service_account_acl")
		}
		fail(w, r, files.Code(err))
		return
	}
	if err = files.Changed(info, file); err != nil {
		fail(w, r, "upload_result_uncertain")
		return
	}
	if u.Policy != nil && (u.Policy.Seal == "" || u.Policy.Seal != info.Version || !s.intakeAccess(access.auth, u)) {
		fail(w, r, "precondition_failed")
		return
	}
	u, err = s.stageUpload(u, root, info)
	if err != nil {
		if files.Code(err) == "permission_denied" {
			setCallPermissionDeny(r, "service_account_fs", "check_service_account_acl")
		}
		fail(w, r, files.Code(err))
		return
	}
	for number := 0; number < 10000; number++ {
		if ctx.Err() != nil {
			fail(w, r, files.Code(ctx.Err()))
			return
		}
		candidate := path.Join(path.Dir(u.Path), numberedName(path.Base(u.Path), number, false))
		if _, err := root.FS.Lstat(candidate); err == nil {
			continue
		} else if !errors.Is(err, os.ErrNotExist) {
			if files.Code(err) == "permission_denied" {
				setCallPermissionDeny(r, "service_account_fs", "check_service_account_acl")
			}
			fail(w, r, files.Code(err))
			return
		}
		u.FinalPath = candidate
		u.State = "committing"
		if err = s.persistUpload(&u); err != nil {
			fail(w, r, "storage_failure")
			return
		}
		if u.Policy != nil && !s.intakeAccess(access.auth, u) {
			fail(w, r, "permission_denied")
			return
		}
		err = root.RenameExpected(u.TempPath, u.FinalPath, u.ParentIdentity, u.Identity)
		if errors.Is(err, os.ErrExist) {
			continue
		}
		if err != nil {
			u.ErrorCode = files.Code(err)
			if u.ErrorCode == "permission_denied" {
				setCallPermissionDeny(r, "service_account_fs", "check_service_account_acl")
			}
			s.persistUpload(&u)
			fail(w, r, u.ErrorCode)
			return
		}
		setCallStage(r, "readback")
		final, err := root.Stat(u.FinalPath)
		if err != nil || final.Identity != u.Identity || final.Size != u.ExpectedSize {
			u.State = "needs_verification"
			u.ErrorCode = "upload_result_uncertain"
			s.persistUpload(&u)
			fail(w, r, u.ErrorCode)
			return
		}
		if err = root.SyncDirectory(path.Dir(u.FinalPath)); err != nil {
			u.ErrorCode = files.Code(err)
			s.persistUpload(&u)
			fail(w, r, u.ErrorCode)
			return
		}
		u.State = "completed"
		u.FinalVersion = final.Version
		u.FinalModifiedMS = final.ModifiedMS
		u.ErrorCode = ""
		if err = s.persistUpload(&u); err != nil {
			fail(w, r, "storage_failure")
			return
		}
		root.FS.Remove(path.Dir(u.TempPath))
		send(w, http.StatusOK, s.uploadState(u, root))
		return
	}
	fail(w, r, "conflict")
}

func (s *Server) cancelUpload(w http.ResponseWriter, r *http.Request) {
	access, release, ok := s.lockedUpload(w, r)
	if !ok {
		return
	}
	defer release()
	if u := access.upload; u.Policy != nil {
		if !s.cancelIntake(&u, access.root, "cancelled", "") {
			fail(w, r, "conflict")
			return
		}
		send(w, 200, s.uploadState(u, access.root))
		return
	}
	setCallStage(r, "cancel")
	u, root := access.upload, access.root
	if u.State == "completed" || u.State == "cancelled" {
		send(w, http.StatusOK, s.uploadState(u, root))
		return
	}
	if u.State == "committing" {
		if u.FinalPath != "" {
			if final, err := root.Stat(u.FinalPath); err == nil && final.Identity == u.Identity && final.Size == u.ExpectedSize {
				if err := root.SyncDirectory(path.Dir(u.FinalPath)); err != nil {
					fail(w, r, files.Code(err))
					return
				}
				u.State = "completed"
				u.FinalVersion = final.Version
				u.FinalModifiedMS = final.ModifiedMS
				u.ErrorCode = ""
				if err := s.persistUpload(&u); err != nil {
					fail(w, r, "storage_failure")
					return
				}
				send(w, http.StatusOK, s.uploadState(u, root))
				return
			}
		}
		current, err := root.Stat(u.TempPath)
		if errors.Is(err, os.ErrNotExist) && u.FinalPath == "" {
			original := path.Join(path.Dir(u.Path), files.UploadPrefix+u.ID+".uploading")
			if info, check := root.Stat(original); check == nil && info.Identity == u.Identity {
				u.TempPath = original
				current = info
				err = nil
			}
		}
		if err != nil || current.Identity != u.Identity || current.Directory {
			fail(w, r, "upload_result_uncertain")
			return
		}
		u.State = "ready"
		u.FinalPath = ""
	}
	stagedDirectory := root.InternalPath("cleanup", u.ID, path.Dir(u.Path))
	staged := path.Join(stagedDirectory, "content")
	if u.State != "cancelling" {
		original, err := root.Stat(u.TempPath)
		if errors.Is(err, os.ErrNotExist) {
			u.State = "cancelled"
			u.ErrorCode = "cleanup_result_unknown"
			if err := s.persistUpload(&u); err != nil {
				fail(w, r, "storage_failure")
				return
			}
			send(w, http.StatusOK, s.uploadState(u, root))
			return
		}
		if err != nil || u.Identity == "" || original.Identity != u.Identity || original.Directory {
			u.State = "needs_verification"
			u.ErrorCode = "upload_result_uncertain"
			s.persistUpload(&u)
			fail(w, r, u.ErrorCode)
			return
		}
		u.State = "cancelling"
		u.ErrorCode = ""
		if err := s.persistUpload(&u); err != nil {
			fail(w, r, "storage_failure")
			return
		}
	}
	if _, err := root.PrepareInternal("cleanup", u.ID, path.Dir(u.Path)); err != nil {
		info, check := root.FS.Lstat(stagedDirectory)
		if !errors.Is(err, os.ErrExist) || check != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 || !root.PrivateDirectory(stagedDirectory, info) {
			if files.Code(err) == "permission_denied" {
				setCallPermissionDeny(r, "service_account_fs", "check_service_account_acl")
			}
			fail(w, r, files.Code(err))
			return
		}
	}
	claimed, err := root.Stat(staged)
	if errors.Is(err, os.ErrNotExist) {
		if original, check := root.Stat(u.TempPath); check == nil && original.Identity == u.Identity && !original.Directory {
			err = root.RenameExpected(u.TempPath, staged, "", u.Identity)
			if err == nil {
				claimed, err = root.Stat(staged)
			}
		} else {
			u.State = "cancelled"
			u.ErrorCode = "cleanup_result_unknown"
			if err := s.persistUpload(&u); err != nil {
				fail(w, r, "storage_failure")
				return
			}
			root.FS.Remove(stagedDirectory)
			send(w, http.StatusOK, s.uploadState(u, root))
			return
		}
	}
	if err != nil || claimed.Identity != u.Identity || claimed.Directory {
		if err == nil {
			root.RenameExclusive(staged, u.TempPath)
		}
		u.State = "needs_verification"
		u.ErrorCode = "upload_result_uncertain"
		s.persistUpload(&u)
		fail(w, r, u.ErrorCode)
		return
	}
	if err = root.SyncDirectory(path.Dir(u.TempPath)); err == nil {
		err = root.SyncDirectory(stagedDirectory)
	}
	if err == nil {
		err = root.FS.Remove(staged)
	}
	if err == nil {
		err = root.SyncDirectory(stagedDirectory)
	}
	if err != nil {
		u.ErrorCode = files.Code(err)
		s.persistUpload(&u)
		fail(w, r, u.ErrorCode)
		return
	}
	u.State = "cancelled"
	u.ErrorCode = ""
	if err = s.persistUpload(&u); err != nil {
		fail(w, r, "storage_failure")
		return
	}
	root.FS.Remove(stagedDirectory)
	if files.IsCommitPath(u.TempPath) {
		root.FS.Remove(path.Dir(u.TempPath))
	}
	send(w, http.StatusOK, s.uploadState(u, root))
}
