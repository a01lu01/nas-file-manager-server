//go:build linux

package server

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/a01lu01/nas-file-manager-server/internal/config"
)

type checkedRouteLease struct {
	Check     mediaCheckView `json:"check"`
	AttemptID string         `json:"attempt_id"`
	Source    mediaInputView `json:"source"`
	Candidate mediaInputView `json:"candidate"`
}

func exerciseMediaCheckRoutes(t *testing.T, fixture *fixture, videoID string, revision int64, replacementID string, sourceBytes, outputBytes []byte) func() {
	t.Helper()
	otherKey := "nfm.second." + strings.Repeat("d", 43)
	cfg := fixture.cfg.Snapshot()
	cfg.Principals[1].Grants = []config.Grant{{RootID: "test", Permissions: []string{"read", "list", config.VideoManage}}}
	cfg.Principals[2].Grants = nil
	cfg.Principals = append(cfg.Principals, config.Principal{ID: "second", Kind: "worker", Enabled: true, KeySHA256: config.KeyHash(otherKey)})
	fixture.app.setCredentials(cfg.Principals)
	fixture.app.config.MediaVerification = &config.MediaVerification{Workers: []config.MediaVerificationWorker{
		{PrincipalID: "worker", RootIDs: []string{"test"}}, {PrincipalID: "second", RootIDs: []string{"test"}},
	}}
	fixture.app.mediaReaders = make(chan struct{}, 1)
	base := "/api/v1/media-checks"
	manager := "/api/v1/videos/" + videoID + "/replacement/checks"
	body := fmt.Sprintf(`{"root_id":"test","replacement_id":"%s","mapping_revision":%d}`, replacementID, revision)
	request := func(method, route, key, body string, expected int, headers map[string]string) []byte {
		t.Helper()
		status, result, _ := fixture.request(method, route, key, body, headers)
		if status != expected {
			t.Fatalf("%s %s: got %d %s, want %d", method, route, status, result, expected)
		}
		return result
	}
	assertCode := func(body []byte, code string) {
		t.Helper()
		if !bytes.Contains(body, []byte(`"code":"`+code+`"`)) {
			t.Fatal(string(body))
		}
	}
	caps := request("GET", "/api/v1/capabilities", fixture.workerKey, "", 200, nil)
	if !bytes.Contains(caps, []byte("media.verification.worker")) || bytes.Contains(caps, []byte("files.range")) {
		t.Fatal(string(caps))
	}
	request("POST", manager, fixture.key, body, 403, map[string]string{"Idempotency-Key": "ordinary-request"})
	request("POST", base+"/claim", fixture.adminKey, "{}", 403, nil)
	request("POST", base+"/claim", fixture.workerKey, "{}", 204, nil)
	headers := map[string]string{"Idempotency-Key": "first-check"}
	created := request("POST", manager, fixture.adminKey, body, 201, headers)
	if repeated := request("POST", manager, fixture.adminKey, body, 200, headers); !bytes.Equal(created, repeated) {
		t.Fatal("same send intent created a second check")
	}
	assertCode(request("POST", manager, fixture.adminKey, body, 409, map[string]string{"Idempotency-Key": "duplicate-check"}), "media_check_active")
	claim := func() checkedRouteLease {
		var lease checkedRouteLease
		payload := request("POST", base+"/claim", fixture.workerKey, "{}", 200, nil)
		for _, private := range []string{"owner", "root_id", "read_identity", "path", ".mov", ".MP4"} {
			if bytes.Contains(payload, []byte(private)) {
				t.Fatalf("claim disclosed %s", private)
			}
		}
		if err := json.Unmarshal(payload, &lease); err != nil || lease.AttemptID == "" || lease.Check.State != "leased" {
			t.Fatal(lease, err)
		}
		return lease
	}
	lease := claim()
	request("POST", base+"/claim", fixture.workerKey, "{}", 204, nil)
	request("GET", "/api/v1/files?root=test", fixture.workerKey, "", 403, nil)
	for _, item := range []struct {
		name string
		view mediaInputView
		data []byte
	}{{"source", lease.Source, sourceBytes}, {"candidate", lease.Candidate, outputBytes}} {
		route := base + "/" + lease.Check.ID + "/inputs/" + item.name
		if item.view.Bytes != int64(len(item.data)) || item.view.Version == "" {
			t.Fatal(item.view)
		}
		auth := map[string]string{"X-NFM-Media-Attempt": lease.AttemptID, "If-Match": "\"" + item.view.Version + "\"", "Range": "bytes=4-7"}
		got, content, metadata := fixture.request("GET", route, fixture.workerKey, "", auth)
		if got != 206 || !bytes.Equal(content, item.data[4:8]) || metadata.Get("Content-Range") != fmt.Sprintf("bytes 4-7/%d", len(item.data)) {
			t.Fatal(got, string(content), metadata)
		}
		assertCode(request("GET", route, otherKey, "", 409, auth), "media_check_lease_lost")
		auth["Range"] = "bytes=0-"
		assertCode(request("GET", route, fixture.workerKey, "", 416, auth), "media_check_invalid_range")
		auth["Range"], auth["If-Match"] = "bytes=4-7", "\"other-version\""
		assertCode(request("GET", route, fixture.workerKey, "", 412, auth), "precondition_failed")
	}
	renew := func(lease checkedRouteLease, status int) []byte {
		return request("POST", base+"/"+lease.Check.ID+"/renew", fixture.workerKey, fmt.Sprintf(`{"attempt_id":"%s"}`, lease.AttemptID), status, nil)
	}
	renew(lease, 200)
	inputRoute := func(lease checkedRouteLease) string { return base + "/" + lease.Check.ID + "/inputs/source" }
	inputHeaders := func(lease checkedRouteLease) map[string]string {
		return map[string]string{"X-NFM-Media-Attempt": lease.AttemptID, "If-Match": "\"" + lease.Source.Version + "\"", "Range": "bytes=0-3"}
	}
	revoked := cfg.Snapshot()
	revoked.Principals[2].Enabled = false
	fixture.app.setCredentials(revoked.Principals)
	request("GET", inputRoute(lease), fixture.workerKey, "", 401, inputHeaders(lease))
	fixture.app.setCredentials(cfg.Principals)
	request("GET", inputRoute(lease)+"?path=another-file", fixture.workerKey, "", 400, inputHeaders(lease))
	stopped := request("POST", manager+"/"+lease.Check.ID+"/cancel", fixture.adminKey, `{"root_id":"test"}`, 200, nil)
	if !bytes.Contains(stopped, []byte(`"state":"cancelled"`)) {
		t.Fatal(string(stopped))
	}
	assertCode(renew(lease, 409), "media_check_lease_lost")
	assertCode(request("GET", inputRoute(lease), fixture.workerKey, "", 409, inputHeaders(lease)), "media_check_lease_lost")
	reportPath := base + "/" + lease.Check.ID + "/report"
	reportBody := fmt.Sprintf(`{"attempt_id":%q,"report":{}}`, lease.AttemptID)
	request(http.MethodPost, reportPath, fixture.adminKey, reportBody, 403, nil)
	assertCode(request(http.MethodPost, reportPath, fixture.workerKey, reportBody, 409, nil), "media_check_lease_lost")
	request("POST", manager, fixture.adminKey, body, 201, map[string]string{"Idempotency-Key": "next-check"})
	next := claim()
	return func() {
		assertCode(renew(next, 409), "media_check_lease_lost")
		assertCode(request("GET", inputRoute(next), fixture.workerKey, "", 409, inputHeaders(next)), "media_check_lease_lost")
		view := request("GET", manager+"?root=test", fixture.adminKey, "", 200, nil)
		if !bytes.Contains(view, []byte(`"state":"invalidated"`)) {
			t.Fatal(string(view))
		}
	}
}
