package server

import (
	"errors"
	"net/http"
	"os"
	"path"

	"github.com/a01lu01/nas-file-manager-server/internal/files"
	"github.com/a01lu01/nas-file-manager-server/internal/store"
)

func (s *Server) cancelProtocolUpload(w http.ResponseWriter, r *http.Request) {
	u, local, auth, release, ok := s.protocolAccess(w, r, "upload_cleanup")
	if !ok {
		return
	}
	defer release()
	if u.State == "completed" || u.State == "cancelled" {
		send(w, http.StatusOK, protocolView(u, local))
		return
	}
	if u.Deferred {
		if !s.active(auth, u.RootID, "upload") {
			fail(w, r, "permission_denied")
			return
		}
		if err := s.cancelDeferred(&u, local); err != nil {
			fail(w, r, "upload_result_uncertain")
			return
		}
		send(w, http.StatusOK, protocolView(u, local))
		return
	}
	// A publication may have succeeded before its response was lost. Completing
	// its ACL verification takes precedence over cancellation of temporary data.
	if u.FinalPath != "" && u.DataIdentity != "" {
		if info, err := local.Stat(u.FinalPath); err == nil && info.Identity == u.DataIdentity {
			remote, closeRoot, err := s.openRoot(r.Context(), auth.principal, u.RootID)
			if err != nil {
				fail(w, r, files.Code(err))
				return
			}
			defer closeRoot()
			if err = protocolParent(local, remote, u); err == nil {
				_, err = s.publishedProtocol(&u, local, remote)
			}
			if err != nil || u.State != "completed" {
				fail(w, r, "upload_result_uncertain")
				return
			}
			send(w, http.StatusOK, protocolView(u, local))
			return
		}
	}
	if !s.active(auth, u.RootID, "upload_cleanup") {
		fail(w, r, "permission_denied")
		return
	}
	if err := s.cleanupProtocol(&u, local); err != nil {
		u.ErrorCode = files.Code(err)
		u.CleanupError = "cleanup_pending"
		s.persistProtocol(&u)
		fail(w, r, u.ErrorCode)
		return
	}
	send(w, http.StatusOK, protocolView(u, local))
}

func (s *Server) cleanupProtocol(u *store.ProtocolUpload, local *files.Root) error {
	if local.Revision != u.LocalRevision {
		return files.ErrChanged
	}
	if err := s.cleanupProtocolProbe(local, u); err != nil {
		return err
	}
	if u.FinalPath != "" && u.DataIdentity != "" {
		if info, err := local.Stat(u.FinalPath); err == nil && info.Identity == u.DataIdentity {
			return files.ErrOutcomeUncertain
		}
	}
	if u.NamespaceIdentity == "" {
		// Missing durable identity never authorizes adopting a later object.
		if _, err := local.FS.Lstat(u.Namespace); !errors.Is(err, os.ErrNotExist) {
			return files.ErrChanged
		}
		u.State = "cancelled"
		u.ErrorCode = ""
		return s.persistProtocol(u)
	}
	if u.StageDirectory == "" {
		directory, err := local.PrepareInternal("cleanup", u.ID)
		if err != nil {
			return err
		}
		u.StageDirectory = directory
		u.StagedNamespace = path.Join(directory, "namespace")
	}
	u.State = "cancelling"
	u.ErrorCode = ""
	if err := s.persistProtocol(u); err != nil {
		return err
	}
	err := checkNamespace(local, u.StagedNamespace, *u)
	if errors.Is(err, os.ErrNotExist) {
		if err = checkNamespace(local, u.Namespace, *u); errors.Is(err, os.ErrNotExist) {
			u.State = "cancelled"
			u.CleanupError = "cleanup_result_unknown"
			return s.persistProtocol(u)
		}
		if err != nil {
			return err
		}
		if err = local.RenameExpected(u.Namespace, u.StagedNamespace, "", u.NamespaceIdentity); err != nil {
			return err
		}
		err = checkNamespace(local, u.StagedNamespace, *u)
		if err != nil {
			local.RenameExclusive(u.StagedNamespace, u.Namespace)
		}
	}
	if err != nil {
		return err
	}
	if u.MarkerIdentity != "" {
		marker := path.Join(u.StagedNamespace, "owner.probe")
		if err = removeClaimedProbe(local, marker, u.MarkerIdentity); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		u.MarkerIdentity = ""
	}
	if err = protocolOnlyPayload(local, u.StagedNamespace); err != nil {
		return err
	}
	name := path.Join(u.StagedNamespace, protocolPayload)
	info, err := local.FS.Lstat(name)
	if err == nil {
		if err = checkPayload(info, u.UID); err != nil {
			return err
		}
		identity := files.Describe(info).Identity
		if u.DataIdentity != "" && identity != u.DataIdentity {
			return files.ErrChanged
		}
		u.DataIdentity = identity
		if err = s.persistProtocol(u); err != nil {
			return err
		}
		if err = local.RemoveExpected(name, info); err != nil {
			return err
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err = local.SyncDirectory(u.StagedNamespace); err != nil {
		return err
	}
	if err = removeProtocolWorkspace(local, *u); err != nil {
		return err
	}
	if err = local.SyncDirectory(path.Dir(u.Namespace)); err != nil {
		return err
	}
	u.State = "cancelled"
	u.ErrorCode = ""
	u.CleanupError = ""
	return s.persistProtocol(u)
}
