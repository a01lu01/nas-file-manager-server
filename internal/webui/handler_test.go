package webui

import (
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
)

func TestEmbeddedUIUsesLocalAssetsAndPolicy(t *testing.T) {
	handler := Handler("0.1.0-dev+abc123")
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, httptest.NewRequest("GET", "/", nil))
	if response.Code != 200 || !strings.Contains(response.Header().Get("Content-Security-Policy"), "connect-src 'self'") {
		t.Fatal(response.Code, response.Header())
	}
	if !strings.Contains(response.Body.String(), `<meta name="nfm-server-version" content="0.1.0-dev+abc123"`) ||
		response.Header().Get("Cache-Control") != "no-store" {
		t.Fatal("build version or HTML cache policy missing", response.Header())
	}
	head := httptest.NewRecorder()
	handler.ServeHTTP(head, httptest.NewRequest("HEAD", "/", nil))
	if head.Code != 200 || head.Body.Len() != 0 || head.Header().Get("Content-Length") != response.Header().Get("Content-Length") {
		t.Fatal("HEAD must describe the injected HTML without a body", head.Code, head.Header())
	}
	assets := regexp.MustCompile(`(?:src|href)="\./(assets/[^"]+)"`).FindAllStringSubmatch(response.Body.String(), -1)
	if len(assets) < 2 {
		t.Fatal("missing local bundled assets", response.Body.String())
	}
	for _, match := range assets {
		r := httptest.NewRecorder()
		handler.ServeHTTP(r, httptest.NewRequest("GET", "/"+match[1], nil))
		if r.Code != 200 {
			t.Fatal(match[1], r.Code)
		}
	}
	for _, name := range []string{"/api/private", "/../go.mod", "/assets/", "/src/main.tsx"} {
		r := httptest.NewRecorder()
		handler.ServeHTTP(r, httptest.NewRequest("GET", name, nil))
		if r.Code != 404 {
			t.Fatal(name, r.Code)
		}
	}
}

func TestEmbeddedVersionIsEscapedAndFollowsEachBuild(t *testing.T) {
	for _, entry := range []struct{ version, expected string }{
		{"0.1.0-dev+first", "0.1.0-dev+first"},
		{"0.1.0-dev+second", "0.1.0-dev+second"},
		{`<>&"`, "&lt;&gt;&amp;&#34;"},
	} {
		response := httptest.NewRecorder()
		Handler(entry.version).ServeHTTP(response, httptest.NewRequest("GET", "/", nil))
		if !strings.Contains(response.Body.String(), `<meta name="nfm-server-version" content="`+entry.expected+`"`) {
			t.Fatalf("version %q missing from shell", entry.version)
		}
	}
}
