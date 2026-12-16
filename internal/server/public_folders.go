package server

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"html/template"
	"net/http"
	"net/url"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/a01lu01/nas-file-manager-server/internal/config"
	"github.com/a01lu01/nas-file-manager-server/internal/files"
	"github.com/a01lu01/nas-file-manager-server/internal/store"
)

const folderSharePageSize = 32

func (s *Server) shareRoute(name string) string {
	base, _ := url.Parse(s.config.PublicURL)
	return strings.TrimRight(base.Path, "/") + name
}

func childSharePath(relative string, allowRoot bool) (string, bool) {
	name, err := files.Path(relative, allowRoot)
	return name, err == nil && sharePathAllowed(name)
}

func (s *Server) sharedFolderLocation(root *files.Root, share store.FolderShare) (string, bool) {
	if root.Revision != share.ReadRevision {
		return "", false
	}
	name := share.Path
	if current, ok := s.monitor.Directory(share.RootID, share.RootRevision, share.Identity); ok {
		name = current
	}
	if _, ok := childSharePath(name, true); !ok {
		return "", false
	}
	local, err := s.currentShareObject(root, store.MonitorCandidate{RootID: share.RootID, Revision: share.RootRevision, Path: name})
	if err != nil || !local.Directory || local.Identity != share.Identity {
		return "", false
	}
	readable, err := videoParent(root, name)
	return name, err == nil && readable.Identity == share.ReadIdentity
}

func (s *Server) openPublicFolder(ctx context.Context, token string) (store.FolderShare, *files.Root, string, func(), bool) {
	purpose, id := s.resolveShareToken(ctx, token)
	if purpose != "folder-share" {
		return store.FolderShare{}, nil, "", nil, false
	}
	share, err := s.store.GetFolderShare(ctx, id, time.Now().UnixMilli())
	if err != nil {
		return store.FolderShare{}, nil, "", nil, false
	}
	owner, ok := s.shareOwner(share.Owner, share.RootID)
	if !ok {
		return store.FolderShare{}, nil, "", nil, false
	}
	root, release, err := s.openRoot(ctx, owner, share.RootID)
	if err != nil {
		return store.FolderShare{}, nil, "", nil, false
	}
	name, ok := s.sharedFolderLocation(root, share)
	if !ok {
		release()
		return store.FolderShare{}, nil, "", nil, false
	}
	return share, root, name, release, true
}

type folderPageText struct {
	Language, Title, Back, Prev, Next, Empty, Unavailable string
	Navigation, Pages, Folder, Video                      string
}

func sharedFolderText(header string) folderPageText {
	switch playbackText(header).Language {
	case "zh-CN":
		return folderPageText{
			Language: "zh-CN", Title: "分享文件夹", Back: "返回目录", Prev: "上一页", Next: "下一页",
			Empty: "此页没有可播放的录像或文件夹。", Unavailable: "分享链接或文件暂时不可用，请联系分享者。",
			Navigation: "目录路径", Pages: "分页", Folder: "文件夹", Video: "视频",
		}
	case "zh-HK":
		return folderPageText{
			Language: "zh-HK", Title: "分享資料夾", Back: "返回目錄", Prev: "上一頁", Next: "下一頁",
			Empty: "這一頁沒有可預覽的檔案或資料夾。", Unavailable: "分享連結或檔案暫時無法使用，請聯絡分享者。",
			Navigation: "目錄路徑", Pages: "分頁", Folder: "資料夾", Video: "影片",
		}
	default:
		return folderPageText{
			Language: "en", Title: "Shared folder", Back: "Back to folder", Prev: "Previous page", Next: "Next page",
			Empty: "There are no supported files or folders on this page.", Unavailable: "This share or file is unavailable. Contact the person who shared it.",
			Navigation: "Folder path", Pages: "Pages", Folder: "Folder", Video: "Video",
		}
	}
}

type sharedFolderItem struct {
	Name, URL, Anchor, MediaType string
	Directory                    bool
}

type folderCrumb struct {
	Name, URL string
}

type sharedFolderPage struct {
	folderPageText
	Card                                                    shareCard
	Name, BackURL, PrevURL, NextURL, Source, Script, Resume string
	PreviousVideo, NextVideo, OfficeFrame                   string
	Image                                                   bool
	DownloadURL, DownloadLabel, Watch, WatchScript          string
	Player                                                  playerText
	Failed                                                  bool
	Items                                                   []sharedFolderItem
	Crumbs                                                  []folderCrumb
}

var publicFolderPage = template.Must(template.New("folder").Parse(`<!doctype html>
<html lang="{{.Language}}">
<head>
<meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1, viewport-fit=cover">
<title>{{if .Name}}{{.Name}}{{else}}{{.Title}}{{end}}</title>` + shareCardHead + `
{{if .Script}}<script src="{{.Script}}" defer></script>{{end}}
{{if .Watch}}<script src="{{.WatchScript}}" defer></script>{{end}}
<style>` + publicShareStyles + `</style>
</head>
<body><main class="share-page{{if .Source}} is-video{{end}}">
{{if .Crumbs}}<nav class="breadcrumbs" aria-label="{{.Navigation}}"><ol>
{{range .Crumbs}}<li><a href="{{.URL}}">{{.Name}}</a></li>{{end}}
</ol></nav>{{end}}
<h1>{{if .Name}}{{.Name}}{{else}}{{.Title}}{{end}}</h1>
{{if .Failed}}<p class="share-message">{{.Unavailable}}</p>
{{if .BackURL}}<div class="share-buttons"><a class="share-button" href="{{.BackURL}}">{{.Back}}</a></div>{{end}}
{{else if .Source}}
{{if .OfficeFrame}}<iframe class="office-frame" src="{{.OfficeFrame}}" title="{{.Name}}"></iframe>
{{else if .Image}}<img class="page-image" src="{{.Source}}" alt="{{.Name}}">
{{else}}<div class="playback-shell"><div class="playback-stage">
<video controls playsinline {{if not .DownloadURL}}controlslist="nodownload"{{end}} preload="metadata" src="{{.Source}}" aria-label="{{.Name}}" data-nfm-player data-resume="{{.Resume}}"{{if .Watch}} data-watch="{{.Watch}}"{{end}}></video>
</div>` + playbackControlsHTML + `</div>{{end}}
<div class="share-buttons">
<a class="share-button" href="{{.BackURL}}">{{.Back}}</a>
{{if .DownloadURL}}<a class="share-button" href="{{.DownloadURL}}">{{.DownloadLabel}}</a>{{end}}
{{if .PreviousVideo}}<a class="share-button" href="{{.PreviousVideo}}">{{.Prev}}</a>{{end}}
{{if .NextVideo}}<a class="share-button" href="{{.NextVideo}}" data-next-video>{{.Next}}</a>
<label><input type="checkbox" data-continuous>{{.Player.Continuous}}</label>{{end}}
</div>
{{else}}
{{if .Items}}<ul class="share-items">{{range .Items}}<li id="{{.Anchor}}"><a class="share-item" href="{{.URL}}">
<span class="item-name">{{.Name}}</span><span class="item-kind">{{if .Directory}}{{$.Folder}}{{else if .MediaType}}{{.MediaType}}{{else}}{{$.Video}}{{end}}</span>
</a></li>{{end}}</ul>{{else}}<p class="share-message">{{.Empty}}</p>{{end}}
{{if or .PrevURL .NextURL}}<nav class="share-buttons" aria-label="{{.Pages}}">
{{if .PrevURL}}<a class="share-button" rel="prev" href="{{.PrevURL}}">{{.Prev}}</a>{{end}}
{{if .NextURL}}<a class="share-button" rel="next" href="{{.NextURL}}">{{.Next}}</a>{{end}}
</nav>{{end}}
{{end}}
</main></body></html>`))

func renderFolderPage(w http.ResponseWriter, r *http.Request, status int, page sharedFolderPage) {
	setPlaybackPageHeaders(w)
	csp := w.Header().Get("Content-Security-Policy")
	if page.Script != "" {
		csp += "; script-src 'self'"
	}
	if page.Watch != "" {
		csp += "; connect-src 'self'"
	}
	if page.OfficeFrame != "" {
		csp += "; frame-src 'self'"
	}
	if page.Image {
		csp += "; img-src 'self'"
	}
	w.Header().Set("Content-Security-Policy", csp)
	w.WriteHeader(status)
	if r.Method != http.MethodHead {
		_ = publicFolderPage.Execute(w, page)
	}
}

type folderPosition struct {
	after, before string
}

func readFolderPosition(query url.Values) (folderPosition, bool) {
	position := folderPosition{after: query.Get("after"), before: query.Get("before")}
	if position.after != "" && position.before != "" {
		return folderPosition{}, false
	}
	for _, name := range []string{position.after, position.before} {
		if name == "" {
			continue
		}
		if _, ok := childSharePath(name, false); !ok || len(name) > 255 || path.Base(name) != name {
			return folderPosition{}, false
		}
	}
	return position, true
}

func folderURL(link, dir string, position folderPosition, file string) string {
	params := url.Values{}
	if dir != "." && dir != "" {
		params.Set("dir", dir)
	}
	if position.after != "" {
		params.Set("after", position.after)
	}
	if position.before != "" {
		params.Set("before", position.before)
	}
	if file != "" {
		params.Set("file", file)
	}
	if len(params) == 0 {
		return link
	}
	return link + "?" + params.Encode()
}

func folderListAnchor(name string) string {
	sum := sha256.Sum256([]byte(name))
	return "entry-" + hex.EncodeToString(sum[:8])
}

func folderBreadcrumbs(link, rootName, dir string) []folderCrumb {
	if dir == "." {
		return nil
	}
	crumbs := []folderCrumb{{Name: rootName, URL: link}}
	parent := path.Dir(dir)
	if parent == "." {
		return crumbs
	}
	current := "."
	for _, part := range strings.Split(parent, "/") {
		current = path.Join(current, part)
		crumbs = append(crumbs, folderCrumb{Name: part, URL: folderURL(link, current, folderPosition{}, "")})
	}
	return crumbs
}

func (page *sharedFolderPage) setPagination(link, dir string, position folderPosition, items []files.Info, more bool) {
	backward := position.before != ""
	if len(items) == 0 {
		if backward || position.after != "" {
			page.PrevURL = folderURL(link, dir, folderPosition{}, "")
		}
		return
	}
	if backward && more || !backward && position.after != "" {
		page.PrevURL = folderURL(link, dir, folderPosition{before: items[0].Name}, "")
	}
	if backward || more {
		page.NextURL = folderURL(link, dir, folderPosition{after: items[len(items)-1].Name}, "")
	}
}

func (s *Server) serveFolderShare(w http.ResponseWriter, r *http.Request) {
	page := sharedFolderPage{folderPageText: sharedFolderText(r.Header.Get("Accept-Language"))}
	unavailable := func() {
		page.Failed = true
		renderFolderPage(w, r, http.StatusNotFound, page)
	}
	ctx, cancel := files.Deadline(r.Context())
	defer cancel()
	slot, ok := s.takeVideoStream(w, r)
	if !ok {
		return
	}
	defer slot()
	token := r.PathValue("token")
	share, root, name, release, ok := s.openPublicFolder(ctx, token)
	if !ok {
		unavailable()
		return
	}
	defer release()
	if !s.gateSharePage(w, r, share.ID) {
		return
	}
	link := s.shareRoute("/s/" + token)
	rootName := page.Title
	if name != "." {
		rootName = path.Base(name)
	}
	query := r.URL.Query()
	page.Card = s.shareCard(ctx, page.Language, "folder-share", share.ID, rootName)
	position, valid := readFolderPosition(query)
	if !valid {
		unavailable()
		return
	}
	if fileName := query.Get("file"); fileName != "" {
		page.BackURL = link
		relative, valid := childSharePath(fileName, false)
		mediaType := folderPreviewType(relative)
		if !valid || mediaType == "" || s.invalidMountPath(share.RootID, relative) {
			unavailable()
			return
		}
		full := path.Join(name, relative)
		file, info, err := root.OpenRegular(full)
		if err != nil {
			unavailable()
			return
		}
		defer file.Close()
		current, err := root.Stat(full)
		validated, ok := s.sharedFolderLocation(root, share)
		if info.Size <= 0 || err != nil || current.Version != info.Version || !ok || validated != name || !s.folderSessionActive(ctx, share) {
			unavailable()
			return
		}
		expires := strconv.FormatInt(min(share.ExpiresMS, time.Now().Add(playbackLifetime).UnixMilli()), 10)
		tag := s.signVideoToken(folderEntryPurpose(share.ID, relative, info.Version, mediaType), expires)
		params := url.Values{"file": {relative}, "v": {info.Version}, "type": {mediaType}, "entry": {tag}}
		parent := path.Dir(relative)
		if query.Get("dir") != parent && (query.Get("dir") != "" || parent != ".") {
			position = folderPosition{}
		}
		page.BackURL = folderURL(link, parent, position, "") + "#" + folderListAnchor(path.Base(relative))
		page.Name, page.Source = info.Name, s.shareRoute("/folder-content/"+token)+"?"+params.Encode()
		page.Image = strings.HasPrefix(mediaType, "image/")
		page.DownloadURL, page.DownloadLabel = s.shareDownloadURL(ctx, share.ID, page.Source), shareDownloadLabel(page.Language)
		if officeShareType(relative) != "" {
			page.OfficeFrame = s.officeFrameURL(page.Source, info.Name)
		} else if !page.Image {
			page.Script, page.Player = s.shareRoute("/share-player.js"), playerLabels(page.Language)
			page.Resume = share.ID + "-" + folderListAnchor(relative)
			watchExpires, _ := strconv.ParseInt(expires, 10, 64)
			page.Watch = s.watchingEndpoint(r, token, share.ID, folderListAnchor(info.Identity), info.Version, info.Name, watchExpires)
			page.WatchScript = s.shareRoute("/share-statistics.js")
			page.PreviousVideo, page.NextVideo = folderVideoNeighbors(ctx, root, name, relative, link)
		}
		renderFolderPage(w, r, http.StatusOK, page)
		return
	}

	rel, valid := childSharePath(query.Get("dir"), true)
	if !valid || s.invalidMountPath(share.RootID, rel) {
		unavailable()
		return
	}
	full := path.Join(name, rel)
	cursor, compare := position.after, files.CompareNatural
	if position.before != "" {
		cursor = position.before
		compare = func(left, right string) int { return files.CompareNatural(right, left) }
	}
	items, more, err := root.ListMatching(ctx, full, cursor, folderSharePageSize, func(entry string, directory bool) bool {
		_, ok := childSharePath(entry, false)
		return ok && !s.invalidMountPath(share.RootID, entry) && (directory || folderPreviewType(entry) != "")
	}, compare)
	if err != nil {
		unavailable()
		return
	}
	if position.before != "" {
		slices.Reverse(items)
	}
	bindings, err := mappingBindings(ctx, s.store, root, items)
	if err != nil {
		fail(w, r, "storage_failure")
		return
	}
	for _, item := range items {
		child := path.Join(rel, item.Name)
		filePath := path.Join(name, child)
		if item.Directory {
			if _, err := videoParent(root, filePath); err == nil {
				page.Items = append(page.Items, sharedFolderItem{Name: item.Name, URL: folderURL(link, child, folderPosition{}, ""), Anchor: folderListAnchor(item.Name), Directory: true})
			}
			continue
		}
		binding := bindings[readObject(item)]
		if binding.VideoID != "" && !binding.Current && binding.Published && !binding.PrivateOutput &&
			withinSharedFolder(name, binding.CurrentPath) && sameReadableObject(root, binding.CurrentPath, binding.CurrentObject) {
			continue
		}
		if sameReadableObject(root, filePath, readObject(item)) {
			label := ""
			if strings.HasPrefix(folderPreviewType(item.Name), "image/") {
				label = folderImageLabel(page.Language)
			} else if officeShareType(item.Name) != "" {
				label = officeShareLabel(page.Language)
			}
			page.Items = append(page.Items, sharedFolderItem{Name: item.Name, URL: folderURL(link, rel, position, child), Anchor: folderListAnchor(item.Name), MediaType: label})
		}
	}
	if actual, ok := s.sharedFolderLocation(root, share); !ok || actual != name || !s.folderSessionActive(ctx, share) {
		unavailable()
		return
	}
	page.Name = rootName
	page.Crumbs = folderBreadcrumbs(link, rootName, rel)
	if rel != "." {
		page.Name = path.Base(rel)
	}
	page.setPagination(link, rel, position, items, more)
	renderFolderPage(w, r, http.StatusOK, page)
}

func withinSharedFolder(folder, name string) bool {
	_, valid := childSharePath(name, false)
	return valid && (folder == "." || strings.HasPrefix(name, folder+"/"))
}

func sameReadableObject(root *files.Root, name string, object store.ReadObject) bool {
	file, info, err := root.OpenRegular(name)
	if err != nil {
		return false
	}
	defer file.Close()
	return readObject(info) == object
}

func folderEntryPurpose(id, relative, version, mediaType string) string {
	return "folder-entry\x00" + id + "\x00" + relative + "\x00" + version + "\x00" + mediaType
}

func (s *Server) folderSessionActive(ctx context.Context, share store.FolderShare) bool {
	_, ownerActive := s.shareOwner(share.Owner, share.RootID)
	if !ownerActive {
		return false
	}
	_, err := s.store.GetFolderShare(ctx, share.ID, time.Now().UnixMilli())
	return err == nil
}

func streamVideoType(mediaType string) bool {
	return mediaType == "video/mp4" || mediaType == "video/quicktime"
}

func (s *Server) serveFolderContent(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	timer := time.AfterFunc(30*time.Second, cancel)
	defer timer.Stop()
	token := r.PathValue("token")
	query := r.URL.Query()
	name, ok := childSharePath(query.Get("file"), false)
	purpose, shareID := s.resolveShareToken(r.Context(), token)
	version, mediaType := query.Get("v"), query.Get("type")
	if !ok || purpose != "folder-share" || !validVideoToken(version, 64) || mediaType == "" || mediaType != folderPreviewType(name) {
		fail(w, r, "not_found")
		return
	}
	stamp, signed := s.videoToken(folderEntryPurpose(shareID, name, version, mediaType), query.Get("entry"))
	expires, err := strconv.ParseInt(stamp, 10, 64)
	if !signed || err != nil || expires <= time.Now().UnixMilli() {
		fail(w, r, "not_found")
		return
	}
	slot, ok := s.takeVideoStream(w, r)
	if !ok {
		return
	}
	defer slot()
	share, root, folder, release, ok := s.openPublicFolder(ctx, token)
	if ok && s.invalidMountPath(share.RootID, name) {
		release()
		ok = false
	}
	if !ok {
		fail(w, r, "not_found")
		return
	}
	defer release()
	viewer, allowed := s.sharePlaybackVisitor(r, share.ID)
	if !allowed {
		fail(w, r, "permission_denied")
		return
	}
	full := path.Join(folder, name)
	file, info, err := root.OpenRegular(full)
	if err != nil {
		fail(w, r, "not_found")
		return
	}
	defer file.Close()
	current, err := root.Stat(full)
	if err != nil || current.Version != version || info.Version != version || !s.folderSessionActive(ctx, share) {
		fail(w, r, "not_found")
		return
	}
	if actual, ok := s.sharedFolderLocation(root, share); !ok || actual != folder {
		fail(w, r, "not_found")
		return
	}
	if !timer.Stop() || ctx.Err() != nil {
		fail(w, r, "timeout")
		return
	}
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if !s.checkShareDownload(w, r, share.ID, info.Name) {
		return
	}
	if officeShareType(name) != "" && r.URL.Query().Get("download") != "1" && info.Size > maxOfficeSharePreview {
		fail(w, r, "too_large")
		return
	}
	w, finish := s.shareMediaWriter(ctx, w, r, share.ID, viewer, expires)
	defer finish()
	serveSharedBytes(w, r, ctx, file, mediaType, info.Version, info.Version, info.Size, expires,
		func() bool { return s.sharePlaybackAllowed(r, share.ID) && s.folderSessionActive(ctx, share) })
}

func folderPreviewType(name string) string {
	switch strings.ToLower(path.Ext(name)) {
	case ".jpg", ".jpeg":
		return "image/jpeg"
	case ".png":
		return "image/png"
	case ".gif":
		return "image/gif"
	case ".webp":
		return "image/webp"
	case ".avif":
		return "image/avif"
	default:
		if office := officeShareType(name); office != "" {
			return office
		}
		return config.RecordingMediaType(name)
	}
}

func folderImageLabel(language string) string {
	if language == "zh-CN" {
		return "图片"
	}
	if language == "zh-HK" {
		return "圖片"
	}
	return "Image"
}

func folderVideoNeighbors(ctx context.Context, root *files.Root, base, relative, link string) (string, string) {
	parent, name := path.Dir(relative), path.Base(relative)
	directory := path.Join(base, parent)
	eligible := func(name string, isDir bool) bool {
		_, ok := childSharePath(name, false)
		return ok && !isDir && (!strings.HasPrefix(root.Config.ID, mountPrefix) || safeWatchDirectory(name)) && config.RecordingExtension(name) != ""
	}
	lookup := func(compare func(string, string) int, position folderPosition) string {
		items, _, err := root.ListMatching(ctx, directory, name, 8, eligible, compare)
		if err != nil {
			return ""
		}
		for _, item := range items {
			target := path.Join(parent, item.Name)
			if sameReadableObject(root, path.Join(base, target), readObject(item)) {
				return folderURL(link, parent, position, target)
			}
		}
		return ""
	}
	return lookup(func(a, b string) int { return files.CompareNatural(b, a) }, folderPosition{before: name}), lookup(files.CompareNatural, folderPosition{after: name})
}
