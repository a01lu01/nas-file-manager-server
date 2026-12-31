package main

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
)

func releaseSample() releaseInfo {
	build, _ := strconv.Atoi(buildNumber)
	return releaseInfo{Channel: "internal", Platform: "darwin-arm64", Version: version, Build: build + 1, Minimum: "0.2.9",
		File:   fmt.Sprintf("NFM-Media-Worker-%s-b%d-darwin-arm64.dmg", version, build+1),
		Digest: fmt.Sprintf("%x", sha256.Sum256([]byte("test"))), Size: 4,
		Notes: map[string]string{"zh-CN": "测试", "zh-HK": "測試", "en": "Test"}}
}

func testFeed(t *testing.T, handle http.HandlerFunc) *updateSource {
	t.Helper()
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "" || r.Header.Get("Cookie") != "" || r.URL.RawQuery != "" {
			t.Error("unexpected authentication")
		}
		handle(w, r)
	}))
	t.Cleanup(srv.Close)
	s, err := newUpdateSource("internal", "https://test.invalid/", "192.168.10.42", "darwin-arm64")
	if err != nil {
		t.Fatal(err)
	}
	s.base = srv.URL + "/"
	s.client.Transport = srv.Client().Transport
	return s
}

func TestUpdateFeedBoundary(t *testing.T) {
	s, err := newUpdateSource("release", "https://other.invalid/", "10.0.0.2", "windows-amd64")
	if err != nil || s.base != officialFeed+"windows-amd64/" {
		t.Fatal(s, err)
	}
	for _, address := range []string{"", "127.0.0.1", "::1", "203.0.113.1", "nas.example"} {
		if _, err := newUpdateSource("internal", "https://test.invalid/", address, "linux-amd64"); err == nil {
			t.Fatal(address)
		}
	}
	for _, site := range []string{"", "http://test.invalid/", "https://u@host/", "https://host/?q=/"} {
		if _, err := newUpdateSource("internal", site, "10.0.0.2", "linux-amd64"); err == nil {
			t.Fatal(site)
		}
	}
	if versionRank("0.10.0") <= versionRank("0.9.9") || versionRank("0.3.01") >= 0 {
		t.Fatal("numeric comparison")
	}
	var redirected atomic.Bool
	s = testFeed(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/latest.json" {
			redirected.Store(true)
		}
		w.Header().Set("Location", "/redirected")
		w.WriteHeader(302)
	})
	if _, err := s.check(t.Context()); codeOf(err) != "update_invalid" || redirected.Load() {
		t.Fatal("redirect not rejected", err)
	}
}

func TestUpdatesValidateManifest(t *testing.T) {
	previousBuildStatus := "latest"
	if buildNumber == "1" {
		previousBuildStatus = "update_invalid" // Build 0 is never a valid release.
	}
	for _, tc := range []struct {
		name, want string
		mutate     func(*releaseInfo)
	}{
		{"higher", "available", func(m *releaseInfo) {}},
		{"equal", "latest", func(m *releaseInfo) { m.Build-- }},
		{"previous", "latest", func(m *releaseInfo) { m.Version = "0.3.1"; m.Build = 99 }},
		{"previousBuild", previousBuildStatus, func(m *releaseInfo) { m.Build -= 2 }},
		{"minimum", "incompatible", func(m *releaseInfo) { m.Minimum = "7.0.0"; m.Version = "8.0.0" }},
		{"malformed", "update_invalid", func(m *releaseInfo) { m.Version = "bad" }},
		{"digest", "update_invalid", func(m *releaseInfo) { m.Digest = "abc" }},
		{"platform", "update_invalid", func(m *releaseInfo) { m.Platform = "linux-amd64" }},
		{"channel", "update_invalid", func(m *releaseInfo) { m.Channel = "release" }},
		{"size", "update_invalid", func(m *releaseInfo) { m.Size = 0 }},
		{"nontext", "update_invalid", func(m *releaseInfo) { m.Notes["en"] = "<script>" }},
		{"too_long", "update_invalid", func(m *releaseInfo) { m.Notes["en"] = strings.Repeat("x", maxUpdateManifest) }},
		{"absolute", "update_invalid", func(m *releaseInfo) { m.File = "https://elsewhere.invalid/a.dmg" }},
		{"traversal", "update_invalid", func(m *releaseInfo) { m.File = "../x.dmg" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := releaseSample()
			tc.mutate(&m)
			if tc.want == "latest" || tc.name == "minimum" || tc.name == "previousBuild" {
				m.File = fmt.Sprintf("NFM-Media-Worker-%s-b%d-darwin-arm64.dmg", m.Version, m.Build)
			}
			s := testFeed(t, func(w http.ResponseWriter, r *http.Request) { json.NewEncoder(w).Encode(m) })
			result, err := s.check(t.Context())
			status := result.Status
			if err != nil {
				status = codeOf(err)
			}
			if status != tc.want {
				t.Fatal(status, tc.want)
			}
		})
	}
}

func TestUpdatesRequireMatchingConfirmationAndContent(t *testing.T) {
	for _, body := range []string{"bad", "xxxx", "test-more", "test"} {
		t.Run(body, func(t *testing.T) {
			m := releaseSample()
			var gets atomic.Int32
			s := testFeed(t, func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/latest.json" {
					json.NewEncoder(w).Encode(m)
					return
				}
				if r.URL.Path != "/"+m.File {
					t.Error("wrong package")
				}
				gets.Add(1)
				w.(http.Flusher).Flush()
				fmt.Fprint(w, body)
			})
			dir := t.TempDir()
			found, err := s.check(t.Context())
			if err != nil || gets.Load() != 0 {
				t.Fatal("early download", err)
			}
			if _, err := s.download(t.Context(), strings.Repeat("a", 64), dir); codeOf(err) != "update_changed" || gets.Load() != 0 {
				t.Fatal("stale confirmation")
			}
			got, err := s.download(t.Context(), found.Ticket, dir)
			files, _ := os.ReadDir(dir)
			if body != "test" {
				if codeOf(err) != "update_integrity" || len(files) != 0 {
					t.Fatal(files, err)
				}
				return
			}
			data, readErr := os.ReadFile(filepath.Join(dir, m.File))
			if err != nil || readErr != nil || string(data) != "test" || got.Status != "downloaded" || len(files) != 1 {
				t.Fatal(files, err, readErr)
			}
			if _, err := s.download(t.Context(), found.Ticket, dir); codeOf(err) != "update_exists" || gets.Load() != 1 {
				t.Fatal("duplicate download")
			}
		})
	}
}

func TestConsoleUpdateSessionAndBusy(t *testing.T) {
	c := consoleFixture(t)
	callUI(t, c, "POST", "/api/updates/check", "", "", 401)
	token := loginUI(t, c, "")
	c.updates.Lock()
	defer c.updates.Unlock()
	callUI(t, c, "POST", "/api/updates/check", token, "", 409)
}
