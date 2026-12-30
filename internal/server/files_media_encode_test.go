package server

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/a01lu01/nas-file-manager-server/internal/config"
	"github.com/a01lu01/nas-file-manager-server/internal/store"
)

func TestFileMediaEncodeQueueSummaryPreferredClaimAndVoluntaryYield(t *testing.T) {
	testFileMediaEncode(t, false, "", "")
}

func TestFileMediaEncodeAutomaticallySavesBesideOriginal(t *testing.T) {
	testFileMediaEncode(t, true, "", "")
}

func TestFileMediaEncodeAutomaticallySavesToDirectory(t *testing.T) {
	testFileMediaEncode(t, true, "指定目录", "auto")
}

func TestFileMediaDiscardAndReclamation(t *testing.T) {
	for _, scenario := range []string{"discard", "interrupted", "replaced", "placed", "delete-both", "delete-history", "delete-changed"} {
		t.Run(scenario, func(t *testing.T) { testFileMediaEncode(t, scenario == "replaced", "", scenario) })
	}
}

func testFileMediaEncode(t *testing.T, autoSave bool, dest, scenario string) {
	f := newFixture(t)
	f.http.Close()
	if err := f.app.Close(); err != nil {
		t.Fatal(err)
	}
	cfg := f.cfg.Snapshot()
	cfg.Principals[1].Grants = []config.Grant{{RootID: "test", Permissions: []string{"list", "read", "upload", "jobs", config.VideoManage, config.VideoShare}}}
	if strings.HasPrefix(scenario, "delete-") {
		cfg.Principals[1].Grants[0].Permissions = append(cfg.Principals[1].Grants[0].Permissions, "delete")
	}
	cfg.Principals[2].Grants = nil
	otherKey := "nfm.other." + strings.Repeat("d", 43)
	cfg.Principals = append(cfg.Principals, config.Principal{ID: "other", Kind: "administrator", Enabled: true, KeySHA256: config.KeyHash(otherKey),
		Grants: cfg.Principals[1].Grants})
	cfg.FileMonitoring = &config.FileMonitoring{
		Roots:        []config.MonitorRoot{{RootID: "test", OnDemand: true}},
		QuietSeconds: 1,
	}
	cfg.FileMonitoring.Defaults()
	cfg.MediaVerification = &config.MediaVerification{
		Workers:       []config.MediaVerificationWorker{{PrincipalID: "worker", RootIDs: []string{"test"}, NodeProtocol: "managed"}},
		OutputStorage: &config.MediaOutputStorage{CapacityBytes: 128 << 20, ReserveBytes: 1 << 20},
	}
	if autoSave {
		db, err := store.Open(cfg.DataDirectory)
		if err != nil {
			t.Fatal(err)
		}
		settings := config.Settings{MediaFilters: &config.MediaFilters{AutoReclaim: scenario == "auto" || scenario == "replaced", Plan: &config.MediaPlan{
			Global: config.MediaOptions{AutoSaveSource: &autoSave, Naming: new(true), Destination: new("exports")},
		}}}
		if dest != "" {
			opt := &settings.MediaFilters.Plan.Global
			opt.SaveMode = new("directory")
			opt.SaveDirectory = &dest
			if err := os.Mkdir(filepath.Join(f.root, dest), 0700); err != nil {
				t.Fatal(err)
			}
		}
		raw, err := json.Marshal(settings)
		if err != nil {
			t.Fatal(err)
		}
		ok, writeErr := db.WriteSettings(t.Context(), "", string(raw))
		if closeErr := db.Close(); writeErr != nil || closeErr != nil || !ok {
			t.Fatal(ok, writeErr, closeErr)
		}
	}
	app, err := New(cfg, "")
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	f.app = app
	f.http = httptest.NewServer(app)
	defer f.http.Close()

	// 创建未登记的测试 MP4 文件
	clip := bytes.Repeat([]byte{'m'}, 256)
	binary.BigEndian.PutUint32(clip, 20)
	copy(clip[4:], "ftypmp42\x00\x00\x00\x00mp42")
	secretName := "secret-project-clip.mp4"
	if err := os.WriteFile(filepath.Join(f.root, secretName), clip, 0600); err != nil {
		t.Fatal(err)
	}

	// 读取文件版本号
	status, statBody, _ := f.request("GET", "/api/v1/files/stat?root=test&path="+secretName, f.adminKey, "", nil)
	if status != 200 {
		t.Fatalf("stat failed: %d %s", status, statBody)
	}
	var stat struct {
		Version string `json:"version"`
	}
	if err := json.Unmarshal(statBody, &stat); err != nil || stat.Version == "" {
		t.Fatalf("bad stat: %s %v", statBody, err)
	}

	// 注册一个无 threads 的预设
	crf := 24
	preset := nodePreset{
		MediaEncodingProfile: config.MediaEncodingProfile{Name: "web-standard"},
		Settings:             encodingProfile{Encoder: "libx264", Preset: "medium", CRF: &crf},
	}
	if !preset.normalize() {
		t.Fatal("preset normalize failed")
	}
	nodeCall(t, f, centerURL, f.adminKey, mediaChange{Op: "preset", Revision: "initial", Profile: preset}, 200, nil)

	// 查询文件派发选项
	status, optBody, _ := f.request("GET", "/api/v1/files/media-encode/options", f.adminKey, "", nil)
	if status != 200 || !strings.Contains(string(optBody), `"output_enabled":true`) || !strings.Contains(string(optBody), `"web-standard"`) {
		t.Fatalf("unexpected options: %d %s", status, optBody)
	}

	// 按路径派发视频压缩（自动登记视频并入队）
	reqPayload, _ := json.Marshal(map[string]any{
		"root_id": "test",
		"path":    secretName,
		"version": stat.Version,
		"profile": preset.MediaEncodingProfile,
	})
	status, encBody, _ := f.request("POST", "/api/v1/files/media-encode", f.adminKey, string(reqPayload), map[string]string{
		"Idempotency-Key": "file-encode-dispatch-001",
	})
	if status != 201 {
		t.Fatalf("expected 201, got %d %s", status, encBody)
	}
	var queued mediaCheckView
	if err := json.Unmarshal(encBody, &queued); err != nil || queued.ID == "" || queued.VideoID == "" {
		t.Fatalf("unexpected queued check: %s %v", encBody, err)
	}

	// 幂等重放应返回 200 和同一任务 ID
	status, replayBody, _ := f.request("POST", "/api/v1/files/media-encode", f.adminKey, string(reqPayload), map[string]string{
		"Idempotency-Key": "file-encode-dispatch-001",
	})
	if status != 200 || !strings.Contains(string(replayBody), queued.ID) {
		t.Fatalf("expected 200 replay, got %d %s", status, replayBody)
	}

	// 受管节点心跳上线（手动挡）
	budget := int64(16 << 20)
	hb := nodeReport{
		nodeIdentity: nodeIdentity{
			Installation: strings.Repeat("a", 32),
			Instance:     app.store.InstanceID,
		},
		Name:      "desktop-win",
		Version:   "0.2.6",
		Build:     "1",
		OS:        "windows",
		Arch:      "amd64",
		Protocol:  "managed",
		Intake:    "manual",
		Slots:     1,
		FreeSlots: 1,
		Budget:    &budget,
		Encoders:  []string{"libx264"},
		Decoders:  []string{"h264"},
		Profiles:  []config.MediaEncodingProfile{preset.MediaEncodingProfile},
	}
	var hbReply nodeReply
	if err := json.Unmarshal(nodeCall(t, f, nodeURL, f.workerKey, hb, 200, nil), &hbReply); err != nil {
		t.Fatal(err)
	}
	workerHeaders := map[string]string{"X-NFM-Node-ID": hbReply.NodeID, "X-NFM-Work-Bytes": "16777216"}

	// S3: 只读队列摘要严禁泄漏文件名或路径，且字段与 OpenAPI 对齐
	summaryBody := nodeCall(t, f, "media-checks/queue-summary", f.workerKey, nil, 200, workerHeaders)
	if strings.Contains(string(summaryBody), secretName) || !strings.Contains(string(summaryBody), queued.ID) {
		t.Fatalf("queue-summary leaked name or missed task: %s", summaryBody)
	}
	var summaryResp struct {
		Items []struct {
			ID                  string `json:"id"`
			SourceSizeBytes     int64  `json:"source_size_bytes"`
			LocalReuseAvailable *bool  `json:"local_reuse_available"`
		} `json:"items"`
	}
	if err := json.Unmarshal(summaryBody, &summaryResp); err != nil || len(summaryResp.Items) != 1 ||
		summaryResp.Items[0].ID != queued.ID || summaryResp.Items[0].SourceSizeBytes != int64(len(clip)) || summaryResp.Items[0].LocalReuseAvailable == nil {
		t.Fatalf("unexpected queue-summary payload: %s %v", summaryBody, err)
	}

	// S3: 指定 preferred_check_id 原子领单
	claimReq := map[string]any{
		"profiles":           []store.MediaEncodingProfile{preset.MediaEncodingProfile},
		"preferred_check_id": queued.ID,
	}
	if scenario == "" && !autoSave {
		if !bytes.Contains(nodeCall(t, f, "capabilities", f.workerKey, nil, 200, nil), []byte("media.worker.task_filter.v1")) {
			t.Fatal("filter not available")
		}
		workerHeaders["X-NFM-Task-Kinds"] = "verification"
		if bytes.Contains(nodeCall(t, f, "media-checks/queue-summary", f.workerKey, nil, 200, workerHeaders), []byte(queued.ID)) {
			t.Fatal("manual job visible")
		}
		nodeCall(t, f, "media-checks/claim", f.workerKey, map[string]any{"profiles": claimReq["profiles"]}, 204, workerHeaders)
		nodeCall(t, f, "media-checks/claim", f.workerKey, claimReq, 409, workerHeaders)
		workerHeaders["X-NFM-Task-Kinds"] = "encoding"
	}
	claimBody := nodeCall(t, f, "media-checks/claim", f.workerKey, claimReq, 200, workerHeaders)
	delete(workerHeaders, "X-NFM-Task-Kinds")
	var claimed struct {
		AttemptID string         `json:"attempt_id"`
		Check     mediaCheckView `json:"check"`
	}
	if err := json.Unmarshal(claimBody, &claimed); err != nil || claimed.Check.ID != queued.ID || claimed.AttemptID == "" {
		t.Fatalf("unexpected claim response: %s %v", claimBody, err)
	}

	// S2: 模拟进入源片读取后，携带 host_busy 主动让出并可再次领取（不消耗 attempts）
	if err := app.store.BeginMediaRead(t.Context(), claimed.AttemptID); err != nil {
		t.Fatal(err)
	}
	nodeCall(t, f, "media-checks/"+queued.ID+"/yield", f.workerKey, map[string]string{
		"attempt_id": claimed.AttemptID,
		"reason":     "host_busy",
	}, 204, workerHeaders)

	reclaimBody := nodeCall(t, f, "media-checks/claim", f.workerKey, claimReq, 200, workerHeaders)
	var reclaimed struct {
		AttemptID string         `json:"attempt_id"`
		Check     mediaCheckView `json:"check"`
	}
	if err := json.Unmarshal(reclaimBody, &reclaimed); err != nil || reclaimed.Check.Attempts != 1 {
		t.Fatalf("expected attempts=1 after voluntary yield, got %s %v", reclaimBody, err)
	}
	// Reuse a completed 0.2.6-style manual work item and its sealed output.
	ctx := t.Context()
	now := time.Now().UnixMilli()
	lease, err := app.store.MediaReportAttempt(ctx, queued.ID, "worker", reclaimed.AttemptID, now)
	if err != nil {
		t.Fatal(err)
	}
	payload := clip[:64]
	sourceHash := sha256.Sum256(clip)
	outputHash := sha256.Sum256(payload)
	digest := hex.EncodeToString(outputHash[:])
	reserved, _, err := app.store.ReserveMediaOutput(ctx, lease, int64(len(payload)), digest, 1<<20, now)
	if err != nil {
		t.Fatal(err)
	}
	name := (mediaOutputAccess{check: lease}).name()
	if err := os.WriteFile(filepath.Join(cfg.DataDirectory, "media-outputs", name), payload, 0600); err != nil {
		t.Fatal(err)
	}
	info, err := app.mediaOutput.Stat(name)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := app.store.AdvanceMediaOutput(ctx, lease, reserved, info.Size, info.Identity, info.Version, now); err != nil {
		t.Fatal(err)
	}
	evidence := func(version string, size int64, hash string) store.MediaInputEvidence {
		return store.MediaInputEvidence{Version: version, SizeBytes: size, TransferSHA: hash, DiskSHA: hash,
			VideoTracks: 1, DurationMS: 1000, DecodedMS: 1000, VideoFrames: 25}
	}
	record := store.MediaReport{SchemaVersion: 1, ToolVersion: "fixture",
		Source:    evidence(lease.Inputs.Source.ReadVersion, int64(len(clip)), hex.EncodeToString(sourceHash[:])),
		Candidate: evidence(info.Version, info.Size, digest)}
	if autoSave {
		if err := os.WriteFile(filepath.Join(f.root, dest, "secret-project-clip · NFM.mp4"), []byte("existing output"), 0600); err != nil {
			t.Fatal(err)
		}
		route := "media-checks/" + queued.ID + "/report"
		body := map[string]any{"attempt_id": lease.AttemptID, "report": record}
		nodeCall(t, f, route, f.workerKey, body, 200, workerHeaders)
		nodeCall(t, f, route, f.workerKey, body, 200, workerHeaders)
	} else if _, err := app.store.SaveMediaReport(ctx, lease.ID, lease.WorkerID, lease.AttemptID, record, now); err != nil {
		t.Fatal(err)
	}
	base := "/api/v1/media-tasks/" + queued.ID
	assertRequest := func(method, route, key, body string, want int, headers map[string]string) []byte {
		t.Helper()
		got, data, _ := f.request(method, route, key, body, headers)
		if got != want {
			t.Fatalf("%s %s: got %d want %d: %s", method, route, got, want, data)
		}
		return data
	}
	list := assertRequest("GET", "/api/v1/media-tasks?root=test&status=approved&q=missing", f.adminKey, "", 200, nil)
	if !strings.Contains(string(list), `"pending":1`) || strings.Contains(string(list), queued.ID) {
		t.Fatalf("pending count and filters: %s", list)
	}
	detail := assertRequest("GET", base+"?root=test", f.adminKey, "", 200, nil)
	if !strings.Contains(string(detail), `"manual":true`) || !strings.Contains(string(detail), `"output_bytes":64`) {
		t.Fatalf("manual detail: %s", detail)
	}
	otherList := assertRequest("GET", "/api/v1/media-tasks?root=test", otherKey, "", 200, nil)
	if strings.Contains(string(otherList), queued.ID) {
		t.Fatal("different owners must not see manual output reviews")
	}
	assertRequest("GET", base+"?root=test", otherKey, "", 404, nil)
	untouched := assertRequest("GET", "/api/v1/admin/media-center?id="+queued.ID, otherKey, "", 200, nil)
	if strings.Contains(string(untouched), `"reviewable":true`) {
		t.Fatal("manual review shortcut for a different principal")
	}
	mine := assertRequest("GET", "/api/v1/admin/media-center?id="+queued.ID, f.adminKey, "", 200, nil)
	if !strings.Contains(string(mine), `"reviewable":true`) {
		t.Fatal("manual review shortcut missing")
	}
	preview := base + "/preview?root=test"
	seek := map[string]string{"Range": "bytes=8-15"}
	status, stream, headers := f.request("GET", preview, f.adminKey, "", seek)
	if status != 206 || !bytes.Equal(stream, payload[8:16]) || headers.Get("Content-Type") != "video/mp4" ||
		headers.Get("Content-Range") != "bytes 8-15/64" || headers.Get("Accept-Ranges") != "bytes" ||
		headers.Get("Content-Length") != "8" || headers.Get("Cache-Control") != "private, no-store" {
		t.Fatalf("range response: %d %v %q", status, headers, stream)
	}
	for _, entry := range []struct {
		key, code string
		status    int
	}{
		{"", "unauthorized", 401},
		{f.key, "permission_denied", 403},
		{f.workerKey, "permission_denied", 403},
		{otherKey, "not_found", 404},
	} {
		status, body, headers := f.request("GET", preview, entry.key, "", seek)
		if status != entry.status || !bytes.Contains(body, []byte(entry.code)) ||
			headers.Get("Content-Range") != "" || headers.Get("Content-Type") == "video/mp4" {
			t.Fatalf("preview access: got %d %v %s, want %d %s", status, headers, body, entry.status, entry.code)
		}
	}
	future := time.Now().Add(72 * time.Hour).UnixMilli()
	app.reclaimPage(ctx, 0, future)
	assertReserved := func(want int64) {
		t.Helper()
		u, err := app.store.OutputUsage(ctx)
		if err != nil || u.Reserved != want {
			t.Fatalf("want %d reserved bytes, got %+v (%v)", want, u, err)
		}
	}
	assertReserved(info.Size)
	checkReleased := func(want string) {
		t.Helper()
		assertReserved(0)
		if _, err := app.mediaOutput.Stat(name); !os.IsNotExist(err) {
			t.Fatal("private file not removed", err)
		}
		if content, err := os.ReadFile(filepath.Join(f.root, secretName)); err != nil || !bytes.Equal(content, clip) {
			t.Fatal("original modified", err)
		}
		history, err := app.store.MediaQueue(ctx, queued.ID)
		if err != nil || len(history) != 1 || history[0].Output != want {
			t.Fatal(history, err)
		}
		list := assertRequest("GET", "/api/v1/media-tasks?root=test", f.adminKey, "", 200, nil)
		if strings.Contains(string(list), queued.ID) {
			t.Fatal("released output in review list", string(list))
		}
	}
	discard := func(placed bool) {
		t.Helper()
		var v automaticMediaView
		detail := assertRequest("GET", base+"?root=test", f.adminKey, "", 200, nil)
		if json.Unmarshal(detail, &v) != nil || v.Discard == nil || v.Discard.Reason != "ready" || v.Discard.Proof == "" || v.Discard.Placed != placed {
			t.Fatal(string(detail))
		}
		body, _ := json.Marshal(map[string]any{"root_id": "test", "attempt": v.Discard.Attempt, "proof": v.Discard.Proof, "confirm": true})
		post := func(key, body string, status int) string {
			return string(assertRequest("POST", base+"/discard", key, body, status, nil))
		}
		post(otherKey, string(body), 404)
		post(f.adminKey, strings.Replace(string(body), "true", "false", 1), 400)
		post(f.adminKey, strings.Replace(string(body), v.Discard.Proof, strings.Repeat("a", 64), 1), 412)
		h, err := app.store.OutputHold(ctx, queued.ID, lease.AttemptID)
		if err != nil {
			t.Fatal(err)
		}
		held, code := app.openVerifiedVideoOutput(queued.ID, lease.AttemptID, h.MediaOutput)
		if code != "" {
			t.Fatal(code)
		}
		post(f.adminKey, string(body), 409)
		held.Close()
		if scenario == "interrupted" {
			if ok, e := app.store.WriteMetadata(ctx, h.Key(), "", h.Version); e != nil || !ok {
				t.Fatal(e)
			}
			if e := os.Remove(filepath.Join(cfg.DataDirectory, "media-outputs", name)); e != nil {
				t.Fatal(e)
			}
		}
		if !strings.Contains(post(f.adminKey, string(body), 200), `"released":64`) || !strings.Contains(post(f.adminKey, string(body), 200), `"released":0`) {
			t.Fatal("unexpected repeated release")
		}
		checkReleased("discarded")
	}
	if scenario == "discard" || scenario == "interrupted" {
		discard(false)
		return
	}
	assertRequest("POST", base+"/review", otherKey, `{"root_id":"test","decision":"approved"}`, 404, nil)
	assertRequest("POST", base+"/review", f.adminKey, `{"root_id":"test","decision":"approved"}`, 200, nil)
	detail = assertRequest("GET", base+"?root=test", f.adminKey, "", 200, nil)
	if !strings.Contains(string(detail), `"decision":"approved"`) {
		t.Fatalf("review result was not persisted: %s", detail)
	}
	assertRequest("POST", base+"/publish-placement", f.adminKey, `{"root_id":"test","placement_id":"unused"}`, 422, nil)
	var job store.Job
	if autoSave {
		jobs, err := app.store.ListJobs(ctx, "admin")
		if err != nil || len(jobs) != 1 || jobs[0].Kind != "media_place" {
			t.Fatal("automatic placement was not queued exactly once", jobs, err)
		}
		job = jobs[0]
	} else {
		if err := os.Mkdir(filepath.Join(f.root, "exports"), 0700); err != nil {
			t.Fatal(err)
		}
		out := assertRequest("POST", base+"/place", f.adminKey, `{"root_id":"test","directory":"exports"}`, 202, nil)
		if err := json.Unmarshal(out, &job); err != nil || job.ID == "" {
			t.Fatalf("placement receipt: %s", out)
		}
	}
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		job, err = app.store.GetJob(ctx, job.ID, "admin")
		if err != nil {
			t.Fatal(err)
		}
		if job.State == "succeeded" || job.State == "failed" {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if job.State != "succeeded" {
		t.Fatalf("placement job: %+v, result: %s", job, job.Result)
	}
	var result jobResult
	if err := json.Unmarshal(job.Result, &result); err != nil {
		t.Fatal(err)
	}
	if autoSave {
		if result.TargetPath != filepath.ToSlash(filepath.Join(dest, "secret-project-clip · NFM (1).mp4")) {
			t.Fatalf("expected a unique name in the configured directory: %s", job.Result)
		}
		existing, err := os.ReadFile(filepath.Join(f.root, dest, "secret-project-clip · NFM.mp4"))
		if err != nil || string(existing) != "existing output" {
			t.Fatalf("existing output changed: %q, %v", existing, err)
		}
	}
	content, err := os.ReadFile(filepath.Join(f.root, result.TargetPath))
	if err != nil || !bytes.Equal(content, payload) {
		t.Fatalf("saved output: %q, %v", content, err)
	}
	if strings.HasPrefix(scenario, "delete-") {
		if scenario == "delete-history" {
			discard(true)
		}
		preview := assertRequest("GET", base+"/delete-output?root=test", f.adminKey, "", 200, nil)
		var v savedDeletion
		if json.Unmarshal(preview, &v) != nil || v.Target != result.TargetPath || v.Proof == "" || (v.Staged == 0) != (scenario == "delete-history") {
			t.Fatal(string(preview))
		}
		req, _ := json.Marshal(map[string]any{"confirm": true, "root_id": "test", "proof": v.Proof, "attempt": v.Attempt, "expires_ms": v.Until})
		post := func(status int) { assertRequest("POST", base+"/delete-output", f.adminKey, string(req), status, nil) }
		target := filepath.Join(f.root, result.TargetPath)
		for _, invalid := range []map[string]any{
			{"confirm": false, "root_id": "test", "attempt": v.Attempt, "proof": v.Proof, "expires_ms": v.Until},
			{"confirm": true, "root_id": "test", "attempt": v.Attempt, "proof": v.Proof, "expires_ms": int64(1)},
		} {
			b, _ := json.Marshal(invalid)
			st, _, _ := f.request("POST", base+"/delete-output", f.adminKey, string(b), nil)
			if st != 400 && st != 412 {
				t.Fatalf("invalid confirmation status %d", st)
			}
			data, e := os.ReadFile(target)
			if e != nil || !bytes.Equal(data, payload) {
				t.Fatal("invalid confirmation changed saved file")
			}
		}
		if scenario == "delete-changed" {
			if err := os.WriteFile(target, []byte("keep"), 0600); err != nil {
				t.Fatal(err)
			}
			post(412)
			assertReserved(info.Size)
			if b, e := os.ReadFile(target); e != nil || string(b) != "keep" {
				t.Fatal("target changed")
			}
			return
		}
		post(200)
		post(200)
		if _, e := os.Stat(target); !os.IsNotExist(e) {
			t.Fatal("target not removed", e)
		}
		checkReleased("discarded")
		return
	}
	if scenario == "placed" {
		discard(true)
	} else if scenario == "auto" || scenario == "replaced" {
		h, e := app.store.OutputHold(ctx, queued.ID, lease.AttemptID)
		if e != nil || h.Saved == 0 || h.ApprovedAt == 0 || h.Placed == 0 {
			t.Fatal("missing approved receipt", h, e)
		}
		app.reclaimPage(ctx, 0, time.Now().UnixMilli())
		assertReserved(info.Size)
		stream, code := app.openVerifiedVideoOutput(queued.ID, lease.AttemptID, h.MediaOutput)
		if code != "" {
			t.Fatal(code)
		}
		app.reclaimPage(ctx, 0, future)
		assertReserved(info.Size)
		stream.Close()
		if scenario == "replaced" {
			target := filepath.Join(f.root, result.TargetPath)
			before, e := os.Stat(target)
			if e != nil {
				t.Fatal(e)
			}
			if err := os.WriteFile(target, []byte(strings.Repeat("x", 64)), 0600); err != nil {
				t.Fatal(err)
			}
			app.reclaimPage(ctx, 0, future)
			assertReserved(info.Size)
			// Even a byte-for-byte size match and a restored timestamp cannot
			// authorize cleanup if the independently saved copy is corrupt.
			if e = os.Chtimes(target, before.ModTime(), before.ModTime()); e != nil {
				t.Fatal(e)
			}
			app.reclaimPage(ctx, 0, future)
			assertReserved(info.Size)
			return
		}
		app.reclaimPage(ctx, 0, future)
		checkReleased("reclaimed")
	}
	if scenario != "" {
		if data, err := os.ReadFile(filepath.Join(f.root, result.TargetPath)); err != nil || !bytes.Equal(data, payload) {
			t.Fatal("placed copy changed", err)
		}
		return
	}
	if err := os.WriteFile(filepath.Join(f.root, secretName), append(clip, 'x'), 0600); err != nil {
		t.Fatal(err)
	}
	assertRequest("GET", base+"?root=test", f.adminKey, "", 409, nil)
	assertRequest("GET", preview, f.adminKey, "", 409, seek)

}
