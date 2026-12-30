package server

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"github.com/a01lu01/nas-file-manager-server/internal/store"
	"image"
	"image/png"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/a01lu01/nas-file-manager-server/internal/config"
)

func testLesson(t *testing.T) []byte {
	t.Helper()
	box := func(key string, body ...[]byte) []byte {
		b := append([]byte{0, 0, 0, 0}, key...)
		for _, v := range body {
			b = append(b, v...)
		}
		binary.BigEndian.PutUint32(b, uint32(len(b)))
		return b
	}
	var cover bytes.Buffer
	if e := png.Encode(&cover, image.NewRGBA(image.Rect(0, 0, 2, 2))); e != nil {
		t.Fatal(e)
	}
	mv := make([]byte, 20)
	binary.BigEndian.PutUint32(mv[12:], 1000)
	binary.BigEndian.PutUint32(mv[16:], 60000)
	tk := make([]byte, 84)
	binary.BigEndian.PutUint16(tk[76:], 1920)
	binary.BigEndian.PutUint16(tk[80:], 1080)
	pic := box("udta", box("meta", make([]byte, 4), box("ilst", box("covr", box("data", make([]byte, 8), cover.Bytes())))))
	return bytes.Join([][]byte{box("ftyp", []byte("mp42\x00\x00\x00\x00mp42")), box("mdat", make([]byte, 4096)), box("moov", box("mvhd", mv), box("trak", box("tkhd", tk)), pic)}, nil)
}
func TestOACourse(t *testing.T) {
	f := newFixture(t)
	cfg := f.cfg.Snapshot()
	cfg.DataDirectory = filepath.Join(f.directory, "course-db")
	cfg.PublicURL = "https://share.example.test/"
	cfg.FileMonitoring = &config.FileMonitoring{Roots: []config.MonitorRoot{{RootID: "test", OnDemand: true}}}
	cfg.FileMonitoring.Defaults()
	cfg.VideoSharing = &config.VideoSharing{RootIDs: []string{"test"}}
	cfg.Principals[0].Grants[0].Permissions = []string{"list", "read", config.TrainingRead, config.TrainingProgress}
	cfg.Principals[1].Grants = []config.Grant{{RootID: "test", Permissions: []string{"list", "read", config.VideoShare, config.VideoManage}}}
	key2 := "nfm.other." + strings.Repeat("z", 43)
	cfg.Principals = append(cfg.Principals, config.Principal{Kind: "application", ID: "other", Enabled: true, KeySHA256: config.KeyHash(key2), Grants: cfg.Principals[0].Grants})
	f.cfg = cfg
	f.writeConfig()
	s, e := New(cfg, f.configPath)
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	f.app = s
	f.http = httptest.NewServer(s)
	defer f.http.Close()
	const file = "课程.mp4"
	data := testLesson(t)
	if e = os.WriteFile(filepath.Join(f.root, file), data, 0600); e != nil {
		t.Fatal(e)
	}
	st, e := s.roots["test"].Stat(file)
	if e != nil {
		t.Fatal(e)
	}
	call := func(method, route, key string, input any, want int) map[string]any {
		t.Helper()
		var body string
		if input != nil {
			b, _ := json.Marshal(input)
			body = string(b)
		}
		status, b, _ := f.request(method, "/api/v1/"+route, key, body, nil)
		if status != want {
			t.Fatalf("%s %d want %d %.180s", route, status, want, b)
		}
		var out map[string]any
		if e := json.Unmarshal(b, &out); e != nil {
			t.Fatal(e)
		}
		return out
	}
	share := call("POST", "files/share", f.adminKey, fileShareInput{Root: "test", Kind: "video", Path: file, Version: st.Version}, 201)
	id := share["video_id"].(string)
	route := "files/training/" + id
	const root = "?root=test"
	meta := call("GET", route+root, f.key, nil, 200)
	if meta["width"] != float64(1920) || meta["height"] != float64(1080) || meta["duration_ms"] != float64(60000) || meta["cover"] != "embedded" {
		t.Fatal(meta)
	}
	ver := meta["version"].(string)
	code, b, h := f.request("GET", "/api/v1/"+route+"/cover"+root+"&version="+ver, f.key, "", nil)
	if code != 200 || h.Get("Content-Type") != "image/png" || len(b) == 0 {
		t.Fatal(code, h)
	}
	call("GET", route+root, f.adminKey, nil, 403)
	call("POST", route+"/play"+root, f.key, map[string]any{"version": "stale"}, 412)
	play := call("POST", route+"/play"+root, f.key, map[string]any{"version": ver}, 201)
	second := call("POST", route+"/play"+root, key2, map[string]any{"version": ver}, 201)
	token, endpoint := play["token"].(string), "/api/v1/"+play["endpoint"].(string)
	code, b, h = f.request("GET", endpoint, token, "", map[string]string{"Range": "bytes=8-11"})
	if code != 206 || string(b) != "mp42" {
		t.Fatal(code, string(b), h)
	}
	query := map[string]any{"employee_id": "opaque-a", "version": ver}
	progress := func(payload any, want int) map[string]any {
		return call("POST", route+"/progress"+root, f.key, payload, want)
	}
	read := func(key string) map[string]any { return call("POST", route+"/records"+root, key, query, 200) }
	if read(f.key)["revision"] != float64(0) {
		t.Fatal("unexpected record")
	}
	input := map[string]any{"employee_id": "opaque-a", "version": ver, "revision": 0, "position_ms": 48000, "duration_ms": 60000,
		"intervals": []map[string]int{{"from_ms": 0, "to_ms": 10000}, {"from_ms": 5000, "to_ms": 15000}}}
	saved := progress(input, 200)
	if saved["watched_ms"] != float64(15000) || saved["completion_percent"] != float64(25) {
		t.Fatal(saved)
	}
	progress(input, 412)
	input["revision"] = 1
	input["position_ms"] = 0
	progress(input, 200)
	if rec := read(f.key); rec["position_ms"] != float64(0) || rec["watched_ms"] != float64(15000) {
		t.Fatal(rec)
	}
	if read(key2)["revision"] != float64(0) {
		t.Fatal("cross-application disclosure")
	}
	query["employee_id"] = "opaque-b"
	if read(f.key)["revision"] != float64(0) {
		t.Fatal("cross-employee disclosure")
	}
	input["revision"] = 2
	input["intervals"] = []map[string]int{{"to_ms": 55000}}
	progress(input, 400)
	input["duration_ms"] = 60500
	progress(input, 412)
	f.cfg.Principals[0].Grants = []config.Grant{{RootID: "test", Permissions: []string{"list", "read"}}}
	f.writeConfig()
	call("POST", "admin/reload", f.adminKey, nil, 200)
	call("GET", route+root, f.key, nil, 403)
	if code, _, _ := f.request("GET", endpoint, token, "", nil); code != 403 {
		t.Fatal(code)
	}
	if e := os.WriteFile(filepath.Join(f.root, file), []byte("other"), 0600); e != nil {
		t.Fatal(e)
	}
	call("GET", route+root, key2, nil, 409)
	// Publish a different file at the same stable video ID. Neither the old
	// playback ticket nor the first employee's progress can follow it.
	const replacement = "课程_压缩.mp4"
	if e := os.WriteFile(filepath.Join(f.root, replacement), data, 0600); e != nil {
		t.Fatal(e)
	}
	info, e := s.roots["test"].Stat(replacement)
	if e != nil {
		t.Fatal(e)
	}
	asset, _, message := s.checkShareVideoFile(t.Context(), s.watchState("test"), s.roots["test"], replacement, info.Version)
	if message != "" {
		t.Fatal(message)
	}
	v, e := s.store.GetVideo(t.Context(), "test", id)
	if e != nil {
		t.Fatal(e)
	}
	now := time.Now().UnixMilli()
	_, _, e = s.store.ShareVideoFile(t.Context(), "admin", store.VideoShareSelection{Asset: asset, VideoID: id, MappingRevision: v.MappingRevision}, now, now+3600000)
	if e != nil {
		t.Fatal(e)
	}
	changed := call("GET", route+root, key2, nil, 200)
	if changed["version"] == ver || changed["video_id"] != id {
		t.Fatal(changed)
	}
	if st, _, _ := f.request("GET", "/api/v1/"+second["endpoint"].(string), second["token"].(string), "", nil); st != 412 {
		t.Fatal(st)
	}
	call("POST", route+"/records"+root, key2, query, 412)
	query["version"] = changed["version"]
	if rec := read(key2); rec["revision"] != float64(0) {
		t.Fatal(rec)
	}
}
func TestOACourseInvalidBoxes(t *testing.T) {
	for _, v := range []string{"\x00\x00\x00\x01moov", "\x00\x00\x00\x02mdat", "\x00\x00\x01\x00moov", strings.Repeat("\x00\x00\x00\x08free", 300)} {
		p := movieProbe{ctx: t.Context(), src: strings.NewReader(v), remaining: 256}
		p.boxes(0, int64(len(v)), "")
		if p.width+p.height != 0 || p.duration != 0 || p.remaining < 0 || len(p.cover) > 0 {
			t.Fatal(p)
		}
	}
}

func checkOACourseMove(t *testing.T, f *fixture, root, dir string) {
	const before = "资料/课程.mp4"
	if e := os.WriteFile(filepath.Join(dir, before), testLesson(t), 0600); e != nil {
		t.Fatal(e)
	}
	file, e := f.app.roots[root].Stat(before)
	if e != nil {
		t.Fatal(e)
	}
	payload, _ := json.Marshal(fileShareInput{Root: root, Kind: "video", Path: before, Version: file.Version})
	st, b, _ := f.request("POST", "/api/v1/files/share", f.key, string(payload), map[string]string{"Idempotency-Key": "oa-course-unique"})
	var share fileShareResult
	if st != 201 || json.Unmarshal(b, &share) != nil || share.VideoID == "" {
		t.Fatal(st, string(b))
	}
	get := func() courseMedia {
		t.Helper()
		status, bytes, _ := f.request("GET", "/api/v1/files/training/"+share.VideoID+"?root="+root, f.key, "", nil)
		var c courseMedia
		if status != 200 || json.Unmarshal(bytes, &c) != nil {
			t.Fatal(status, string(bytes))
		}
		return c
	}
	initial := get()
	payload, _ = json.Marshal(jobRequest{RootID: root, Source: before, SourceVersion: file.Version, TargetParent: "资料", TargetName: "改名.mp4"})
	st, b, _ = f.request("POST", "/api/v1/file-moves", f.key, string(payload), map[string]string{"Idempotency-Key": "oa-course-move"})
	var job store.Job
	if st != 202 || json.Unmarshal(b, &job) != nil {
		t.Fatal(st, string(b))
	}
	if got := f.waitJob(job.ID); got.State != "succeeded" {
		t.Fatal(got)
	}
	updated := get()
	if updated.Name != "改名.mp4" || updated.Version != initial.Version || updated.VideoID != initial.VideoID {
		t.Fatal(updated)
	}
}
