//go:build linux

package server

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"html"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/a01lu01/nas-file-manager-server/internal/config"
	"github.com/a01lu01/nas-file-manager-server/internal/files"
	"github.com/a01lu01/nas-file-manager-server/internal/monitor"
	"github.com/a01lu01/nas-file-manager-server/internal/store"
)

func TestFilePageShareReplacementAndFolderLifecycle(t *testing.T) {
	t.Run("file_events", func(t *testing.T) { exerciseFilePageShare(t, false) })
	t.Run("on_demand_read_only", func(t *testing.T) { exerciseFilePageShare(t, true) })
}

func exerciseFilePageShare(t *testing.T, onDemand bool) {
	f := newFixture(t)
	f.http.Close()
	if err := f.app.Close(); err != nil {
		t.Fatal(err)
	}
	const prefix = "/nfm-dev"
	cfg := f.cfg.Snapshot()
	cfg.PublicURL = "https://share.example.test" + prefix + "/"
	cfg.Roots[0].ReadOnly = onDemand
	cfg.Principals[0].Grants = []config.Grant{{RootID: "test", Permissions: []string{"list", "read", config.VideoShare}}}
	cfg.Principals[1].Grants = []config.Grant{{RootID: "test", Permissions: []string{"list", "read", config.VideoManage, config.VideoShare}}}
	cfg.VideoSharing = &config.VideoSharing{RootIDs: []string{"test"}}
	cfg.FileMonitoring = &config.FileMonitoring{Roots: []config.MonitorRoot{{RootID: "test", Path: f.root, OnDemand: onDemand,
		VideoRegistration: &config.VideoRegistration{OutputSuffixes: []string{"_压缩"}}}}}
	if onDemand {
		cfg.FileMonitoring.Roots[0].Path = ""
	}
	cfg.FileMonitoring.Defaults()
	const dir = "课程 + &"
	clip := func(size int, fill byte, brand string) []byte {
		buffer := bytes.Repeat([]byte{fill}, size)
		binary.BigEndian.PutUint32(buffer, 20)
		copy(buffer[4:], "ftyp"+brand+"\x00\x00\x00\x00"+brand)
		return buffer
	}
	orig, output := clip(100, 'o', "isom"), clip(80, 'n', "mp42")
	recreated := clip(len(orig), 'r', "qt  ")
	file := func(name string, content []byte) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(f.root, name), content, 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.MkdirAll(filepath.Join(f.root, dir, "子目录"), 0700); err != nil {
		t.Fatal(err)
	}
	const oldFile = dir + "/第 2 段.mov"
	const newFile = dir + "/第 2 段_压缩.mp4"
	file(oldFile, orig)
	file(newFile, output)
	file(dir+"/第 10 段.mp4", output)
	file(dir+"/子目录/片段.mp4", orig)
	file(dir+"/图片.jpg", []byte("text"))
	file("未分享.mp4", output)

	app, err := New(cfg, "")
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	tracked := &inspectionTestFS{FileSystem: app.roots["test"].FS}
	app.roots["test"].FS = tracked
	f.app = app
	f.http = httptest.NewServer(app)
	defer f.http.Close()
	call := func(method, route, key string, input any, want int, headers map[string]string) ([]byte, string, string) {
		t.Helper()
		var body string
		if input != nil {
			buffer, err := json.Marshal(input)
			if err != nil {
				t.Fatal(err)
			}
			body = string(buffer)
		}
		status, data, head := f.request(method, prefix+route, key, body, headers)
		if status != want {
			t.Fatalf("%s got %d want %d: %s", method, status, want, data)
		}
		return data, head.Get("ETag"), strings.TrimPrefix(head.Get("X-NFM-Playback"), prefix)
	}
	confirmDirectory := func() {
		t.Helper()
		if onDemand {
			state, ok := app.monitor.Status("test")
			if !ok || state.State != monitor.StateOnDemand || state.WatchCount != 0 {
				t.Fatal("on-demand directory unexpectedly started a watcher", state)
			}
			return
		}
		if err := waitForMonitorDirectory(app, t, dir); err != nil {
			t.Fatal(err)
		}
	}
	if onDemand {
		call("POST", "/api/v1/directories", f.adminKey, map[string]string{"root_id": "test", "path": "unexpected"}, 403, nil)
	}
	const endpoint = "/api/v1/files/share"
	version := func(name string) string {
		t.Helper()
		info, err := app.roots["test"].Stat(name)
		if err != nil {
			t.Fatal(err)
		}
		return info.Version
	}
	link := func(input fileShareInput, want int) fileShareResult {
		t.Helper()
		body, _, _ := call("POST", endpoint, f.adminKey, input, want, nil)
		var shared fileShareResult
		if err := json.Unmarshal(body, &shared); err != nil || shared.ID == "" || shared.URL == "" {
			t.Fatal(shared, err)
		}
		return shared
	}
	route := func(absolute string) string {
		u, err := url.Parse(absolute)
		if err != nil || u.Host != "share.example.test" {
			t.Fatal("bad public URL", err)
		}
		return strings.TrimPrefix(u.RequestURI(), prefix)
	}
	rangeHead := map[string]string{"Range": "bytes=20-25"}
	input := fileShareInput{Root: "test", Kind: "video", Path: oldFile, Version: version(oldFile)}
	beforeShare := tracked.reads.Load()
	first := link(input, 201)
	explicitPublication := input
	explicitPublication.VideoID, explicitPublication.Revision = first.VideoID, first.Revision
	call("POST", endpoint, f.key, explicitPublication, 403, nil)
	if first.Reused {
		t.Fatal("first video link reported reuse")
	}
	expectedRetry := first
	expectedRetry.Reused = true
	if again := link(input, 200); again != expectedRetry {
		t.Fatal("initial retries must reuse link and revision", again, first)
	}
	if tracked.reads.Load() != beforeShare {
		t.Fatal("sharing read media contents")
	}
	page := route(first.URL)
	requireVideoTitle := func(route, name string) {
		t.Helper()
		body, _, _ := call("GET", route, "", nil, 200, nil)
		escaped := html.EscapeString(name)
		for _, want := range []string{"<title>" + escaped + "</title>", "<h1>" + escaped + "</h1>", "aria-label=\"" + escaped + "\"", "playsinline"} {
			if !bytes.Contains(body, []byte(want)) {
				t.Fatalf("video page missing %q", want)
			}
		}
	}
	requireVideoTitle(page, filepath.Base(oldFile))
	_, _, old := call("HEAD", page, "", nil, 200, nil)
	data, tag, _ := call("GET", old, "", nil, 206, rangeHead)
	if !bytes.Equal(data, orig[20:26]) {
		t.Fatal("original Range mismatch")
	}

	modeRoute := "/api/v1/shares/" + first.ID + "/access"
	call("POST", modeRoute, f.key, map[string]string{"kind": "video", "mode": "registered"}, 403, nil)
	call("POST", modeRoute, f.adminKey, map[string]string{"kind": "video", "mode": "registered"}, 200, nil)
	entrance, _, _ := call("GET", page, "", nil, 200, nil)
	if !bytes.Contains(entrance, []byte("Enter your name")) || bytes.Contains(entrance, []byte("<video")) {
		t.Fatal("protected page did not show the registration gate")
	}
	call("GET", old, "", nil, 403, rangeHead)
	register := func() *http.Cookie {
		t.Helper()
		request := httptest.NewRequest("POST", prefix+page+"/access", strings.NewReader(url.Values{"name": {strings.Repeat("同名", 30)}}.Encode()))
		request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		request.Header.Set("Origin", "https://share.example.test")
		request.Header.Set("Sec-Fetch-Site", "same-origin")
		result := httptest.NewRecorder()
		app.ServeHTTP(result, request)
		cookies := result.Result().Cookies()
		if result.Code != 303 || len(cookies) != 1 || !cookies[0].Secure || !cookies[0].HttpOnly || cookies[0].Name == sessionCookie {
			t.Fatal(result.Code, result.Body.String())
		}
		return cookies[0]
	}
	one, two := register(), register()
	if one.Value == two.Value {
		t.Fatal("visitors with equal names received the same identity")
	}
	headers := map[string]string{"Cookie": one.Name + "=" + one.Value, "Range": "bytes=20-25"}
	call("GET", old, "", nil, 206, headers)
	call("POST", modeRoute, f.adminKey, map[string]string{"kind": "video", "mode": "anonymous"}, 200, nil)
	call("POST", modeRoute, f.adminKey, map[string]string{"kind": "video", "mode": "registered"}, 200, nil)
	call("GET", old, "", nil, 403, headers)
	call("POST", modeRoute, f.adminKey, map[string]string{"kind": "video", "mode": "anonymous"}, 200, nil)

	bad := fileShareInput{Root: "test", Kind: "video", Path: dir + "/图片.jpg", Version: version(dir + "/图片.jpg")}
	call("POST", endpoint, f.adminKey, bad, 422, nil)

	imageFile := dir + "/图片.jpg"
	imageLink := link(fileShareInput{Root: "test", Kind: "image", Path: imageFile, Version: version(imageFile)}, 201)
	imagePage := route(imageLink.URL)
	imageContent := strings.Replace(imagePage, "/s/", "/image-content/", 1)
	markup, _, _ := call("GET", imagePage, "", nil, 200, nil)
	if !bytes.Contains(markup, []byte("<title>图片.jpg</title>")) || !bytes.Contains(markup, []byte("<img ")) {
		t.Fatal("image share did not render the file name and image")
	}
	content, _, _ := call("GET", imageContent, "", nil, 200, nil)
	if string(content) != "text" {
		t.Fatal("image share served the wrong content")
	}
	listed, _, _ := call("GET", "/api/v1/shares?kind=image", f.adminKey, nil, 200, nil)
	if !bytes.Contains(listed, []byte(imageLink.ID)) {
		t.Fatal("image share missing from management list")
	}
	modeRoute = "/api/v1/shares/" + imageLink.ID + "/access"
	call("POST", modeRoute, f.adminKey, map[string]string{"kind": "image", "mode": "registered"}, 200, nil)
	call("GET", imageContent, "", nil, 403, nil)
	call("POST", modeRoute, f.adminKey, map[string]string{"kind": "image", "mode": "anonymous"}, 200, nil)
	file(imageFile, []byte("replacement"))
	call("GET", imageContent, "", nil, 404, nil)
	call("POST", "/api/v1/image-shares/revoke", f.adminKey, map[string]string{"root_id": "test", "share_id": imageLink.ID}, 200, nil)
	call("GET", imagePage, "", nil, 404, nil)

	confirmDirectory()
	saveFileShareReservation(t, app, *cfg.FileMonitoring, first.VideoID, newFile)

	saved := filepath.Join(t.TempDir(), "old.mov")
	if err := os.Rename(filepath.Join(f.root, oldFile), saved); err != nil {
		t.Fatal(err)
	}
	confirmDirectory()
	params := url.Values{"root": {"test"}, "kind": {"video"}, "path": {newFile}, "version": {version(newFile)}}
	data, _, _ = call("GET", endpoint+"?"+params.Encode(), f.adminKey, nil, 200, nil)
	var options fileShareOptions
	if err := json.Unmarshal(data, &options); err != nil || len(options.Choices) != 1 || options.Choices[0].VideoID != first.VideoID || options.Choices[0].SourceReady {
		t.Fatal(options, err)
	}
	// A different upload at the old path has its own shared recording. The saved
	// MP4 still belongs to the first recording even though neither size nor name
	// can distinguish them.
	file(oldFile, recreated)
	secondVideo := link(fileShareInput{Root: "test", Kind: "video", Path: oldFile, Version: version(oldFile)}, 201)
	if secondVideo.VideoID == first.VideoID || secondVideo.URL == first.URL {
		t.Fatal("new upload inherited the original link")
	}
	newInput := fileShareInput{Root: "test", Kind: "video", Path: newFile, Version: version(newFile)}
	call("POST", endpoint, f.adminKey, newInput, 409, nil)
	newInput.VideoID, newInput.Revision = secondVideo.VideoID, secondVideo.Revision
	call("POST", endpoint, f.adminKey, newInput, 409, nil)
	data, _, _ = call("GET", endpoint+"?"+params.Encode(), f.adminKey, nil, 200, nil)
	options = fileShareOptions{}
	if err := json.Unmarshal(data, &options); err != nil || len(options.Choices) != 1 {
		t.Fatalf("expected one reserved choice, got %+v: %v", options, err)
	}
	choice := options.Choices[0]
	if choice.VideoID != first.VideoID || choice.SourceReady || !choice.Bound || choice.Share == nil || choice.Share.URL != first.URL {
		t.Fatalf("reserved choice did not retain the original link: %+v", choice)
	}
	otherInput := fileShareInput{Root: "test", Kind: "video", Path: dir + "/第 10 段.mp4", Version: version(dir + "/第 10 段.mp4"),
		VideoID: first.VideoID, Revision: choice.Revision}
	call("POST", endpoint, f.adminKey, otherInput, 409, nil)

	input.Path, input.Version, input.VideoID, input.Revision = newFile, version(newFile), first.VideoID, choice.Revision
	input.Revision++
	call("POST", endpoint, f.adminKey, input, 409, nil)
	input.Revision--
	next := link(input, 201)
	if !next.Reused || next.URL != first.URL || next.VideoID != first.VideoID || link(input, 200) != next {
		t.Fatal("replacement did not reuse the logical video and share")
	}
	requireVideoTitle(page, filepath.Base(newFile))
	_, _, stream := call("HEAD", page, "", nil, 200, nil)
	data, nextTag, _ := call("GET", stream, "", nil, 206, rangeHead)
	if !bytes.Equal(data, output[20:26]) || nextTag == tag {
		t.Fatal("replacement Range or ETag mismatch")
	}
	call("GET", old, "", nil, 412, rangeHead)
	_, _, secondStream := call("HEAD", route(secondVideo.URL), "", nil, 200, nil)
	data, _, _ = call("GET", secondStream, "", nil, 206, rangeHead)
	if !bytes.Equal(data, recreated[20:26]) {
		t.Fatal("publishing the reserved candidate changed the second link")
	}
	if err := os.Rename(saved, filepath.Join(f.root, oldFile)); err != nil {
		t.Fatal(err)
	}

	list := "/api/v1/files?" + url.Values{"root": {"test"}, "path": {dir}, "video_mappings": {"1"}}.Encode()
	data, _, _ = call("GET", list, f.adminKey, nil, 200, nil)
	if !bytes.Contains(data, []byte(first.VideoID)) || bytes.Contains(data, []byte(`"identity"`)) {
		t.Fatal("one page must include mapped states without raw object identities", string(data))
	}

	folderInput := fileShareInput{Root: "test", Kind: "folder", Path: dir}
	folder := link(folderInput, 201)
	expectedFolderRetry := folder
	expectedFolderRetry.Reused = true
	if repeated := link(folderInput, 200); folder.Reused || repeated != expectedFolderRetry {
		t.Fatal("folder link retry is not idempotent")
	}
	folderRoute := route(folder.URL)
	otherBody, _, _ := call("POST", endpoint, f.key, folderInput, 201, nil)
	var otherFolder fileShareResult
	if err := json.Unmarshal(otherBody, &otherFolder); err != nil || otherFolder.ID == "" || otherFolder.ID == folder.ID {
		t.Fatal("different owner should have a distinct link", otherFolder, err)
	}

	const sharesEndpoint = "/api/v1/shares"
	call("GET", sharesEndpoint, "", nil, 401, nil)
	call("GET", sharesEndpoint, f.workerKey, nil, 403, nil)
	call("GET", sharesEndpoint+"?kind=other", f.adminKey, nil, 400, nil)
	call("GET", sharesEndpoint+"?after=invalid", f.adminKey, nil, 400, nil)
	getShares := func(params, key string) managedSharePage {
		t.Helper()
		raw, _, _ := call("GET", sharesEndpoint+params, key, nil, 200, nil)
		var result managedSharePage
		if err := json.Unmarshal(raw, &result); err != nil || bytes.Contains(raw, []byte(f.root)) {
			t.Fatalf("invalid share list: %s %v", raw, err)
		}
		return result
	}
	all := getShares("", f.adminKey)
	if len(all.Items) != 5 || all.NextAfter != "" {
		t.Fatal("admin must see both owners' video, folder and image shares", all)
	}
	for _, share := range all.Items {
		switch share.ID {
		case first.ID:
			if share.Name != filepath.Base(newFile) || share.URL != first.URL || share.Path != newFile {
				t.Fatal("list did not show current published name and stable URL", share)
			}
		case secondVideo.ID:
			if share.URL != "" || share.Name != "" || share.Path != "" {
				t.Fatal("an unavailable file disclosed target metadata or a copyable URL", share)
			}
		case folder.ID:
			if share.Kind != "folder" || share.URL != folder.URL || share.Name != dir {
				t.Fatal("missing own folder link", share)
			}
		case otherFolder.ID:
			if share.Kind != "folder" || share.URL != otherFolder.URL || share.Name != dir {
				t.Fatal("missing application folder link", share)
			}
		case imageLink.ID:
			if share.Kind != "image" || share.Status != "revoked" || share.URL != "" {
				t.Fatal("revoked image share is not listed correctly", share)
			}
		default:
			t.Fatal("unexpected share", share)
		}
	}
	if other := getShares("?status=active&kind=folder", f.key); len(other.Items) != 1 || other.Items[0].ID != otherFolder.ID {
		t.Fatal("folder filtering or owner isolation failed", other)
	}
	file(dir+"/第 3 段.mp4", output)
	data, _, _ = call("GET", folderRoute, "", nil, 200, nil)
	body := string(data)
	second, third, tenth := strings.Index(body, "第 2 段_压缩.mp4"), strings.Index(body, "第 3 段.mp4"), strings.Index(body, "第 10 段.mp4")
	if second < 0 || third <= second || tenth <= third || strings.Contains(body, "第 2 段.mov") || strings.Contains(body, "未分享.mp4") {
		t.Fatal("folder sort, dedup or scope failed", body)
	}
	fileURL := folderRoute + "?" + url.Values{"file": {"子目录/片段.mp4"}}.Encode()
	beforeEntry := tracked.reads.Load()
	data, _, _ = call("GET", fileURL, "", nil, 200, nil)
	if tracked.reads.Load() != beforeEntry {
		t.Fatal("opening a folder entry read media contents")
	}
	m := regexp.MustCompile(`<video[^>]+ src="([^"]+)"`).FindSubmatch(data)
	if len(m) != 2 {
		t.Fatal("folder did not render a playable entry")
	}
	folderStream := strings.TrimPrefix(html.UnescapeString(string(m[1])), prefix)
	data, _, _ = call("GET", folderStream, "", nil, 206, rangeHead)
	if !bytes.Equal(data, orig[20:26]) {
		t.Fatal("folder Range mismatch")
	}
	for n := 1; n <= folderSharePageSize+3; n++ {
		file(fmt.Sprintf("%s/子目录/片段 %d.mp4", dir, n), output)
	}
	subfolder := folderRoute + "?" + url.Values{"dir": {"子目录"}}.Encode()
	readLink := func(body []byte, pattern string) string {
		t.Helper()
		match := regexp.MustCompile(pattern).FindSubmatch(body)
		if len(match) != 2 {
			t.Fatalf("folder page did not include %q", pattern)
		}
		return strings.TrimPrefix(html.UnescapeString(string(match[1])), prefix)
	}
	data, _, _ = call("GET", subfolder, "", nil, 200, map[string]string{"Accept-Language": "zh-HK"})
	if !bytes.Contains(data, []byte(`<title>子目录</title>`)) || !bytes.Contains(data, []byte(`aria-label="目錄路徑"`)) {
		t.Fatal("folder page title or localized breadcrumbs missing")
	}
	pageTwo := readLink(data, `rel="next" href="([^"]+)"`)
	data, _, _ = call("GET", pageTwo, "", nil, 200, nil)
	if !bytes.Contains(data, []byte("片段 33.mp4")) || bytes.Contains(data, []byte("片段 1.mp4")) {
		t.Fatal("forward page did not keep natural order")
	}
	previous := readLink(data, `rel="prev" href="([^"]+)"`)
	prevData, _, _ := call("GET", previous, "", nil, 200, nil)
	if !bytes.Contains(prevData, []byte("片段 1.mp4")) || bytes.Contains(prevData, []byte("片段 33.mp4")) {
		t.Fatal("previous page boundaries changed")
	}
	clipPage := readLink(data, `class="share-item" href="([^"]+)">\s*<span class="item-name">片段 33\.mp4</span>`)
	// Read the page-2 video, then follow its explicit back link.
	data, _, _ = call("GET", clipPage, "", nil, 200, nil)
	back := readLink(data, `class="share-button" href="([^"]+)">Back to folder`)
	if !strings.HasPrefix(back, pageTwo+"#entry-") {
		t.Fatal("back link did not preserve the exact page and item", back, pageTwo)
	}

	call("GET", folderRoute+"?file=../"+url.QueryEscape("未分享.mp4"), "", nil, 404, nil)
	call("POST", "/api/v1/folder-shares/revoke", f.key, map[string]string{"root_id": "test", "share_id": folder.ID}, 404, nil)
	call("POST", "/api/v1/folder-shares/revoke", f.adminKey, map[string]string{"root_id": "test", "share_id": folder.ID}, 200, nil)
	call("GET", folderRoute, "", nil, 404, nil)
	call("GET", folderStream, "", nil, 404, rangeHead)
	revoked := getShares("?kind=folder&status=revoked", f.adminKey)
	if len(revoked.Items) != 1 || revoked.Items[0].ID != folder.ID || revoked.Items[0].URL != "" {
		t.Fatal("revoked links should have history without a URL", revoked)
	}
}

// saveFileShareReservation seeds a candidate established by the older video
// mapping workflow. Publication still goes through the real file-share route.
func saveFileShareReservation(t *testing.T, app *Server, policy config.FileMonitoring, videoID, name string) {
	t.Helper()
	ctx := context.Background()
	state, _ := app.monitor.Status("test")
	root := app.roots["test"]
	info, err := root.Stat(name)
	if err != nil {
		t.Fatal(err)
	}
	asset, _, code := app.checkShareVideoFile(ctx, state, root, name, info.Version)
	if code != "" {
		t.Fatal("read candidate metadata", code)
	}
	item := store.MonitorCandidate{ID: monitor.CandidateID(state.RootID, state.Revision, asset.Identity), RootID: state.RootID,
		Revision: state.Revision, Path: name, Identity: asset.Identity, Version: asset.Version, SizeBytes: asset.SizeBytes,
		ModifiedMS: asset.ModifiedMS, ObservedMS: time.Now().UnixMilli(), State: "awaiting_verification", ReadVersion: info.Version}
	if _, err := app.store.SaveMonitorBatch(ctx, state, []store.MonitorCandidate{item}, nil, policy); err != nil {
		t.Fatal(err)
	}
	video, err := app.store.GetVideo(ctx, "test", videoID)
	if err != nil {
		t.Fatal(err)
	}
	if _, created, err := app.store.ProposeVideoReplacement(ctx, video.Creator, video, item, asset); err != nil || !created {
		t.Fatal("save replacement reservation", created, err)
	}
}

func waitForMonitorDirectory(app *Server, t *testing.T, directory string) error {
	t.Helper()
	info, err := app.roots["test"].Stat(directory)
	if err != nil {
		return err
	}
	for end := time.Now().Add(8 * time.Second); time.Now().Before(end); time.Sleep(50 * time.Millisecond) {
		state, _ := app.monitor.Status("test")
		if name, ok := app.monitor.Directory("test", state.Revision, info.Identity); ok && name == directory {
			return nil
		}
	}
	return files.ErrChanged
}
