package webui

import (
	"embed"
	"html"
	"io/fs"
	"net/http"
	"strings"
	"time"
)

//go:embed dist
var content embed.FS

func Handler(version string) http.Handler {
	root, _ := fs.Sub(content, "dist")
	static := http.FileServerFS(root)
	shell, _ := fs.ReadFile(root, "index.html")
	const versionMeta = `<meta name="nfm-server-version" content="`
	index := strings.Replace(string(shell), versionMeta+`"`, versionMeta+html.EscapeString(version)+`"`, 1)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			http.NotFound(w, r)
			return
		}
		name := strings.TrimPrefix(r.URL.Path, "/")
		if name == "" {
			name = "index.html"
		}
		if name != "index.html" && name != "THIRD-PARTY-NOTICES.txt" && !strings.HasPrefix(name, "assets/") {
			http.NotFound(w, r)
			return
		}
		info, err := fs.Stat(root, name)
		if err != nil || info.IsDir() {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Security-Policy", "default-src 'none'; script-src 'self'; style-src 'self'; img-src 'self' data:; connect-src 'self'; font-src 'self'; base-uri 'none'; frame-ancestors 'none'; form-action 'self'")
		w.Header().Set("X-Frame-Options", "DENY")
		if strings.HasPrefix(name, "assets/") {
			w.Header().Set("Cache-Control", "private, max-age=31536000, immutable")
		}
		if r.URL.Path == "/" {
			w.Header().Set("Cache-Control", "no-store")
			http.ServeContent(w, r, "index.html", time.Time{}, strings.NewReader(index))
			return
		}
		static.ServeHTTP(w, r)
	})
}
