package server

import (
	"crypto"
	"crypto/hmac"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/a01lu01/nas-file-manager-server/internal/config"
)

func TestOrdinaryShareReusesCurrentRulesAndAdminSeesApplicationShares(t *testing.T) {
	f := newFixture(t)
	cfg := f.cfg.Snapshot()
	cfg.PublicURL = "https://share.example.test/nfm-dev/"
	cfg.DataDirectory = filepath.Join(f.directory, "unified-shares")
	cfg.Principals[1].Grants = []config.Grant{{RootID: "test", Permissions: []string{"read"}}}
	cfg.Principals[0].Grants[0].Permissions = append(cfg.Principals[0].Grants[0].Permissions, config.VideoShare)
	cfg.VideoSharing = &config.VideoSharing{RootIDs: []string{"test"}}
	cfg.FileMonitoring = &config.FileMonitoring{Roots: []config.MonitorRoot{{RootID: "test", OnDemand: true}}}
	cfg.FileMonitoring.Defaults()
	const name = "fixture <private>.txt"
	if err := os.WriteFile(filepath.Join(f.root, name), []byte("test content"), 0600); err != nil {
		t.Fatal(err)
	}
	s, err := New(cfg, f.configPath)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	info, err := s.roots["test"].Stat(name)
	if err != nil {
		t.Fatal(err)
	}
	post := func(key, requestID, mode string, newLink bool) (fileShareResult, int) {
		t.Helper()
		request := fileShareInput{Root: "test", Path: name, Kind: "file", Version: info.Version, NewLink: &newLink,
			Rules: &fileShareRules{ExpiresMS: time.Now().Add(time.Hour).UnixMilli(), Mode: mode, Download: true}}
		body, _ := json.Marshal(request)
		r := httptest.NewRequest(http.MethodPost, "/nfm-dev/api/v1/files/share", strings.NewReader(string(body)))
		r.Header.Set("Authorization", "Bearer "+key)
		r.Header.Set("Idempotency-Key", requestID)
		w := httptest.NewRecorder()
		s.ServeHTTP(w, r)
		var result fileShareResult
		if err := json.Unmarshal(w.Body.Bytes(), &result); err != nil {
			t.Fatal(err)
		}
		return result, w.Code
	}
	const trials = 5
	var results [trials]fileShareResult
	var codes [trials]int
	var workers sync.WaitGroup
	for index := range results {
		workers.Go(func() {
			results[index], codes[index] = post(f.adminKey, "reader-request-"+strconv.Itoa(index), "registered", false)
		})
	}
	workers.Wait()
	first := results[0]
	if first.ID == "" {
		t.Fatal("read-only account received no link", codes)
	}
	newCount := 0
	for index, result := range results {
		if result.ID != first.ID || result.AccessMode != "registered" || result.ExpiresMS != first.ExpiresMS {
			t.Fatal("repeated ordinary requests diverged", results)
		}
		if codes[index] == 201 && !result.Reused {
			newCount++
		} else if codes[index] != 200 || !result.Reused {
			t.Fatal("invalid reuse status", codes[index], result)
		}
	}
	if newCount != 1 {
		t.Fatal("expected one created link", codes)
	}
	old, status := post(f.adminKey, "changed-form-rules", "anonymous", false)
	if status != 200 || old.AccessMode != "registered" || old.ID != first.ID {
		t.Fatal("ordinary share changed effective rules", status, old)
	}
	public, status := post(f.adminKey, "deliberate-new-link", "anonymous", true)
	if status != 201 || public.ID == old.ID {
		t.Fatal("explicit new link was not created", status, public)
	}
	card := func(link string) string {
		t.Helper()
		target, _ := url.Parse(link)
		r := httptest.NewRequest(http.MethodGet, target.Path, nil)
		r.Header.Set("Accept-Language", "zh-CN")
		w := httptest.NewRecorder()
		s.ServeHTTP(w, r)
		if w.Code != http.StatusOK {
			t.Fatal(w.Code, w.Body.String())
		}
		return w.Body.String()
	}
	if protected := card(old.URL); strings.Contains(protected, "fixture") || !strings.Contains(protected, "NAS 文件管理器 · 文件分享") {
		t.Fatal("protected card exposed a private filename")
	}
	if anonymous := card(public.URL); !strings.Contains(anonymous, "fixture &lt;private&gt;.txt") ||
		!strings.Contains(anonymous, old.URL[:strings.LastIndex(old.URL, "/s/")]+"/share-brand.png") {
		t.Fatal("anonymous card is missing escaped title or brand asset")
	}
	if foreign, ok := s.shareCardForLink(t.Context(), "https://foreign.example/nfm-dev/s/invalid", "en"); ok || foreign.Title != "" {
		t.Fatal("foreign link was accepted")
	}
	another, status := post(f.key, "own-oa-link", "registered", false)
	if status != 201 || another.ID == old.ID {
		t.Fatal("separate account reused another account's link", status, another)
	}
	if unsafe, status := post(f.key, "oa-different-rules", "anonymous", false); status != 409 || unsafe.URL != "" {
		t.Fatal("mismatched policy disclosed link", status)
	}
	r := httptest.NewRequest(http.MethodGet, "/nfm-dev/api/v1/shares", nil)
	r.Header.Set("Authorization", "Bearer "+f.adminKey)
	w := httptest.NewRecorder()
	s.ServeHTTP(w, r)
	if w.Code != 200 || !strings.Contains(w.Body.String(), another.ID) {
		t.Fatal("administrator could not see the application link", w.Code)
	}
	for _, test := range []struct {
		key  string
		code int
	}{{f.key, 403}, {f.adminKey, 200}} {
		r = httptest.NewRequest(http.MethodPost, "/nfm-dev/api/v1/shares/"+old.ID+"/revoke", strings.NewReader(`{"kind":"file"}`))
		r.Header.Set("Authorization", "Bearer "+test.key)
		w = httptest.NewRecorder()
		s.ServeHTTP(w, r)
		if w.Code != test.code {
			t.Fatal("unexpected share revoke scope", w.Code, w.Body.String())
		}
	}
	if _, ok := s.shareCardForLink(t.Context(), old.URL, "en"); ok {
		t.Fatal("revoked share still produces a card")
	}
}

func TestPlatformCardAuthentication(t *testing.T) {
	now := time.Now()
	body := []byte(`{"type":"link_shared"}`)
	request := httptest.NewRequest(http.MethodPost, "/", nil)
	stamp := strconv.FormatInt(now.Unix(), 10)
	request.Header.Set("X-Slack-Request-Timestamp", stamp)
	mac := hmac.New(sha256.New, []byte("fixture-secret"))
	mac.Write(append([]byte("v0:"+stamp+":"), body...))
	request.Header.Set("X-Slack-Signature", "v0="+hex.EncodeToString(mac.Sum(nil)))
	if !verifySlackUnfurl(request, body, "fixture-secret", now) ||
		verifySlackUnfurl(request, []byte("changed body"), "fixture-secret", now) ||
		verifySlackUnfurl(request, body, "fixture-secret", now.Add(6*time.Minute)) {
		t.Fatal("Slack signature or replay validation failed")
	}

	private, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	teams := teamCardAuth{app: "this-app", loaded: now, keys: map[string]*rsa.PublicKey{"fixture-key": &private.PublicKey}}
	mint := func(audience, endpoint string, expires int64) string {
		t.Helper()
		encode := base64.RawURLEncoding.EncodeToString
		claims, _ := json.Marshal(map[string]any{"iss": botIssuer, "aud": audience,
			"serviceurl": endpoint, "nbf": now.Unix() - 300, "exp": expires})
		content := encode([]byte(`{"alg":"RS256","kid":"fixture-key"}`)) + "." + encode(claims)
		digest := sha256.Sum256([]byte(content))
		signature, err := rsa.SignPKCS1v15(rand.Reader, private, crypto.SHA256, digest[:])
		if err != nil {
			t.Fatal(err)
		}
		return "Bearer " + content + "." + encode(signature)
	}
	const endpoint = "https://team.example.test/"
	if !teams.valid(t.Context(), mint("this-app", endpoint, now.Add(time.Hour).Unix()), endpoint, now) ||
		teams.valid(t.Context(), mint("other-app", endpoint, now.Add(time.Hour).Unix()), endpoint, now) ||
		teams.valid(t.Context(), mint("this-app", "https://other.example.test/", now.Add(time.Hour).Unix()), endpoint, now) {
		t.Fatal("Teams issuer/audience or service binding failed")
	}
}
