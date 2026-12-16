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

func imageTarget(root *files.Root, name, version, kind string) (store.SharedImage, string) {
	if kind != "file" && (kind == "image" && imageShareType(name) == "" ||
		kind == "office" && officeShareType(name) == "") {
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
	if kind != "file" && info.Size <= 0 || info.Identity == "" {
		return store.SharedImage{}, "unsupported_file_type"
	}
	return store.SharedImage{RootID: root.Config.ID, ReadRevision: root.Revision, ReadIdentity: info.Identity, Path: name, Version: info.Version, Kind: kind}, ""
}

func (s *Server) imageShareView(ctx context.Context, share store.ImageShare) videoShareView {
	return s.buildShareView(ctx, "image-share", share.ID, share.ExpiresMS)
}

func (s *Server) handleDirectFileShare(w http.ResponseWriter, r *http.Request, ctx context.Context, auth requestAuth, root *files.Root, name, version, kind string, now time.Time, expires int64, creation store.ShareCreation) {
	target, code := imageTarget(root, name, version, kind)
	if code != "" {
		fail(w, r, code)
		return
	}
	if !s.videoSharingActive(auth, root.Config.ID) {
		fail(w, r, "permission_denied")
		return
	}
	if r.Method == http.MethodGet {
		share, err := s.store.ActiveImageShare(ctx, auth.principal.ID, target, now.UnixMilli())
		result := fileShareOptions{Kind: kind}
		if err == nil {
			view := s.imageShareView(ctx, share)
			result.Share = &view
		} else if !errors.Is(err, store.ErrNotFound) {
			fail(w, r, "storage_failure")
			return
		}
		send(w, http.StatusOK, result)
		return
	}
	share, created, err := s.store.CreateImageShare(ctx, auth.principal.ID, target, now.UnixMilli(), expires, creation)
	if err != nil {
		shareCreationFailure(w, r, err, creation)
		return
	}
	status := http.StatusOK
	if created {
		status = http.StatusCreated
	}
	s.sendFileShare(w, r, status, fileShareResult{videoShareView: s.imageShareView(ctx, share), Kind: kind, Reused: !created}, creation)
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
	auth, _, ok := s.fileSharingAccess(w, r, input.Root)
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
<title>{{.Title}}</title>` + shareCardHead + `<style>` + publicShareStyles + `</style></head>
<body><main class="share-page"><h1>{{.Title}}</h1>{{if .Source}}<img class="page-image" src="{{.Source}}" alt="{{.Title}}">{{end}}{{if .DownloadURL}}<a class="share-button share-download" href="{{.DownloadURL}}">{{.DownloadLabel}}</a>{{end}}</main></body></html>`))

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
	office := share.Kind == "office"
	generic := share.Kind == "file"
	if generic {
		mediaType = "application/octet-stream"
		if stream && r.URL.Query().Get("download") != "1" {
			fail(w, r, "not_found")
			return
		}
	}
	if office {
		mediaType = officeShareType(share.Path)
	}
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
	if info.Version != share.Version || info.Identity != share.ReadIdentity || !generic && info.Size <= 0 {
		fail(w, r, "not_found")
		return
	}
	if !timer.Stop() || ctx.Err() != nil {
		fail(w, r, "timeout")
		return
	}
	if !stream && office {
		source := s.shareRoute("/image-content/" + r.PathValue("token"))
		s.renderOfficeShare(w, r, ctx, share.ID, source, path.Base(share.Path))
		return
	}
	if !stream {
		setPlaybackPageHeaders(w)
		w.Header().Set("Content-Security-Policy", w.Header().Get("Content-Security-Policy")+"; img-src 'self'")
		w.WriteHeader(http.StatusOK)
		if r.Method != http.MethodHead {
			page := playbackText(r.Header.Get("Accept-Language"))
			page.Title = path.Base(share.Path)
			page.Card = s.shareCard(ctx, page.Language, "image-share", share.ID, page.Title)
			source := s.shareRoute("/image-content/" + r.PathValue("token"))
			if !generic {
				page.Source = source
			}
			page.DownloadURL, page.DownloadLabel = s.shareDownloadURL(ctx, id, source), shareDownloadLabel(page.Language)
			_ = publicImagePage.Execute(w, page)
		}
		return
	}
	viewer, allowed := s.sharePlaybackVisitor(r, id)
	if !allowed {
		fail(w, r, "permission_denied")
		return
	}
	if !s.checkShareDownload(w, r, id, path.Base(share.Path)) {
		return
	}
	if office && r.URL.Query().Get("download") != "1" && info.Size > maxOfficeSharePreview {
		fail(w, r, "too_large")
		return
	}
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w, finish := s.shareMediaWriter(ctx, w, r, id, viewer, share.ExpiresMS)
	defer finish()
	serveSharedBytes(w, r, ctx, file, mediaType, share.Version, share.Version, info.Size, share.ExpiresMS, func() bool {
		_, err := s.store.GetImageShare(ctx, id, time.Now().UnixMilli())
		_, ok := s.shareOwner(share.Owner, share.RootID)
		return err == nil && ok && s.sharePlaybackAllowed(r, id)
	})
}

func (s *Server) serveImageBytes(w http.ResponseWriter, r *http.Request) {
	purpose, id := s.resolveShareToken(r.Context(), r.PathValue("token"))
	if purpose != "image-share" {
		fail(w, r, "not_found")
		return
	}
	s.serveImageShare(w, r, id, true)
}
