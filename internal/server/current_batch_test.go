package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"image"
	"image/color"
	"image/png"
	"net/http/httptest"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/a01lu01/nas-file-manager-server/internal/config"
	"github.com/a01lu01/nas-file-manager-server/internal/files"
	"github.com/a01lu01/nas-file-manager-server/internal/store"
)

func TestOfficeShareReusesVersionAuthorizationAndRevocation(t *testing.T) {
	f, s, call := shareBatchFixture(t)
	name := "lesson.docx"
	document := []byte("docx share fixture")
	if err := os.WriteFile(filepath.Join(f.root, name), document, 0600); err != nil {
		t.Fatal(err)
	}
	info, err := s.roots["test"].Stat(name)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := json.Marshal(fileShareInput{Root: "test", Path: name, Kind: "office", Version: info.Version})
	var link fileShareResult
	output := call("POST", "/api/v1/files/share", f.adminKey, string(body), 201)
	if json.Unmarshal(output.Body.Bytes(), &link) != nil || link.Kind != "office" {
		t.Fatal(output.Body.String())
	}
	token := path.Base(link.URL)
	front := call("GET", "/s/"+token, "", "", 200)
	if !strings.Contains(front.Body.String(), "/nfm-dev/office-preview.html#") ||
		!strings.Contains(front.Header().Get("Content-Security-Policy"), "frame-src 'self'") {
		t.Fatal(front.Header(), front.Body.String())
	}
	content := call("GET", "/image-content/"+token, "", "", 200)
	if !bytes.Equal(content.Body.Bytes(), document) || content.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Fatal(content.Header(), content.Body.String())
	}
	call("GET", "/image-content/"+token+"?download=1", "", "", 404)
	list := call("GET", "/api/v1/shares?kind=office", f.adminKey, "", 200)
	if !strings.Contains(list.Body.String(), name) {
		t.Fatal(list.Body.String())
	}
	call("POST", "/api/v1/image-shares/revoke", f.adminKey, `{"root_id":"test","share_id":"`+link.ID+`"}`, 200)
	call("GET", "/image-content/"+token, "", "", 404)
}

func shareBatchFixture(t *testing.T) (*fixture, *Server, func(string, string, string, string, int) *httptest.ResponseRecorder) {
	t.Helper()
	f := newFixture(t)
	c := f.cfg.Snapshot()
	c.DataDirectory = filepath.Join(f.directory, "share-batch-database")
	c.PublicURL = "https://nas.example.test/nfm-dev/"
	c.Principals[1].Grants = []config.Grant{{RootID: "test", Permissions: []string{"list", "read", config.VideoShare}}}
	c.FileMonitoring = &config.FileMonitoring{Roots: []config.MonitorRoot{{RootID: "test", OnDemand: true}}}
	c.FileMonitoring.Defaults()
	c.VideoSharing = &config.VideoSharing{RootIDs: []string{"test"}}
	s, err := New(c, f.configPath)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	call := func(method, endpoint, key, body string, status int) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(method, c.PublicURL+strings.TrimPrefix(endpoint, "/"), strings.NewReader(body))
		r.Header.Set("Origin", "https://nas.example.test")
		if key != "" {
			r.Header.Set("Authorization", "Bearer "+key)
		}
		w := httptest.NewRecorder()
		s.ServeHTTP(w, r)
		if w.Code != status {
			t.Fatalf("%s %s: status=%d want=%d (%s)", method, endpoint, w.Code, status, w.Body)
		}
		return w
	}
	return f, s, call
}

func TestWatchingProgressDeduplicatesAndRespectsShareOwner(t *testing.T) {
	f, s, call := shareBatchFixture(t)
	if err := os.Mkdir(filepath.Join(f.root, "lessons"), 0700); err != nil {
		t.Fatal(err)
	}
	var link fileShareResult
	output := call("POST", "/api/v1/files/share", f.adminKey, `{"root_id":"test","path":"lessons","kind":"folder"}`, 201)
	if err := json.Unmarshal(output.Body.Bytes(), &link); err != nil {
		t.Fatal(err, output.Body)
	}
	token := path.Base(link.URL)
	req := httptest.NewRequest("GET", link.URL, nil)
	href := s.watchingEndpoint(req, token, link.ID, "asset", "version", "First lesson", time.Now().Add(time.Hour).UnixMilli())
	parsed, err := url.Parse(href)
	if err != nil || parsed.Query().Get("watch") == "" {
		t.Fatal(err, href)
	}
	endpoint := "/s/" + token + "/progress?" + parsed.RawQuery
	call("POST", endpoint, "", `{"sequence":1,"duration_ms":3000,"active_ms":700,"intervals":[{"from_ms":0,"to_ms":700}]}`, 204)
	call("POST", endpoint, "", `{"sequence":1,"duration_ms":3000,"active_ms":900,"intervals":[{"from_ms":0,"to_ms":900}]}`, 204)
	call("POST", endpoint, "", `{"sequence":2,"duration_ms":3000,"active_ms":99999,"intervals":[{"from_ms":0,"to_ms":700}]}`, 400)
	report := "/api/v1/shares/" + link.ID + "/statistics"
	call("GET", report, f.key, "", 404)
	var data struct{ Media []viewingTotal }
	if err := json.Unmarshal(call("GET", report, f.adminKey, "", 200).Body.Bytes(), &data); err != nil ||
		len(data.Media) != 1 || data.Media[0].Plays != 1 || data.Media[0].ActiveMS != 700 {
		t.Fatal(err, data)
	}
	call("POST", "/api/v1/folder-shares/revoke", f.adminKey, `{"root_id":"test","share_id":"`+link.ID+`"}`, 200)
	call("POST", endpoint, "", `{"sequence":2,"duration_ms":3000,"active_ms":700,"intervals":[{"from_ms":0,"to_ms":700}]}`, 404)
	call("GET", report, f.adminKey, "", 200)
}

func TestAccountCompletionUsesUnionPerAssetVersion(t *testing.T) {
	record := func(version string, from, to int64) store.ShareViewing {
		return store.ShareViewing{Media: "lesson", Version: version, Kind: "account", Viewer: "account", Duration: 10000,
			Active: to - from, Intervals: []store.WatchingInterval{{From: from, To: to}}}
	}
	_, viewers := viewingTotals([]store.ShareViewing{record("a", 0, 6000), record("a", 4000, 8000), record("b", 9000, 10000)})
	if len(viewers) != 2 || viewers[0].Plays != 2 || viewers[0].CoveredMS != 8000 ||
		viewers[0].ActiveMS != 10000 || viewers[1].CoveredMS != 1000 {
		t.Fatal(viewers)
	}
}

func TestGalleryCoverUsesOriginalAspectRatioAndCachesBytes(t *testing.T) {
	source := image.NewRGBA(image.Rect(0, 0, 1000, 500))
	source.Set(0, 0, color.White)
	var body bytes.Buffer
	if err := png.Encode(&body, source); err != nil {
		t.Fatal(err)
	}
	f := newFixture(t)
	root := f.app.roots["test"]
	if err := os.WriteFile(filepath.Join(f.root, "cover.png"), body.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	handle, info, err := root.OpenRegular("cover.png")
	if err != nil {
		t.Fatal(err)
	}
	defer handle.Close()
	cache := &galleryCoverCache{}
	value, err := cache.thumbnail(t.Context(), "version", handle, 256, int(info.Size))
	if err != nil {
		t.Fatal(err)
	}
	frame, _, err := image.DecodeConfig(bytes.NewReader(value))
	if err != nil || frame.Width != 256 || frame.Height != 128 {
		t.Fatal(err, frame)
	}
	cache.remember("version", value, cache.epoch())
	if hit, err := cache.thumbnail(t.Context(), "version", nil, 256, int(info.Size)); err != nil || !bytes.Equal(hit, value) {
		t.Fatal("cache hit read the source again")
	}
	if _, err := encodeGalleryCover(t.Context(), []byte("invalid image"), 256); !errors.Is(err, files.ErrUnsupported) {
		t.Fatal(err)
	}
}

type moveFS struct {
	files.FileSystem
	rename func(string, string, string, string) error
}

func (fs moveFS) RenameNoReplaceExpected(from, to, parent, source string) error {
	return fs.rename(from, to, parent, source)
}

func TestNativeMoveDoesNotCopyOrOverwriteAndReadsBackAfterLostResponse(t *testing.T) {
	f := newFixture(t)
	f.app.stopJobs()
	f.app.jobWorkers.Wait()
	root := *f.app.roots["test"]
	root.Remote = true
	principals := f.cfg.Snapshot().Principals
	var owner string
	for i := range principals {
		if principals[i].KeySHA256 == config.KeyHash(f.key) {
			owner = principals[i].ID
			principals[i].Grants[0].Permissions = append(principals[i].Grants[0].Permissions, "move")
		}
	}
	f.app.setCredentials(principals)
	if owner == "" {
		t.Fatal("missing fixture account")
	}
	for _, name := range []string{"source", "unchanged"} {
		if err := os.WriteFile(filepath.Join(f.root, name), []byte(name), 0600); err != nil {
			t.Fatal(err)
		}
	}
	before, err := root.Stat("source")
	if err != nil {
		t.Fatal(err)
	}
	local := root.FS
	var renames int
	root.FS = moveFS{FileSystem: local, rename: func(from, to, parent, source string) error {
		renames++
		if source != before.Identity {
			t.Fatal(source, before.Identity)
		}
		if err := local.RenameNoReplace(from, to, parent); err != nil {
			return err
		}
		return files.ErrOutcomeUncertain
	}}
	execute := func(target string) (*execution, error) {
		t.Helper()
		job, _, err := f.app.store.Submit(t.Context(), store.Job{Owner: owner, Kind: "move"}, "fixture-"+target, "hash", 99)
		if err != nil {
			t.Fatal(err)
		}
		x := &execution{server: f.app, ctx: context.Background(), job: job, root: &root,
			request: jobRequest{RootID: "test", Source: "source", SourceVersion: before.Version, TargetParent: ".", TargetName: target}}
		return x, x.move()
	}
	if _, err := execute("unchanged"); !errors.Is(err, os.ErrExist) {
		t.Fatal(err)
	}
	if result, err := execute("new"); err != nil || result.result.Phase != "verified" || result.job.ConfirmedItems != 1 || renames != 2 {
		t.Fatal(err, result.result, renames)
	}
	if body, err := os.ReadFile(filepath.Join(f.root, "unchanged")); err != nil || string(body) != "unchanged" {
		t.Fatal(err, string(body))
	}
	if validNativeMove(jobRequest{Source: "Book", TargetParent: "book/pages", TargetName: "Book"}) {
		t.Fatal("accepted a destination below the source")
	}
}

func TestDeferredTicketBindsTemporaryNameAndRejectsChanges(t *testing.T) {
	s := &Server{deferredKey: bytes.Repeat([]byte{7}, 32)}
	input := uploadTicket{deferredUploadInput: deferredUploadInput{RootID: "test", Target: "folder/lesson.mp4", Size: 37, Protocol: "webdav"},
		ID: store.ID(), Owner: "nas-account", Binding: "test-binding", UID: 1234, Expires: time.Now().Add(time.Hour).UnixMilli()}
	raw := s.encodeUploadTicket(input)
	got, ok := s.decodeUploadTicket(raw)
	if !ok || got != input || got.temporary() != "folder/.nfm-upload-deferred-"+got.ID+".uploading" {
		t.Fatal(got, ok)
	}
	if _, ok = s.decodeUploadTicket("A" + raw[1:]); ok {
		t.Fatal("accepted a changed request")
	}
}
