package server

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/a01lu01/nas-file-manager-server/internal/config"
	"github.com/a01lu01/nas-file-manager-server/internal/store"
)

func eventPolicy(maximum int) config.UploadEvents {
	return config.UploadEvents{RootIDs: []string{"test"}, MaxRecords: maximum, RetentionDays: 7}
}

func uploadEventPage(t *testing.T, f *fixture, after string) store.UploadEventPage {
	t.Helper()
	status, body, _ := f.request("GET", "/api/v1/upload-events?root=test&after="+after, f.key, "", nil)
	if status != 200 {
		t.Fatal(status, string(body))
	}
	var page store.UploadEventPage
	if err := json.Unmarshal(body, &page); err != nil {
		t.Fatal(err)
	}
	return page
}

func TestHTTPUploadEventsFollowConfirmedPublication(t *testing.T) {
	f := newFixture(t, eventPolicy(10))
	u := f.register("中文 文件.mp4", 3, "upload-event-once")
	endpoint := "/api/v1/uploads/" + u.ID
	if page := uploadEventPage(t, f, "0"); len(page.Events) != 0 {
		t.Fatal("event before data", page)
	}
	status, body, _ := f.request("PUT", endpoint+"/content?offset=0", f.key, "abc", nil)
	if status != 200 {
		t.Fatal(status, string(body))
	}
	if page := uploadEventPage(t, f, "0"); len(page.Events) != 0 {
		t.Fatal("event before publication", page)
	}
	for range 2 {
		status, body, _ = f.request("POST", endpoint+"/complete", f.key, "{}", nil)
		if status != 200 {
			t.Fatal(status, string(body))
		}
	}
	page := uploadEventPage(t, f, "0")
	if len(page.Events) != 1 || page.Events[0].SourceID != u.ID || page.Events[0].Version == "" || page.Events[0].SizeBytes != 3 || page.Events[0].Path != "中文 文件.mp4" {
		t.Fatal(page)
	}
	status, body, _ = f.request("GET", "/api/v1/capabilities", f.key, "", nil)
	if status != 200 || !strings.Contains(string(body), "events.uploads") {
		t.Fatal(status, string(body))
	}
	for _, value := range []struct {
		path, key string
		status    int
	}{
		{"upload-events?root=test", f.workerKey, 403},
		{"upload-events?root=unknown", f.key, 403},
		{"upload-events?root=test&limit=201", f.key, 400},
		{"upload-events?root=test&after=-1", f.key, 400},
		{"upload-events?root=test&after=999999", f.key, 410},
	} {
		status, body, _ = f.request("GET", "/api/v1/"+value.path, value.key, "", nil)
		if status != value.status {
			t.Fatal(value.path, status, string(body))
		}
	}
	f.cfg.Principals[1].Grants = []config.Grant{{RootID: "test", Permissions: []string{"read"}}}
	f.app.setCredentials(f.cfg.Principals)
	status, body, _ = f.request("GET", "/api/v1/upload-events?root=test", f.adminKey, "", nil)
	if status != 200 || strings.Contains(string(body), u.ID) {
		t.Fatal("cross-owner disclosure", status, string(body))
	}
}

func TestCancelledAndDisabledUploadsHaveNoCompletionEvents(t *testing.T) {
	f := newFixture(t, eventPolicy(10))
	u := f.register("cancel.mp4", 3, "upload-event-cancel")
	status, body, _ := f.request("POST", "/api/v1/uploads/"+u.ID+"/cancel", f.key, "{}", nil)
	if status != 200 {
		t.Fatal(status, string(body))
	}
	if page := uploadEventPage(t, f, "0"); len(page.Events) != 0 {
		t.Fatal(page)
	}
	plain := newFixture(t)
	status, body, _ = plain.request("GET", "/api/v1/upload-events?root=test", plain.key, "", nil)
	if status != 422 || !strings.Contains(string(body), "capability_unavailable") {
		t.Fatal(status, string(body))
	}
}

func TestProtocolEventAppearsAfterACLAndCompletion(t *testing.T) {
	f, local, remote, driver, u := protocolFixture(t, eventPolicy(10))
	writeProtocolData(t, local, u, "abc")
	driver.failRestore = 2
	if err := f.app.commitProtocol(context.Background(), &u, local, remote, func() bool { return true }); err == nil {
		t.Fatal("failed ACL was accepted")
	}
	if page := uploadEventPage(t, f, "0"); len(page.Events) != 0 {
		t.Fatal("published an unverified ACL", page)
	}
	driver.failRestore = 0
	if err := f.app.commitProtocol(context.Background(), &u, local, remote, func() bool { return true }); err != nil {
		t.Fatal(err)
	}
	page := uploadEventPage(t, f, "0")
	if len(page.Events) != 1 || page.Events[0].SourceKind != "protocol_upload" || page.Events[0].TransportHint != "smb" || page.Events[0].Version == "" {
		t.Fatal(page)
	}
}
