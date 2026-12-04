package server

import (
	"context"
	"errors"
	"html/template"
	"net/http"
	"path"
	"strings"
	"time"

	"github.com/a01lu01/nas-file-manager-server/internal/files"
	"github.com/a01lu01/nas-file-manager-server/internal/store"
)

func imageShareType(name string) string {
	mediaType := folderPreviewType(name)
	if strings.HasPrefix(mediaType, "image/") {
		return mediaType
	}
	return ""
}

func imageTarget(root *files.Root, name, version string) (store.SharedImage, string) {
	if imageShareType(name) == "" {
		return store.SharedImage{}, "unsupported_file_type"
	}
	file, info, err := root.OpenRegular(name)
	if err != nil {
		return store.SharedImage{}, files.Code(err)
	}
	defer file.Close()
	if info.Version != version {
		return store.SharedImage{}, "precondition_failed"
	}
	if info.Size <= 0 || info.Identity == "" {
		return store.SharedImage{}, "unsupported_file_type"
	}
	return store.SharedImage{RootID: root.Config.ID, ReadRevision: root.Revision, ReadIdentity: info.Identity, Path: name, Version: info.Version}, ""
}

func (s *Server) imageShareView(share store.ImageShare) videoShareView {
	link := strings.TrimRight(s.config.ShareEndpoint(), "/") + "/s/" + s.signVideoToken("image-share", share.ID)
	return videoShareView{ID: share.ID, URL: link, ExpiresMS: share.ExpiresMS}
}

func (s *Server) handleImageShare(w http.ResponseWriter, r *http.Request, ctx context.Context, auth requestAuth, root *files.Root, name, version string) {
	target, code := imageTarget(root, name, version)
	if code != "" {
		fail(w, r, code)
		return
	}
	if !s.videoSharingActive(auth, root.Config.ID) {
		fail(w, r, "permission_denied")
		return
	}
	now := time.Now()
	if r.Method == http.MethodGet {
		share, err := s.store.ActiveImageShare(ctx, auth.principal.ID, target, now.UnixMilli())
		result := fileShareOptions{Kind: "image"}
		if err == nil {
			view := s.imageShareView(share)
			result.Share = &view
		} else if !errors.Is(err, store.ErrNotFound) {
			fail(w, r, "storage_failure")
			return
		}
		send(w, http.StatusOK, result)
		return
	}
	share, created, err := s.store.CreateImageShare(ctx, auth.principal.ID, target, now.UnixMilli(), now.Add(defaultVideoShareLifetime).UnixMilli())
	if err != nil {
		fail(w, r, "storage_failure")
		return
	}
	status := http.StatusOK
	if created {
		status = http.StatusCreated
	}
	send(w, status, fileShareResult{videoShareView: s.imageShareView(share), Kind: "image"})
}

func (s *Server) revokeImageShare(w http.ResponseWriter, r *http.Request) {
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
	auth, _, ok := s.fileSharingAccess(w, r, input.Root, "image")
	if !ok {
		return
	}
	if err := s.store.RevokeImageShare(r.Context(), input.ShareID, auth.principal.ID, input.Root, time.Now().UnixMilli()); err != nil {
		videoStoreFailure(w, r, err)
		return
	}
	send(w, http.StatusOK, map[string]bool{"revoked": true})
}

var publicImagePage = template.Must(template.New("image").Parse(`<!doctype html>
<html lang="{{.Language}}"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1, viewport-fit=cover">
<title>{{.Title}}</title><style>` + publicShareStyles + `</style></head>
<body><main class="share-page"><h1>{{.Title}}</h1><img class="page-image" src="{{.Source}}" alt="{{.Title}}"></main></body></html>`))

func (s *Server) serveImageShare(w http.ResponseWriter, r *http.Request, id string, stream bool) {
	if !validVideoToken(id, 32) {
		fail(w, r, "not_found")
		return
	}
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	timer := time.AfterFunc(30*time.Second, cancel)
	defer timer.Stop()
	share, err := s.store.GetImageShare(ctx, id, time.Now().UnixMilli())
	if err != nil {
		fail(w, r, "not_found")
		return
	}
	owner, ok := s.shareOwner(share.Owner, share.RootID)
	if !ok {
		fail(w, r, "not_found")
		return
	}
	if stream {
		if !s.sharePlaybackAllowed(r, id) {
			fail(w, r, "permission_denied")
			return
		}
	} else if !s.gateSharePage(w, r, id) {
		return
	}
	mediaType := imageShareType(share.Path)
	if mediaType == "" {
		fail(w, r, "not_found")
		return
	}
	slot, ok := s.takeVideoStream(w, r)
	if !ok {
		return
	}
	defer slot()
	root, release, err := s.openRoot(ctx, owner, share.RootID)
	if err != nil {
		fail(w, r, "not_found")
		return
	}
	defer release()
	if root.Revision != share.ReadRevision {
		fail(w, r, "not_found")
		return
	}
	file, info, err := root.OpenRegular(share.Path)
	if err != nil {
		fail(w, r, "not_found")
		return
	}
	defer file.Close()
	if info.Version != share.Version || info.Identity != share.ReadIdentity || info.Size <= 0 {
		fail(w, r, "not_found")
		return
	}
	if !timer.Stop() || ctx.Err() != nil {
		fail(w, r, "timeout")
		return
	}
	if !stream {
		setPlaybackPageHeaders(w)
		w.Header().Set("Content-Security-Policy", w.Header().Get("Content-Security-Policy")+"; img-src 'self'")
		w.WriteHeader(http.StatusOK)
		if r.Method != http.MethodHead {
			page := playbackText(r.Header.Get("Accept-Language"))
			page.Title = path.Base(share.Path)
			page.Source = s.shareRoute("/image-content/" + r.PathValue("token"))
			_ = publicImagePage.Execute(w, page)
		}
		return
	}
	serveSharedBytes(w, r, ctx, file, mediaType, share.Version, share.Version, info.Size, share.ExpiresMS, func() bool {
		_, err := s.store.GetImageShare(ctx, id, time.Now().UnixMilli())
		_, ok := s.shareOwner(share.Owner, share.RootID)
		return err == nil && ok && s.sharePlaybackAllowed(r, id)
	})
}

func (s *Server) serveImageBytes(w http.ResponseWriter, r *http.Request) {
	id, ok := s.videoToken("image-share", r.PathValue("token"))
	if !ok {
		fail(w, r, "not_found")
		return
	}
	s.serveImageShare(w, r, id, true)
}
