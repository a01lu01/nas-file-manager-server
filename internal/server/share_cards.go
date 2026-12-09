package server

import (
	"context"
	_ "embed"
	"net/http"
	"strings"
)

//go:embed share_brand.png
var shareBrandPNG []byte

const shareCardHead = `{{with .Card}}{{if .URL}}
<meta name="description" content="{{.Description}}">
<meta property="og:title" content="{{.Title}}">
<meta property="og:description" content="{{.Description}}">
<meta property="og:image" content="{{.Image}}">
<meta property="og:image:width" content="256"><meta property="og:image:height" content="256">
<meta property="og:site_name" content="{{.Site}}">
<meta property="og:locale" content="{{.Locale}}">
<meta property="og:type" content="website">
<meta property="og:url" content="{{.URL}}">
<meta name="twitter:card" content="summary">
<link rel="canonical" href="{{.URL}}">
{{end}}{{end}}`

type shareCard struct {
	Title, Description, Image, Site, URL, Locale string
}

func (s *Server) shareCard(ctx context.Context, language, purpose, id, name string) shareCard {
	base := strings.TrimRight(s.config.ShareEndpoint(), "/")
	if base == "" || id == "" {
		return shareCard{}
	}
	card := shareCard{URL: s.shareURL(ctx, purpose, id), Image: base + "/share-brand.png"}
	var kind string
	switch language {
	case "zh-CN":
		card.Locale = "zh_CN"
		card.Site, card.Title, card.Description, kind = "NAS 文件管理器", "NAS 文件管理器 · 文件分享", "打开链接，验证后查看", "文件分享"
	case "zh-HK":
		card.Locale = "zh_HK"
		card.Site, card.Title, card.Description, kind = "NAS 檔案管理器", "NAS 檔案管理器 · 檔案分享", "開啟連結，驗證後查看", "檔案分享"
	default:
		card.Locale = "en_US"
		card.Site, card.Title, card.Description, kind = "NAS File Manager", "NAS File Manager · File share", "Open the link to verify access.", "File share"
	}
	access, _, err := s.shareAccess(ctx, id)
	if err == nil && access.Mode == "anonymous" && access.CodeProof == "" && name != "" {
		resource := purpose
		if purpose == "image-share" {
			switch {
			case strings.HasPrefix(folderPreviewType(name), "image/"):
				resource = "image"
			case officeShareType(name) != "":
				resource = "office"
			}
		}
		labels := map[string][3]string{
			"share":        {"视频分享", "影片分享", "Video share"},
			"folder-share": {"文件夹分享", "資料夾分享", "Folder share"},
			"image":        {"图片分享", "圖片分享", "Image share"},
			"office":       {"文档分享", "文件分享", "Document share"},
		}
		if label, ok := labels[resource]; ok {
			switch language {
			case "zh-CN":
				kind = label[0]
			case "zh-HK":
				kind = label[1]
			default:
				kind = label[2]
			}
		}
		card.Title, card.Description = name, card.Site+" · "+kind
	}
	return card
}

func (s *Server) serveShareBrand(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "image/png")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "public, max-age=86400")
	if r.Method != http.MethodHead {
		_, _ = w.Write(shareBrandPNG)
	}
}
