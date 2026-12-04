package server

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/a01lu01/nas-file-manager-server/internal/files"
	"github.com/a01lu01/nas-file-manager-server/internal/store"
)

func sharePathAllowed(name string) bool {
	for _, component := range strings.Split(name, "/") {
		if strings.EqualFold(component, files.InternalDirectory) {
			return false
		}
	}
	return true
}

func (s *Server) bindSharedFolder(root *files.Root, state store.MonitorState, name, version string) (store.SharedFolder, string) {
	readable, err := videoParent(root, name)
	if err != nil {
		return store.SharedFolder{}, files.Code(err)
	}
	if version != "" && readable.Version != version {
		return store.SharedFolder{}, "precondition_failed"
	}
	current, err := s.currentShareObject(root, store.MonitorCandidate{RootID: state.RootID, Revision: state.Revision, Path: name})
	if err != nil || !current.Directory || current.Identity == "" || readable.Identity == "" {
		return store.SharedFolder{}, "source_changed"
	}
	return store.SharedFolder{RootID: state.RootID, RootRevision: state.Revision, Identity: current.Identity,
		ReadRevision: root.Revision, ReadIdentity: readable.Identity, Path: name}, ""
}

func (s *Server) folderShareView(share store.FolderShare) videoShareView {
	link := strings.TrimRight(s.config.ShareEndpoint(), "/") + "/s/" + s.signVideoToken("folder-share", share.ID)
	return videoShareView{ID: share.ID, URL: link, ExpiresMS: share.ExpiresMS}
}

func (s *Server) folderShareOptions(w http.ResponseWriter, r *http.Request, ctx context.Context, auth requestAuth, state store.MonitorState, root *files.Root, name, version string) {
	target, code := s.bindSharedFolder(root, state, name, version)
	if code != "" {
		fail(w, r, code)
		return
	}
	options := fileShareOptions{Kind: "folder"}
	share, err := s.store.ActiveFolderShare(ctx, auth.principal.ID, target, time.Now().UnixMilli())
	if err == nil {
		view := s.folderShareView(share)
		options.Share = &view
	} else if !errors.Is(err, store.ErrNotFound) {
		fail(w, r, "storage_failure")
		return
	}
	send(w, http.StatusOK, options)
}

func (s *Server) shareFolder(w http.ResponseWriter, r *http.Request, ctx context.Context, auth requestAuth, state store.MonitorState, root *files.Root, name, version string) {
	target, code := s.bindSharedFolder(root, state, name, version)
	if code != "" {
		fail(w, r, code)
		return
	}
	if !s.videoSharingActive(auth, state.RootID) {
		fail(w, r, "permission_denied")
		return
	}
	now := time.Now()
	folder, created, err := s.store.CreateFolderShare(ctx, auth.principal.ID, target, now.UnixMilli(), now.Add(defaultVideoShareLifetime).UnixMilli())
	if err != nil {
		fail(w, r, "storage_failure")
		return
	}
	status := http.StatusOK
	if created {
		status = http.StatusCreated
	}
	send(w, status, fileShareResult{videoShareView: s.folderShareView(folder), Kind: "folder"})
}

func (s *Server) revokeFolderShare(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Root    string `json:"root_id"`
		ShareID string `json:"share_id"`
	}
	if !decode(w, r, &input) {
		return
	}
	if !validVideoToken(input.ShareID, 32) {
		fail(w, r, "invalid_request")
		return
	}
	auth, _, ok := s.fileSharingAccess(w, r, input.Root, "folder")
	if !ok {
		return
	}
	if err := s.store.RevokeFolderShare(r.Context(), input.ShareID, auth.principal.ID, input.Root, time.Now().UnixMilli()); err != nil {
		videoStoreFailure(w, r, err)
		return
	}
	send(w, http.StatusOK, map[string]bool{"revoked": true})
}
