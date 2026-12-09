package server

import (
	"context"
	"html/template"
	"net/http"
	"net/url"
	"path"
	"strings"
)

const maxOfficeSharePreview = 50 << 20

func officeShareType(name string) string {
	switch strings.ToLower(path.Ext(name)) {
	case ".doc":
		return "application/msword"
	case ".docx":
		return "application/vnd.openxmlformats-officedocument.wordprocessingml.document"
	case ".xls":
		return "application/vnd.ms-excel"
	case ".xlsx":
		return "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet"
	case ".ppt":
		return "application/vnd.ms-powerpoint"
	case ".pptx":
		return "application/vnd.openxmlformats-officedocument.presentationml.presentation"
	default:
		return ""
	}
}

func officeShareLabel(lang string) string {
	switch lang {
	case "zh-CN":
		return "文档"
	case "zh-HK":
		return "文件"
	default:
		return "Document"
	}
}

func (s *Server) officeFrameURL(source, name string) string {
	params := url.Values{"source": {source}, "name": {name}}
	return s.shareRoute("/office-preview.html") + "#" + params.Encode()
}

var publicOfficePage = template.Must(template.New("office").Parse(`<!doctype html>
<html lang="{{.Language}}"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1, viewport-fit=cover">
<title>{{.Title}}</title>` + shareCardHead + `<style>` + publicShareStyles + `</style></head>
<body><main class="share-page"><h1>{{.Title}}</h1><iframe class="office-frame" src="{{.Source}}" title="{{.Title}}"></iframe>
{{if .DownloadURL}}<a class="share-button share-download" href="{{.DownloadURL}}">{{.DownloadLabel}}</a>{{end}}</main></body></html>`))

func (s *Server) renderOfficeShare(w http.ResponseWriter, r *http.Request, ctx context.Context, id, source, name string) {
	setPlaybackPageHeaders(w)
	w.Header().Set("Content-Security-Policy", w.Header().Get("Content-Security-Policy")+"; frame-src 'self'")
	w.WriteHeader(http.StatusOK)
	if r.Method == http.MethodHead {
		return
	}
	page := playbackText(r.Header.Get("Accept-Language"))
	page.Title = name
	page.Card = s.shareCard(ctx, page.Language, "image-share", id, name)
	page.Source = s.officeFrameURL(source, name)
	page.DownloadURL, page.DownloadLabel = s.shareDownloadURL(ctx, id, source), shareDownloadLabel(page.Language)
	_ = publicOfficePage.Execute(w, page)
}
