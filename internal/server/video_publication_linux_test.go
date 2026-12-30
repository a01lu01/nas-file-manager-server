//go:build linux

package server

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/a01lu01/nas-file-manager-server/internal/config"
	"github.com/a01lu01/nas-file-manager-server/internal/store"
)

func TestVerifiedEncodingShareKeepsLinkAfterSourceRemoval(t *testing.T) {
	f := newFixture(t)
	f.http.Close()
	if err := f.app.Close(); err != nil {
		t.Fatal(err)
	}
	cfg := f.cfg.Snapshot()
	cfg.PublicURL = "https://share.example.test/nfm-dev/"
	cfg.Principals[1].Grants = []config.Grant{{RootID: "test", Permissions: []string{"list", "read", config.VideoManage, config.VideoShare}}}
	cfg.Principals[2].Grants = nil
	cfg.FileMonitoring = &config.FileMonitoring{Roots: []config.MonitorRoot{{RootID: "test", Path: f.root}}, QuietSeconds: 1}
	cfg.FileMonitoring.Defaults()
	cfg.VideoSharing = &config.VideoSharing{RootIDs: []string{"test"}}
	cfg.MediaVerification = &config.MediaVerification{
		Workers:       []config.MediaVerificationWorker{{PrincipalID: "worker", RootIDs: []string{"test"}}},
		OutputStorage: &config.MediaOutputStorage{CapacityBytes: 128 << 20, ReserveBytes: 1 << 20},
	}
	app, err := New(cfg, "")
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	f.app = app
	f.http = httptest.NewServer(app)
	defer f.http.Close()

	request := func(method, route, key string, body any, want int, headers map[string]string) ([]byte, http.Header) {
		t.Helper()
		var text string
		switch b := body.(type) {
		case nil:
		case []byte:
			text = string(b)
		default:
			payload, err := json.Marshal(b)
			if err != nil {
				t.Fatal(err)
			}
			text = string(payload)
		}
		status, result, fields := f.request(method, "/nfm-dev"+route, key, text, headers)
		if status != want {
			t.Fatalf("%s %s got %d, want %d: %s", method, route, status, want, result)
		}
		return result, fields
	}
	read := func(route, key string, target any) {
		t.Helper()
		body, _ := request("GET", route, key, nil, 200, nil)
		if err := json.Unmarshal(body, target); err != nil {
			t.Fatal(err, string(body))
		}
	}
	wait := func(ready func() bool) {
		t.Helper()
		for end := time.Now().Add(12 * time.Second); time.Now().Before(end); time.Sleep(50 * time.Millisecond) {
			if ready() {
				return
			}
		}
		t.Fatal("fixture monitor timed out")
	}
	wait(func() bool { state, _ := app.monitor.Status("test"); return state.State == "watching" })
	clip := func(size int, fill byte) []byte {
		b := bytes.Repeat([]byte{fill}, size)
		binary.BigEndian.PutUint32(b, 20)
		copy(b[4:], "ftypmp42\x00\x00\x00\x00mp42")
		return b
	}
	src, out := clip(128, 'o'), clip(64, 'n')
	original := filepath.Join(f.root, "scope-original.mp4")
	if err := os.WriteFile(original, src, 0600); err != nil {
		t.Fatal(err)
	}
	var source candidateView
	wait(func() bool {
		var page struct{ Candidates []candidateView }
		read("/api/v1/file-monitoring/candidates?root=test", f.key, &page)
		for _, item := range page.Candidates {
			if item.Path == "scope-original.mp4" && item.InspectionReady {
				source = item
				return true
			}
		}
		return false
	})
	object := map[string]any{"root_id": "test", "version": source.Version}
	request("POST", "/api/v1/file-monitoring/candidates/"+source.ID+"/inspect", f.key, object, 200, nil)
	object["candidate_id"] = source.ID
	payload, _ := request("POST", "/api/v1/videos", f.key, object, 201, nil)
	var registered struct {
		ID string `json:"video_id"`
	}
	if err := json.Unmarshal(payload, &registered); err != nil || registered.ID == "" {
		t.Fatal(registered, err)
	}
	base := "/api/v1/videos/" + registered.ID
	status := func() publicationView {
		t.Helper()
		var value publicationView
		read(base+"/publication?root=test", f.adminKey, &value)
		return value
	}
	initial := status()
	publish := func(target, check, key string, revision int64, want int) {
		t.Helper()
		request("POST", base+"/publication", key,
			map[string]any{"root_id": "test", "mapping_revision": revision, "target": target, "check_id": check}, want, nil)
	}
	publish("original", "", f.key, initial.MappingRevision, 403)
	publish("original", "", f.adminKey, initial.MappingRevision, 200)
	published := status()
	if published.Published != "original" || published.MappingRevision != initial.MappingRevision+1 {
		t.Fatal(published)
	}
	shareInput := map[string]any{"root_id": "test", "mapping_revision": published.MappingRevision}
	request("POST", base+"/share", f.key, shareInput, 403, nil)
	payload, _ = request("POST", base+"/share", f.adminKey, shareInput, 201, nil)
	var shared videoShareView
	if err := json.Unmarshal(payload, &shared); err != nil {
		t.Fatal(err)
	}
	link, err := url.Parse(shared.URL)
	if err != nil || link.Host != "share.example.test" || link.Scheme != "https" {
		t.Fatal(shared, err)
	}
	const prefix = "/nfm-dev"
	route := link.Path[len(prefix):]
	srcPattern := regexp.MustCompile(`<video[^>]+ src="([^"]+)"`)
	openShare := func(route string) string {
		t.Helper()
		body, fields := request("GET", route, "", nil, 200, map[string]string{"Accept-Language": "zh-HK"})
		match := srcPattern.FindSubmatch(body)
		if len(match) != 2 || !bytes.Contains(body, []byte(`lang="zh-HK"`)) ||
			bytes.Contains(body, []byte(original)) || fields.Get("Cache-Control") != "no-store" {
			t.Fatal(string(body), fields)
		}
		return string(match[1][len(prefix):])
	}
	open := func() string { return openShare(route) }
	byteRange := func(route string, source []byte, header string, start, end int) string {
		t.Helper()
		data, fields := request("GET", route, "", nil, 206, map[string]string{"Range": header})
		if !bytes.Equal(data, source[start:end]) ||
			fields.Get("Content-Range") != fmt.Sprintf("bytes %d-%d/%d", start, end-1, len(source)) ||
			fields.Get("Content-Type") != "video/mp4" || fields.Get("ETag") == "" {
			t.Fatal(string(data), fields)
		}
		return fields.Get("ETag")
	}
	old := open()
	oldETag := byteRange(old, src, "bytes=18-30", 18, 31)

	profile := store.MediaEncodingProfile{Name: "publication-test", Revision: fmt.Sprintf("%x", sha256.Sum256([]byte("test")))}
	payload, _ = request("POST", base+"/encoding/checks", f.adminKey, map[string]any{
		"root_id": "test", "mapping_revision": published.MappingRevision, "profile": profile,
	}, 201, map[string]string{"Idempotency-Key": "publication-encoding"})
	var check mediaCheckView
	if err := json.Unmarshal(payload, &check); err != nil {
		t.Fatal(err)
	}
	publish("encoded", check.ID, f.adminKey, published.MappingRevision, 409)
	payload, _ = request("POST", "/api/v1/media-checks/claim", f.workerKey, map[string]any{"profiles": []store.MediaEncodingProfile{profile}}, 200, nil)
	var lease checkedRouteLease
	if err := json.Unmarshal(payload, &lease); err != nil || lease.Check.ID != check.ID {
		t.Fatal(lease, err)
	}
	// A second owner can create and reuse a link while the encoding lease is active.
	owners := cfg.Snapshot()
	owners.Principals[0].Grants[0].Permissions = []string{"list", "read", config.VideoShare}
	app.setCredentials(owners.Principals)
	createOther := func(want int) videoShareView {
		t.Helper()
		data, _ := request("POST", base+"/share", f.key, shareInput, want, nil)
		var view videoShareView
		if err := json.Unmarshal(data, &view); err != nil || view.ID == "" || view.URL == "" {
			t.Fatal("missing second owner's share", err)
		}
		return view
	}
	other := createOther(201)
	if other.ID == shared.ID || other.URL == shared.URL || createOther(200) != other {
		t.Fatal("second owner's link was not independent and reusable")
	}
	otherLink, err := url.Parse(other.URL)
	if err != nil || !strings.HasPrefix(otherLink.Path, prefix+"/s/") {
		t.Fatal("invalid second share URL", err)
	}
	otherRoute := strings.TrimPrefix(otherLink.Path, prefix)
	otherOld := openShare(otherRoute)
	byteRange(otherOld, src, "bytes=18-30", 18, 31)

	sum := func(b []byte) string { return fmt.Sprintf("%x", sha256.Sum256(b)) }
	headers := map[string]string{"X-NFM-Media-Attempt": lease.AttemptID}
	output := "/api/v1/media-checks/" + check.ID + "/output"
	request("POST", output, f.workerKey, map[string]any{"size_bytes": len(out), "sha256": sum(out)}, 201, headers)
	payload, _ = request("PUT", output+"/content?offset=0", f.workerKey, out, 200, headers)
	var sealed store.MediaOutput
	if err := json.Unmarshal(payload, &sealed); err != nil || sealed.State != "ready" {
		t.Fatal(sealed, err)
	}
	readback, _ := request("GET", output+"/content", f.workerKey, nil, 206,
		map[string]string{"X-NFM-Media-Attempt": lease.AttemptID, "If-Match": `"` + sealed.Version + `"`,
			"Range": fmt.Sprintf("bytes=0-%d", len(out)-1)})
	if !bytes.Equal(readback, out) {
		t.Fatal("incorrect readback")
	}
	evidence := func(data []byte, version string) store.MediaInputEvidence {
		return store.MediaInputEvidence{Version: version, SizeBytes: int64(len(data)), TransferSHA: sum(data), DiskSHA: sum(data),
			VideoTracks: 1, AudioTracks: 1, DurationMS: 1000, DecodedMS: 1000, VideoFrames: 30}
	}
	request("POST", "/api/v1/media-checks/"+check.ID+"/report", f.workerKey, map[string]any{
		"attempt_id": lease.AttemptID, "report": store.MediaReport{SchemaVersion: 1, ToolVersion: "fixture",
			Source: evidence(src, lease.Source.Version), Candidate: evidence(readback, sealed.Version)},
	}, 200, nil)
	if ready := status(); ready.EncodingCheckID != check.ID || ready.Share == nil || ready.Share.URL != shared.URL {
		t.Fatal(ready)
	}
	publish("encoded", check.ID, f.adminKey, initial.MappingRevision, 409)
	selection := fileShareInput{Root: "test", Kind: "video", Path: "scope-original.mp4", Version: source.Version,
		VideoID: registered.ID, Revision: published.MappingRevision, CheckID: check.ID}
	payload, _ = request("POST", "/api/v1/files/share", f.adminKey, selection, 201, nil)
	var encoded fileShareResult
	if err := json.Unmarshal(payload, &encoded); err != nil || encoded.URL != shared.URL {
		t.Fatal(encoded, err)
	}
	request("POST", "/api/v1/files/share", f.adminKey, selection, 200, nil)
	fresh := open()
	if fresh == old {
		t.Fatal("publication switch must issue a fresh playback URL")
	}
	request("GET", old, "", nil, 412, map[string]string{"Range": "bytes=-12"})
	request("GET", otherOld, "", nil, 412, map[string]string{"Range": "bytes=-12"})
	otherFresh := openShare(otherRoute)
	byteRange(otherFresh, out, "bytes=21-25", 21, 26)
	newETag := byteRange(fresh, out, "bytes=22-", 22, len(out))
	if newETag == oldETag {
		t.Fatal("published versions share an ETag")
	}
	_, head := request("HEAD", fresh, "", nil, 200, nil)
	if head.Get("Content-Length") != strconv.Itoa(len(out)) {
		t.Fatal(head)
	}
	request("GET", fresh, "", nil, 412, map[string]string{"If-Match": oldETag})
	request("GET", fresh, "", nil, 416, map[string]string{"Range": "bytes=0-1,4-5"})
	request("GET", fresh+"bad", "", nil, 404, nil)
	request("GET", route+"bad", "", nil, 404, nil)

	swapped := status()
	if swapped.Share == nil || swapped.Share.URL != shared.URL || swapped.Published != "encoded" {
		t.Fatal(swapped)
	}
	onDisk, err := os.ReadFile(original)
	if err != nil || !bytes.Equal(onDisk, src) {
		t.Fatal("publication changed original bytes", err)
	}
	video, err := app.store.GetVideo(t.Context(), "test", registered.ID)
	if err != nil {
		t.Fatal(err)
	}
	// An administrator's link follows read permission, independent of video management.
	reader := owners.Snapshot()
	reader.Principals[1].Grants[0].Permissions = []string{"read"}
	app.setCredentials(reader.Principals)
	byteRange(fresh, out, "bytes=21-25", 21, 26)
	revoked := owners.Snapshot()
	revoked.Principals[1].Grants[0].Permissions = []string{"list"}
	app.setCredentials(revoked.Principals)
	request("GET", fresh, "", nil, 404, nil)
	byteRange(openShare(otherRoute), out, "bytes=21-25", 21, 26)
	app.setCredentials(owners.Principals)
	byteRange(fresh, out, "bytes=18-30", 18, 31)
	// Application keys still need the explicit sharing grant, even with read access.
	app.setCredentials(cfg.Principals)
	request("GET", otherRoute, "", nil, 404, nil)
	request("GET", otherFresh, "", nil, 404, nil)
	app.setCredentials(owners.Principals)
	byteRange(otherFresh, out, "bytes=21-25", 21, 26)
	if err := os.Rename(original, filepath.Join(t.TempDir(), "original.mp4")); err != nil {
		t.Fatal(err)
	}
	if _, err := app.store.MarkVideoState(t.Context(), video, "missing", "source_missing"); err != nil {
		t.Fatal(err)
	}
	byteRange(open(), out, "bytes=21-25", 21, 26)
	byteRange(fresh, out, "bytes=21-25", 21, 26)
	// This fixture publishes a private output without placing a new file in the share.
	// Only the publishing actor has a private-output grant after source removal.
	request("GET", otherRoute, "", nil, 404, nil)
	request("GET", otherFresh, "", nil, 404, nil)
	request("POST", base+"/share/revoke", f.adminKey, map[string]string{"root_id": "test", "share_id": shared.ID}, 200, nil)
	request("GET", route, "", nil, 404, nil)
	request("GET", fresh, "", nil, 404, nil)
}
