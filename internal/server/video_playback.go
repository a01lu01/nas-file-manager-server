package server

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"html/template"
	"net/http"
	"net/url"
	"path"
	"strconv"
	"strings"
	"time"

	"github.com/a01lu01/nas-file-manager-server/internal/config"
	"github.com/a01lu01/nas-file-manager-server/internal/files"
	"github.com/a01lu01/nas-file-manager-server/internal/store"
)

const playbackLifetime = 6 * time.Hour

func (s *Server) videoTokenMAC(purpose, value string) []byte {
	mac := hmac.New(sha256.New, s.videoShareKey)
	mac.Write([]byte(purpose + ":" + value))
	return mac.Sum(nil)
}

func (s *Server) signVideoToken(purpose, value string) string {
	return value + "." + hex.EncodeToString(s.videoTokenMAC(purpose, value))
}

func (s *Server) videoToken(purpose, signed string) (string, bool) {
	return s.readVideoToken(purpose, signed, 160)
}

func (s *Server) readVideoToken(purpose, signed string, limit int) (string, bool) {
	if len(s.videoShareKey) == 0 || len(signed) > limit {
		return "", false
	}
	index := strings.LastIndexByte(signed, '.')
	if index < 1 || len(signed)-index-1 != sha256.Size*2 {
		return "", false
	}
	signature, err := hex.DecodeString(signed[index+1:])
	if err != nil || !hmac.Equal(signature, s.videoTokenMAC(purpose, signed[:index])) {
		return "", false
	}
	return signed[:index], true
}

func (s *Server) shareOwner(ownerID, rootID string) (config.Principal, bool) {
	owner, ok := s.owner(ownerID)
	if !ok || !s.videoSharingEnabled(rootID) || !permitted(owner, rootID, "read") || owner.Kind == "worker" {
		return owner, false
	}
	return owner, strings.HasPrefix(ownerID, "nas-") || owner.Kind == "administrator" ||
		permitted(owner, rootID, config.VideoShare) && permitted(owner, rootID, "list")
}

func (s *Server) openVerifiedVideoOutput(check, attempt string, out store.MediaOutput) (files.File, string) {
	if !validVideoToken(check, 32) || !validVideoToken(attempt, 32) || out.State != "verified" {
		return nil, "media_output_not_ready"
	}
	return s.openSealedMediaOutput(store.MediaCheck{ID: check, AttemptID: attempt}, out)
}

// The publishing actor and the share creator may be different. Playback uses
// the creator's current NAS authorization before opening a bound asset.
func (s *Server) openPlaybackVersion(ctx context.Context, share store.VideoShare, p store.VideoPublication) (files.File, func(), string) {
	owner, ok := s.videoOwner(share.Owner, share.RootID)
	if !ok {
		return nil, nil, "permission_denied"
	}
	v, err := s.store.GetVideo(ctx, share.RootID, share.VideoID)
	if err != nil || v.CurrentAssetID != p.SourceAssetID || v.PublishedAssetID != p.ID {
		return nil, nil, "video_location_unavailable"
	}
	if _, live := s.shareOwner(share.Owner, share.RootID); !live {
		return s.openWatchedPlayback(ctx, share, v, p)
	}
	root, release, err := s.openRoot(ctx, owner, share.RootID)
	if err != nil {
		return nil, nil, files.Code(err)
	}
	if strings.HasPrefix(v.Asset.ReadIdentity, "watch:") {
		// For an online owner, require a live SMB open and confirm the local
		// object before promoting the read proof. A denial must never fall
		// through to a different account.
		current, err := root.Stat(v.Asset.Path)
		if err != nil {
			release()
			return nil, nil, "permission_denied"
		}
		a, _, code := s.checkShareVideoFile(ctx, s.watchState(v.Asset.RootID), root, v.Asset.Path, current.Version)
		if code != "" || a.Identity != v.Asset.Identity || a.Version != v.Asset.Version || a.SizeBytes != p.SizeBytes || p.Version != a.Version || p.CheckID != "" ||
			s.store.ConfirmWatchRead(ctx, v, a) != nil {
			release()
			return nil, nil, "source_changed"
		}
		v.Asset.ReadIdentity, v.Asset.ReadVersion, v.Asset.ReadParentIdentity, v.Asset.ReadRevision = a.ReadIdentity, a.ReadVersion, a.ReadParentIdentity, a.ReadRevision
	}
	file, code := s.openPlaybackSource(ctx, root, v, p, share.Owner)
	if code != "" {
		release()
		return nil, nil, code
	}
	if file != nil {
		return playbackHandle{file, v.Asset.ReadVersion}, release, ""
	}
	release()
	file, code = s.openPlaybackOutput(ctx, p)
	return file, func() {}, code
}

// A nil file on success means the published version is in the private output store.
func (s *Server) openPlaybackSource(ctx context.Context, root *files.Root, v store.Video, p store.VideoPublication, owner string) (files.File, string) {
	state, ok := s.monitor.Status(v.Asset.RootID)
	if v.CurrentAssetID != p.SourceAssetID || !ok || state.Revision != v.Asset.RootRevision {
		return nil, "video_location_unavailable"
	}
	if root.Revision != v.Asset.ReadRevision {
		return nil, "root_mapping_changed"
	}
	// The publishing actor has a private-output grant. Other share owners
	// still prove access to the bound source before using that output.
	if p.CheckID != "" && p.Actor == owner && !s.recordingRules(v.Asset.RootID).Managed(v.Asset.Path) {
		return nil, ""
	}
	source, code := s.openPublishedNASFile(ctx, root, v.Asset)
	if code != "" {
		return nil, code
	}
	if p.CheckID == "" && (p.Version == v.Asset.ReadVersion || p.Version == v.Asset.Version) && p.SizeBytes == v.Asset.SizeBytes {
		return source, ""
	}
	source.Close()
	if p.CheckID == "" {
		return nil, "source_changed"
	}
	return nil, ""
}

func (s *Server) openPlaybackOutput(ctx context.Context, p store.VideoPublication) (files.File, string) {
	out, err := s.store.GetMediaOutput(ctx, store.MediaCheck{ID: p.CheckID, AttemptID: p.AttemptID})
	if err != nil || out.Version != p.Version || out.SizeBytes != p.SizeBytes {
		return nil, "media_output_changed"
	}
	return s.openVerifiedVideoOutput(p.CheckID, p.AttemptID, out)
}

func playbackFilename(name string, publication store.VideoPublication) string {
	if publication.CheckID == "" {
		return name
	}
	return strings.TrimSuffix(name, path.Ext(name)) + ".mp4"
}

func (s *Server) openPublishedNASFile(ctx context.Context, root *files.Root, asset store.VideoAsset) (files.File, string) {
	if parent, ok := s.monitor.Directory(asset.RootID, asset.RootRevision, asset.ParentIdentity); ok {
		asset.Path = path.Join(parent, asset.Name)
	}
	if !sharePathAllowed(asset.Path) || (asset.State == "needs_verification" && asset.Reason != "restart_gap") {
		return nil, "source_changed"
	}
	// A paired move may update the monitored parent before a client visits
	// the mapping screen. The local and remote file identities still match.
	if asset.State == "location_pending" && !s.readBoundVideo(asset) {
		parent, err := videoParent(root, path.Dir(asset.Path))
		if err != nil {
			return nil, files.Code(err)
		}
		asset.ReadParentIdentity = parent.Identity
	}
	return s.openBoundMediaInput(ctx, root, asset, false)
}

var publicVideoPage = template.Must(template.New("video").Parse(`<!doctype html>
<html lang="{{.Language}}">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1, viewport-fit=cover">
<title>{{.Title}}</title>` + shareCardHead + `
<meta property="og:title" content="{{.Title}}">
{{if .Script}}<script src="{{.Script}}" defer></script>{{end}}
{{if .Watch}}<script src="{{.WatchScript}}" defer></script>{{end}}
<style>` + publicShareStyles + `</style>
</head>
<body><main class="share-page is-video"><h1>{{.Title}}</h1>
{{if .Source}}<div class="playback-shell"><div class="playback-stage">
<video controls playsinline {{if not .DownloadURL}}controlslist="nodownload"{{end}} preload="metadata" src="{{.Source}}" aria-label="{{.Title}}" data-publication="{{.Publication}}" data-nfm-player data-resume="{{.Resume}}"{{if .Watch}} data-watch="{{.Watch}}"{{end}}></video>
</div>` + playbackControlsHTML + `</div>
{{if .DownloadURL}}<a class="share-button share-download" data-playback-download href="{{.DownloadURL}}">{{.DownloadLabel}}</a>{{end}}
{{else}}<p class="share-message">{{.Message}}</p>{{end}}
</main></body></html>`))

type playbackPage struct {
	Card                                                          shareCard
	Language, Title, Message, Source, Publication, Script, Resume string
	Player                                                        playerText
	DownloadURL, DownloadLabel, Watch, WatchScript                string
}

func playbackText(header string) playbackPage {
	code := strings.ToLower(strings.TrimSpace(strings.SplitN(header, ",", 2)[0]))
	switch {
	case strings.HasPrefix(code, "zh-hk"), strings.HasPrefix(code, "zh-tw"), strings.HasPrefix(code, "zh-hant"):
		return playbackPage{Language: "zh-HK", Player: playerLabels("zh-HK"), Title: "分享影片", Message: "此影片暫時無法播放。請向分享者確認連結。"}
	case strings.HasPrefix(code, "zh"):
		return playbackPage{Language: "zh-CN", Player: playerLabels("zh-CN"), Title: "分享视频", Message: "此视频暂时无法播放。请向分享者确认链接。"}
	default:
		return playbackPage{Language: "en", Player: playerLabels("en"), Title: "Shared video", Message: "This video is unavailable. Check the link with the person who shared it."}
	}
}

func setPlaybackPageHeaders(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; media-src 'self'; base-uri 'none'; frame-ancestors 'none'")
	w.Header().Set("X-Robots-Tag", "noindex, nofollow")
	w.Header().Set("Referrer-Policy", "no-referrer")
}

func renderPlaybackPage(w http.ResponseWriter, r *http.Request, status int, page playbackPage) {
	setPlaybackPageHeaders(w)
	if page.Script != "" {
		w.Header().Set("Content-Security-Policy", w.Header().Get("Content-Security-Policy")+"; script-src 'self'; connect-src 'self'")
	}
	w.WriteHeader(status)
	if r.Method != http.MethodHead {
		_ = publicVideoPage.Execute(w, page)
	}
}

func (s *Server) serveVideoShare(w http.ResponseWriter, r *http.Request) {
	purpose, shareID := s.resolveShareToken(r.Context(), r.PathValue("token"))
	switch purpose {
	case "image-share":
		s.serveImageShare(w, r, shareID, false)
		return
	case "folder-share":
		s.serveFolderShare(w, r)
		return
	}
	page := playbackText(r.Header.Get("Accept-Language"))
	if purpose != "share" {
		renderPlaybackPage(w, r, http.StatusNotFound, page)
		return
	}
	ctx, cancel := files.Deadline(r.Context())
	defer cancel()
	now := time.Now()
	share, err := s.store.GetVideoShare(ctx, shareID, now.UnixMilli())
	if err != nil {
		renderPlaybackPage(w, r, http.StatusNotFound, page)
		return
	}
	if _, ok := s.videoOwner(share.Owner, share.RootID); !ok {
		renderPlaybackPage(w, r, http.StatusNotFound, page)
		return
	}
	if !s.gateSharePage(w, r, share.ID) {
		return
	}
	v, err := s.store.GetVideo(ctx, share.RootID, share.VideoID)
	if err != nil {
		renderPlaybackPage(w, r, http.StatusNotFound, page)
		return
	}
	p, err := s.store.GetVideoPublication(ctx, v.PublishedAssetID, share.VideoID, share.RootID)
	if err != nil {
		renderPlaybackPage(w, r, http.StatusNotFound, page)
		return
	}
	releaseSlot, ok := s.takeVideoStream(w, r)
	if !ok {
		return
	}
	defer releaseSlot()
	file, release, code := s.openPlaybackVersion(ctx, share, p)
	if code != "" {
		renderPlaybackPage(w, r, http.StatusNotFound, page)
		return
	}
	file.Close()
	release()
	expires := min(share.ExpiresMS, now.Add(playbackLifetime).UnixMilli())
	token := s.signVideoToken("playback", share.ID+"."+p.ID+"."+strconv.FormatInt(expires, 10))
	page.Source = s.shareRoute("/play/" + token)
	page.Script = s.shareRoute("/share-player.js")
	page.Publication, page.Resume = p.ID, share.ID
	page.Title = playbackFilename(v.Asset.Name, p)
	page.Card = s.shareCard(ctx, page.Language, "share", share.ID, page.Title)
	page.Watch = s.watchingEndpoint(r, r.PathValue("token"), share.ID, share.VideoID, p.ID, page.Title, expires)
	page.WatchScript = s.shareRoute("/share-statistics.js")
	page.DownloadURL, page.DownloadLabel = s.shareDownloadURL(ctx, share.ID, page.Source), shareDownloadLabel(page.Language)
	w.Header().Set("X-NFM-Playback", page.Source)
	if page.DownloadURL != "" {
		w.Header().Set("X-NFM-Download", page.DownloadURL)
	}
	w.Header().Set("X-NFM-Publication", page.Publication)
	w.Header().Set("X-NFM-Filename", url.PathEscape(page.Title))
	renderPlaybackPage(w, r, http.StatusOK, page)
}

func (s *Server) takeVideoStream(w http.ResponseWriter, r *http.Request) (func(), bool) {
	if s.playbackGate.TryRLock() {
		select {
		case s.videoStreams <- struct{}{}:
			return func() { <-s.videoStreams; s.playbackGate.RUnlock() }, true
		default:
			s.playbackGate.RUnlock()
		}
	}
	w.Header().Set("Retry-After", "1")
	fail(w, r, "queue_full")
	return nil, false
}

func (s *Server) serveVideoPlayback(w http.ResponseWriter, r *http.Request) {
	value, ok := s.videoToken("playback", r.PathValue("token"))
	parts := strings.Split(value, ".")
	if !ok || len(parts) != 3 || !validVideoToken(parts[0], 32) || !validVideoToken(parts[1], 32) {
		fail(w, r, "not_found")
		return
	}
	now := time.Now()
	expires, err := strconv.ParseInt(parts[2], 10, 64)
	if err != nil || expires <= now.UnixMilli() {
		fail(w, r, "not_found")
		return
	}
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	openTimer := time.AfterFunc(30*time.Second, cancel)
	defer openTimer.Stop()
	share, err := s.store.GetVideoShare(ctx, parts[0], now.UnixMilli())
	if err != nil {
		fail(w, r, "not_found")
		return
	}
	viewer, allowed := s.sharePlaybackVisitor(r, share.ID)
	if !allowed {
		fail(w, r, "permission_denied")
		return
	}
	v, err := s.store.GetVideo(ctx, share.RootID, share.VideoID)
	if err != nil {
		fail(w, r, "not_found")
		return
	}
	if v.PublishedAssetID != parts[1] {
		fail(w, r, "precondition_failed")
		return
	}
	p, err := s.store.GetVideoPublication(ctx, parts[1], share.VideoID, share.RootID)
	if err != nil {
		fail(w, r, "not_found")
		return
	}
	releaseSlot, ok := s.takeVideoStream(w, r)
	if !ok {
		return
	}
	defer releaseSlot()
	file, release, code := s.openPlaybackVersion(ctx, share, p)
	if code != "" {
		fail(w, r, "not_found")
		return
	}
	defer release()
	defer file.Close()
	if !openTimer.Stop() || ctx.Err() != nil {
		fail(w, r, "timeout")
		return
	}
	if _, err := s.store.GetVideoShare(ctx, share.ID, time.Now().UnixMilli()); err != nil {
		fail(w, r, "not_found")
		return
	}
	if _, ok := s.videoOwner(share.Owner, share.RootID); !ok {
		fail(w, r, "not_found")
		return
	}
	if !s.checkShareDownload(w, r, share.ID, playbackFilename(v.Asset.Name, p)) {
		return
	}
	latest, err := s.store.GetVideo(ctx, share.RootID, share.VideoID)
	if err != nil || latest.PublishedAssetID != p.ID {
		fail(w, r, "precondition_failed")
		return
	}
	w, finish := s.shareMediaWriter(ctx, w, r, share.ID, viewer, expires)
	defer finish()
	proof := p.Version
	if h, ok := file.(playbackHandle); ok {
		proof = h.version
	}
	serveSharedBytes(w, r, ctx, file, p.MediaType, p.ID, proof, p.SizeBytes, expires, func() bool {
		if !s.sharePlaybackAllowed(r, share.ID) {
			return false
		}
		if _, err := s.store.GetVideoShare(ctx, share.ID, time.Now().UnixMilli()); err != nil {
			return false
		}
		_, ok := s.videoOwner(share.Owner, share.RootID)
		return ok
	})
}

func serveSharedBytes(w http.ResponseWriter, r *http.Request, ctx context.Context, file files.File,
	mediaType, etag, version string, size, expires int64, active func() bool) {
	if ranges := r.Header.Values("Range"); len(ranges) > 1 || len(ranges) == 1 &&
		(len(ranges[0]) > 80 || strings.Contains(ranges[0], ",")) {
		w.Header().Set("Content-Range", fmt.Sprintf("bytes */%d", size))
		w.WriteHeader(http.StatusRequestedRangeNotSatisfiable)
		return
	}
	w.Header().Set("Content-Type", mediaType)
	w.Header().Set("ETag", `"`+etag+`"`)
	ctl := http.NewResponseController(w)
	_ = ctl.SetWriteDeadline(time.Now().Add(30 * time.Second))
	defer ctl.SetWriteDeadline(time.Time{})
	nextCheck := time.Now().Add(time.Second)
	validate := func() bool {
		now := time.Now()
		if ctx.Err() != nil || now.UnixMilli() >= expires {
			return false
		}
		if now.Before(nextCheck) {
			return true
		}
		if !active() {
			return false
		}
		stat, err := file.Stat()
		if err != nil || files.Describe(stat).Version != version || stat.Size() != size {
			return false
		}
		nextCheck = now.Add(time.Second)
		_ = ctl.SetWriteDeadline(now.Add(30 * time.Second))
		return true
	}
	http.ServeContent(w, r, "", time.Time{}, authorizedFile{file, validate})
}
