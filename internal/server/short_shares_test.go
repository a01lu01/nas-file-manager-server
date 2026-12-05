package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/a01lu01/nas-file-manager-server/internal/config"
)

func TestShortShareRetainsRulesAcrossRetryAndOldLink(t *testing.T) {
	f := newFixture(t)
	c := f.cfg.Snapshot()
	c.DataDirectory = filepath.Join(f.directory, "short-share-db")
	c.PublicURL = "https://nas.example.test/nfm-dev/"
	c.Principals[1].Grants = []config.Grant{{RootID: "test", Permissions: []string{"list", "read", config.VideoShare}}}
	c.FileMonitoring = &config.FileMonitoring{Roots: []config.MonitorRoot{{RootID: "test", OnDemand: true}}}
	c.FileMonitoring.Defaults()
	c.VideoSharing = &config.VideoSharing{RootIDs: []string{"test"}}
	if err := os.WriteFile(filepath.Join(f.root, "cover.png"), []byte("share fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	app, err := New(c, f.configPath)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { app.Close() })

	call := func(method, endpoint, body, key, requestKey string, cookie *http.Cookie, status int) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(method, c.PublicURL+strings.TrimPrefix(endpoint, "/"), strings.NewReader(body))
		if key != "" {
			r.Header.Set("Authorization", "Bearer "+key)
		}
		if requestKey != "" {
			r.Header.Set("Idempotency-Key", requestKey)
		}
		if strings.HasSuffix(endpoint, "/access") {
			r.Header.Set("Origin", "https://nas.example.test")
			r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		}
		if cookie != nil {
			r.AddCookie(cookie)
		}
		w := httptest.NewRecorder()
		app.ServeHTTP(w, r)
		if w.Code != status {
			t.Fatalf("%s %s: status=%d want=%d (%s)", method, endpoint, w.Code, status, w.Body)
		}
		return w
	}
	var file struct{ Version string }
	err = json.Unmarshal(call("GET", "/api/v1/files/stat?root=test&path=cover.png", "", f.adminKey, "", nil, 200).Body.Bytes(), &file)
	if err != nil || file.Version == "" {
		t.Fatal(file, err)
	}
	const endpoint = "/api/v1/files/share"
	input := fileShareInput{Root: "test", Kind: "image", Path: "cover.png", Version: file.Version,
		Rules: &fileShareRules{ExpiresMS: time.Now().Add(time.Hour).UnixMilli(), Mode: "registered", Passcode: "fixture-code", Download: true}}
	create := func(input fileShareInput, requestKey string, status int) *httptest.ResponseRecorder {
		t.Helper()
		body, err := json.Marshal(input)
		if err != nil {
			t.Fatal(err)
		}
		return call("POST", endpoint, string(body), f.adminKey, requestKey, nil, status)
	}
	const key = "share-retry-key"
	var link, retry fileShareResult
	created := create(input, key, 201)
	if strings.Contains(created.Body.String(), input.Rules.Passcode) || json.Unmarshal(created.Body.Bytes(), &link) != nil {
		t.Fatal(created.Body.String())
	}
	if err := json.Unmarshal(create(input, key, 200).Body.Bytes(), &retry); err != nil || retry.ID != link.ID || retry.URL != link.URL {
		t.Fatal(retry, err)
	}
	if len(path.Base(link.URL)) != 22 || link.ExpiresMS != input.Rules.ExpiresMS || !link.PasscodeRequired || !link.AllowDownload || link.AccessMode != "registered" {
		t.Fatal(link)
	}
	withoutDownload := input
	rules := *input.Rules
	rules.Download = false
	withoutDownload.Rules = &rules
	response := create(withoutDownload, key, 409)
	if !strings.Contains(response.Body.String(), "idempotency_conflict") {
		t.Fatal(response.Body.String())
	}
	short := path.Base(link.URL)
	old := app.signVideoToken("image-share", link.ID)
	for _, token := range []string{short, old} {
		login := call("GET", "/s/"+token, "", "", "", nil, 200)
		if !strings.Contains(login.Body.String(), "name=\"code\"") || strings.Contains(login.Body.String(), "cover.png") {
			t.Fatal(login.Body.String())
		}
		call("GET", "/image-content/"+token, "", "", "", nil, 403)
	}
	call("POST", "/s/"+short+"/access", "name=Viewer&code=wrong", "", "", nil, 403)
	form := url.Values{"name": {"Viewer"}, "code": {input.Rules.Passcode}}.Encode()
	login := call("POST", "/s/"+short+"/access", form, "", "", nil, 303)
	cookies := login.Result().Cookies()
	if len(cookies) != 1 {
		t.Fatal(cookies)
	}
	for _, token := range []string{short, old} {
		media := call("GET", "/image-content/"+token+"?download=1", "", "", "", cookies[0], 200)
		if !strings.HasPrefix(media.Header().Get("Content-Disposition"), "attachment;") || media.Body.String() != "share fixture" {
			t.Fatal(media.Header(), media.Body.String())
		}
	}
	rules.Mode, rules.Passcode = "anonymous", ""
	var blocked fileShareResult
	if response := create(withoutDownload, "second-share-key", 201); json.Unmarshal(response.Body.Bytes(), &blocked) != nil || blocked.ID == link.ID {
		t.Fatal(response.Body.String())
	}
	call("GET", "/image-content/"+path.Base(blocked.URL), "", "", "", nil, 200)
	call("GET", "/image-content/"+path.Base(blocked.URL)+"?download=1", "", "", "", nil, 404)
	rules.ExpiresMS = time.Now().Add(-time.Minute).UnixMilli()
	create(withoutDownload, "expired-share-key", 400)
	revoke, _ := json.Marshal(map[string]string{"root_id": "test", "share_id": link.ID})
	call("POST", "/api/v1/image-shares/revoke", string(revoke), f.adminKey, "", nil, 200)
	for _, token := range []string{short, old} {
		call("GET", "/s/"+token, "", "", "", cookies[0], 404)
	}
}
