package webui

import (
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
)

func TestEmbeddedUIUsesLocalAssetsAndPolicy(t *testing.T) {
	handler := Handler()
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, httptest.NewRequest("GET", "/", nil))
	if response.Code != 200 || !strings.Contains(response.Header().Get("Content-Security-Policy"), "connect-src 'self'") {
		t.Fatal(response.Code, response.Header())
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
