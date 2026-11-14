package server

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path"

	"github.com/a01lu01/nas-file-manager-server/internal/files"
	"github.com/a01lu01/nas-file-manager-server/internal/store"
)

func (s *Server) completeProtocolUpload(w http.ResponseWriter, r *http.Request) {
	u, local, auth, release, ok := s.protocolAccess(w, r, "upload_finalize")
	if !ok {
		return
	}
	defer release()
	if u.State == "completed" {
		send(w, http.StatusOK, protocolView(u, local))
		return
	}
	if u.State == "cancelled" || u.State == "failed" || u.State == "cancelling" {
		fail(w, r, "conflict")
		return
	}
	remote, closeRoot, err := s.openRoot(r.Context(), auth.principal, u.RootID)
	if err != nil {
		fail(w, r, files.Code(err))
		return
	}
	defer closeRoot()
	err = s.commitProtocol(r.Context(), &u, local, remote, func() bool {
		return s.active(auth, u.RootID, "upload_finalize") && s.active(auth, u.RootID, "upload")
	})
	if err != nil {
		u.ErrorCode = files.Code(err)
		if errors.Is(err, errProtocolIncomplete) {
			u.ErrorCode = "upload_incomplete"
		}
		s.persistProtocol(&u)
		fail(w, r, u.ErrorCode)
		return
	}
	send(w, http.StatusOK, protocolView(u, local))
}

func protocolParent(local, remote *files.Root, u store.ProtocolUpload) error {
	if local.Revision != u.LocalRevision || remote.Revision != u.RootRevision {
		return files.ErrChanged
	}
	parent, err := local.Stat(path.Dir(u.Path))
	if err != nil {
		return err
	}
	if !parent.Directory || parent.Identity != u.ParentIdentity {
		return files.ErrChanged
	}
	return nil
}

func protocolData(root *files.Root, name string, u store.ProtocolUpload) (files.Info, error) {
	if err := root.Check(name); err != nil {
		return files.Info{}, err
	}
	raw, err := root.FS.Lstat(name)
	if err != nil {
		return files.Info{}, err
	}
	if err = checkPayload(raw, u.UID); err != nil {
		return files.Info{}, err
	}
	info := files.Describe(raw)
	if u.DataIdentity == "" || info.Identity != u.DataIdentity || info.Size != u.ExpectedSize || raw.ModTime().UnixNano() != u.DataModifiedNS {
		return files.Info{}, files.ErrChanged
	}
	return info, nil
}

// A durable publication intent can survive a lost response or a process restart.
// The object's identity is checked before any ACL operation is attempted.
func (s *Server) publishedProtocol(u *store.ProtocolUpload, local, remote *files.Root) (bool, error) {
	if u.FinalPath == "" || u.DataIdentity == "" {
		return false, nil
	}
	_, err := protocolData(local, u.FinalPath, *u)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) || errors.Is(err, files.ErrChanged) {
			return false, nil
		}
		return false, err
	}
	control, err := remote.OpenSecurityControl(u.FinalPath)
	if err != nil {
		return false, err
	}
	defer control.Close()
	if err = s.finishProtocolPublication(u, local, control); err != nil {
		return false, err
	}
	return true, nil
}

func protocolOnlyPayload(root *files.Root, directory string) error {
	file, err := root.FS.Open(directory)
	if err != nil {
		return err
	}
	defer file.Close()
	entries, err := file.ReadDir(2)
	if err != nil && !errors.Is(err, io.EOF) {
		return err
	}
	for _, entry := range entries {
		if entry.Name() != protocolPayload {
			return files.ErrChanged
		}
	}
	return nil
}

func (s *Server) restoreProtocolNamespace(u *store.ProtocolUpload, local *files.Root) error {
	if u.StagedNamespace == "" {
		return checkNamespace(local, u.Namespace, *u)
	}
	if err := checkNamespace(local, u.StagedNamespace, *u); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return checkNamespace(local, u.Namespace, *u)
		}
		return err
	}
	// The original random name is reserved for this task. Never replace an object
	// which appeared there while the task was in the private commit directory.
	if err := local.RenameExclusive(u.StagedNamespace, u.Namespace); err != nil {
		return err
	}
	if err := checkNamespace(local, u.Namespace, *u); err != nil {
		return err
	}
	return local.SyncDirectory(path.Dir(u.Namespace))
}

func (s *Server) stageProtocolNamespace(u *store.ProtocolUpload, local *files.Root) error {
	if u.StageDirectory == "" {
		directory, err := local.PrepareInternal("commits", u.ID)
		if err != nil {
			return err
		}
		u.StageDirectory = directory
		u.StagedNamespace = path.Join(directory, "namespace")
	}
	u.State = "committing"
	u.ErrorCode = ""
	if err := s.persistProtocol(u); err != nil {
		return err
	}
	if err := local.RenameExpected(u.Namespace, u.StagedNamespace, "", u.NamespaceIdentity); err != nil {
		return err
	}
	if err := checkNamespace(local, u.StagedNamespace, *u); err != nil {
		local.RenameExclusive(u.StagedNamespace, u.Namespace)
		return err
	}
	if err := protocolOnlyPayload(local, u.StagedNamespace); err != nil {
		return err
	}
	if err := local.SyncDirectory(path.Dir(u.Namespace)); err != nil {
		return err
	}
	return local.SyncDirectory(u.StageDirectory)
}

func (s *Server) commitProtocol(ctx context.Context, u *store.ProtocolUpload, local, remote *files.Root, authorized func() bool) error {
	if err := protocolParent(local, remote, *u); err != nil {
		return err
	}
	if !authorized() {
		return fs.ErrPermission
	}
	if published, err := s.publishedProtocol(u, local, remote); published || err != nil {
		return err
	}
	if err := s.restoreProtocolNamespace(u, local); err != nil {
		return err
	}
	if err := protocolOnlyPayload(local, u.Namespace); err != nil {
		return err
	}
	// Re-prove destination create permission at completion and obtain its current
	// normal ACL. Registration alone does not authorize a later publication.
	template, _, err := s.protocolTemplate(remote, local, u)
	if err != nil {
		return err
	}
	u.TemplateACL = template
	name := path.Join(u.Namespace, protocolPayload)
	control, err := remote.OpenSecurityControl(name)
	if err != nil {
		return err
	}
	defer control.Close()
	remoteInfo, err := control.Info()
	if err != nil {
		return err
	}
	if u.RemoteDataIdentity != "" && remoteInfo.Identity != u.RemoteDataIdentity {
		return files.ErrChanged
	}
	file, info, err := local.OpenRegularWithFlags(name, os.O_RDWR)
	if err != nil {
		return err
	}
	defer file.Close()
	raw, err := file.Stat()
	if err != nil {
		return err
	}
	if err = checkPayload(raw, u.UID); err != nil {
		return err
	}
	if info.Size != u.ExpectedSize {
		return errProtocolIncomplete
	}
	if u.DataIdentity != "" && u.DataIdentity != info.Identity {
		return files.ErrChanged
	}
	u.DataIdentity = info.Identity
	u.RemoteDataIdentity = remoteInfo.Identity
	u.DataModifiedNS = raw.ModTime().UnixNano()
	if err = s.stageProtocolNamespace(u, local); err != nil {
		return err
	}
	if err = control.RestoreACL(template, true); err != nil {
		return err
	}
	if err = file.Sync(); err != nil {
		return err
	}
	if _, err = protocolData(local, path.Join(u.StagedNamespace, protocolPayload), *u); err != nil {
		return err
	}
	if err = protocolParent(local, remote, *u); err != nil {
		return err
	}
	for number := 0; number < 10000; number++ {
		if err = ctx.Err(); err != nil {
			return err
		}
		if !authorized() {
			return fs.ErrPermission
		}
		candidate := path.Join(path.Dir(u.Path), numberedName(path.Base(u.Path), number, false))
		u.FinalPath = candidate
		if err = s.persistProtocol(u); err != nil {
			return err
		}
		err = local.RenameExpected(path.Join(u.StagedNamespace, protocolPayload), candidate, u.ParentIdentity, u.DataIdentity)
		if errors.Is(err, os.ErrExist) {
			continue
		}
		if err != nil {
			return err
		}
		return s.finishProtocolPublication(u, local, control)
	}
	return os.ErrExist
}

var errProtocolIncomplete = errors.New("upload_incomplete")

func (s *Server) finishProtocolPublication(u *store.ProtocolUpload, local *files.Root, control files.SecurityControl) error {
	if _, err := protocolData(local, u.FinalPath, *u); err != nil {
		return err
	}
	protected, err := files.SecurityProtected(u.TemplateACL)
	if err != nil {
		return err
	}
	if err = control.RestoreACL(u.TemplateACL, protected); err != nil {
		return err
	}
	remoteInfo, err := control.Info()
	if err != nil {
		return err
	}
	if remoteInfo.Identity != u.RemoteDataIdentity || remoteInfo.Size != u.ExpectedSize {
		return files.ErrChanged
	}
	if _, err = protocolData(local, u.FinalPath, *u); err != nil {
		return err
	}
	if err = local.SyncDirectory(path.Dir(u.FinalPath)); err != nil {
		return err
	}
	u.State = "completed"
	u.FinalVersion = remoteInfo.Version
	u.FinalModifiedMS = remoteInfo.ModifiedMS
	u.ACLRestored = true
	u.ErrorCode = ""
	if err = s.persistProtocol(u); err != nil {
		return err
	}
	if err = removeProtocolWorkspace(local, *u); err != nil {
		u.CleanupError = "cleanup_pending"
		s.persistProtocol(u)
	}
	return nil
}

func removeProtocolWorkspace(root *files.Root, u store.ProtocolUpload) error {
	if u.StagedNamespace == "" {
		return nil
	}
	if err := checkNamespace(root, u.StagedNamespace, u); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	// Remove is deliberately non-recursive. Unexpected contents stay recorded.
	if err := root.FS.Remove(u.StagedNamespace); err != nil {
		return err
	}
	if err := root.SyncDirectory(u.StageDirectory); err != nil {
		return err
	}
	return root.FS.Remove(u.StageDirectory)
}
