//go:build linux

package server

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/a01lu01/nas-file-manager-server/internal/config"
	"github.com/a01lu01/nas-file-manager-server/internal/store"
)

func TestAutomaticMediaAssessmentWithLocalFFprobe(t *testing.T) {
	workerBin := os.Getenv("NFM_ASSESSMENT_WORKER")
	samples := os.Getenv("NFM_ASSESSMENT_FIXTURES")
	if workerBin == "" || samples == "" {
		t.Skip("requires a Worker binary and generated Linux media fixtures")
	}
	f := newFixture(t)
	f.http.Close()
	if err := f.app.Close(); err != nil {
		t.Fatal(err)
	}
	activeDir := filepath.Join(f.root, "recordings")
	if err := os.Mkdir(activeDir, 0700); err != nil {
		t.Fatal(err)
	}
	profileJSON := `{"encoder":"libx264","preset":"fast","crf":27,"threads":1,"max_fps":30}`
	hash := sha256.Sum256([]byte("frame-interval-selection-v1\n" + profileJSON))
	profile := config.MediaEncodingProfile{Name: "course-avc", Revision: hex.EncodeToString(hash[:])}
	cfg := f.cfg.Snapshot()
	cfg.Principals[2].Grants = nil
	cfg.MediaVerification = &config.MediaVerification{Workers: []config.MediaVerificationWorker{{PrincipalID: "worker", RootIDs: []string{"test"}}}}
	cfg.FileMonitoring = &config.FileMonitoring{QuietSeconds: 1, Roots: []config.MonitorRoot{{RootID: "test", Path: f.root,
		VideoRegistration: &config.VideoRegistration{}, AutomaticMedia: &config.AutomaticMedia{
			Directory: "recordings", MinBytes: 1, SkipBitrateBPS: 100_000_000, Profile: profile,
		},
	}}}
	cfg.FileMonitoring.Defaults()
	early := os.Getenv("NFM_TEST_EARLY") == "1"
	adaptive := os.Getenv("NFM_TEST_PACING") == "1"
	if early || adaptive {
		db, err := store.Open(cfg.DataDirectory)
		if err != nil {
			t.Fatal(err)
		}
		settings, _ := json.Marshal(config.Settings{MediaFilters: &config.MediaFilters{Plan: &config.MediaPlan{
			Global: config.MediaOptions{Early: &early}, Adaptive: adaptive, Ceiling: 12, Floor: 2, Busy: 1, Cool: 1,
		}}})
		ok, e := db.WriteSettings(t.Context(), "", string(settings))
		if e != nil || !ok {
			t.Fatal(ok, e)
		}
		if err = db.Close(); err != nil {
			t.Fatal(err)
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
	wait := func(ready func() bool) {
		t.Helper()
		for deadline := time.Now().Add(12 * time.Second); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
			if ready() {
				return
			}
		}
		t.Fatal("monitor condition not reached")
	}
	wait(func() bool { state, _ := app.monitor.Status("test"); return state.State == "watching" })

	var inputBytes int64
	write := func(directory, name string) {
		t.Helper()
		data, err := os.ReadFile(filepath.Join(samples, name))
		if err != nil {
			t.Fatal(err)
		}
		if early && name == "suitable.mp4" {
			padding := make([]byte, 6<<20)
			binary.BigEndian.PutUint32(padding, uint32(len(padding)))
			copy(padding[4:8], "free")
			if os.Getenv("NFM_EARLY_TAIL") == "1" {
				pos := bytes.Index(data, []byte("moov")) - 4
				if pos < 0 || pos < len(data)/2 {
					t.Fatal("need tail fixture")
				}
				data = append(append(append([]byte{}, data[:pos]...), padding...), data[pos:]...)
			} else {
				data = append(data, padding...)
			}
		}
		if err := os.WriteFile(filepath.Join(directory, name), data, 0600); err != nil {
			t.Fatal(err)
		}
		if directory == activeDir {
			inputBytes += int64(len(data))
		}
	}
	write(f.root, "suitable.mp4")
	write(activeDir, "suitable.mp4")
	write(activeDir, "high-fps.mp4")
	broken := []byte("incomplete container")
	if err := os.WriteFile(filepath.Join(activeDir, "invalid.mp4"), broken, 0600); err != nil {
		t.Fatal(err)
	}
	inputBytes += int64(len(broken))
	streaming, err := os.Create(filepath.Join(activeDir, "still-writing.mov"))
	if err != nil {
		t.Fatal(err)
	}
	defer streaming.Close()
	if _, err := streaming.WriteString("not a complete video"); err != nil {
		t.Fatal(err)
	}
	wait(func() bool {
		state, _ := app.monitor.Status("test")
		records, err := app.store.ListMonitorCandidates(t.Context(), "test", state.Revision, 0, "", 10)
		if err != nil {
			t.Fatal(err)
		}
		ready := 0
		for _, record := range records {
			if record.MediaReady {
				ready++
			}
		}
		return ready == 3
	})

	claim := func(value any) {
		t.Helper()
		data, _ := json.Marshal(value)
		status, body, _ := f.request("POST", "/api/v1/media-checks/claim", f.workerKey, string(data), nil)
		if status != 204 {
			t.Fatal(status, string(body))
		}
	}
	claim(map[string]any{"profiles": []config.MediaEncodingProfile{profile}})
	mismatch := profile
	mismatch.Revision = strings.Repeat("1", 64)
	claim(map[string]any{"profiles": []config.MediaEncodingProfile{mismatch}, "assessments": true})

	var lostReceipt atomic.Bool
	var bytesRead atomic.Int64
	var forbiddenPaths atomic.Int64
	handler := http.StripPrefix("/assessment", app)
	tls := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/report") && lostReceipt.CompareAndSwap(false, true):
			receipt := httptest.NewRecorder()
			handler.ServeHTTP(receipt, r)
			if receipt.Code != 200 {
				w.WriteHeader(receipt.Code)
				_, _ = w.Write(receipt.Body.Bytes())
				return
			}
			w.WriteHeader(http.StatusServiceUnavailable)
		case strings.HasSuffix(r.URL.Path, "/inputs/source"):
			if first, last, ok := parseMediaRange(r.Header.Get("Range"), 1<<30); ok {
				bytesRead.Add(last - first + 1)
			}
			handler.ServeHTTP(w, r)
		default:
			if strings.Contains(r.URL.Path, "/output") || strings.HasSuffix(r.URL.Path, "/inputs/candidate") {
				forbiddenPaths.Add(1)
			}
			handler.ServeHTTP(w, r)
		}
	}))
	defer tls.Close()
	root := filepath.Join(f.directory, "work")
	if err := os.Mkdir(root, 0700); err != nil {
		t.Fatal(err)
	}
	version, err := exec.Command("/usr/bin/ffprobe", "-version").Output()
	if err != nil {
		t.Fatal(err)
	}
	status, err := os.ReadFile("/proc/self/status")
	if err != nil {
		t.Fatal(err)
	}
	cpu := ""
	for line := range strings.SplitSeq(string(status), "\n") {
		if value, ok := strings.CutPrefix(line, "Cpus_allowed_list:"); ok {
			cpu = strings.FieldsFunc(strings.TrimSpace(value), func(r rune) bool { return r == '-' || r == ',' })[0]
			break
		}
	}
	settings, err := json.Marshal(map[string]any{"work_mount": "/data", "work_directory": root, "cpu_list": cpu, "decode_threads": 1,
		"tool_version": strings.Fields(string(version))[2], "encoding_profiles": map[string]json.RawMessage{profile.Name: []byte(profileJSON)}})
	if err != nil {
		t.Fatal(err)
	}
	configFile, certFile, keyFile := filepath.Join(f.directory, "worker.json"), filepath.Join(f.directory, "cert.pem"), filepath.Join(f.directory, "fixture.key")
	for name, data := range map[string][]byte{configFile: settings, certFile: pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: tls.Certificate().Raw}), keyFile: []byte(f.workerKey)} {
		if err := os.WriteFile(name, data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	run := func(failure bool) (string, string, string) {
		t.Helper()
		ctx, cancel := context.WithTimeout(t.Context(), 25*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, workerBin, "check-once", "-config", configFile)
		cmd.Env = []string{"NFM_SERVER_URL=" + tls.URL + "/assessment/", "NFM_API_KEY_FILE=" + keyFile,
			"SSL_CERT_FILE=" + certFile, "TMPDIR=" + f.directory, "LANG=C"}
		output, err := cmd.CombinedOutput()
		var result struct {
			Status, Outcome string
			ID              string `json:"check_id"`
		}
		if parse := json.Unmarshal(output, &result); parse != nil || (err != nil) != failure {
			t.Fatal(string(output), err, parse)
		}
		return result.Status, result.Outcome, result.ID
	}
	if state, _, _ := run(true); state != "stopped" {
		t.Fatal("lost first report receipt was not propagated", state)
	}
	outcomes := map[string]bool{}
	var saved int64
	for range 3 {
		state, outcome, id := run(false)
		if state != "report_recorded" {
			t.Fatal("Worker did not record assessment", state, outcome)
		}
		outcomes[outcome] = true
		if early && outcome == "skip" {
			job, err := app.store.AutomaticMediaCheck(t.Context(), "test", id)
			if err != nil || job.Report == nil || job.Report.Assessment == nil || !job.Report.Assessment.Partial {
				t.Fatal("expected a bounded decision", err)
			}
			a := job.Report.Assessment
			saved = a.Source.SizeBytes - a.RangeBytes
			if saved <= 0 || a.RangeRequests > 8 || a.RangeBytes > 4<<20 || a.Source.TransferSHA != "" {
				t.Fatal("partial evidence")
			}
			t.Logf("partial decision ranges=%d bytes=%d saved=%d", a.RangeRequests, a.RangeBytes, saved)
		}

		reports, err := filepath.Glob(filepath.Join(root, id, "*", "source.media"))
		if err != nil || (len(reports) == 1) != (outcome == "encode_recommended") {
			t.Fatal("recommended sources must retain the verified copy", outcome, reports, err)
		}
	}
	if state, _, _ := run(false); state != "no_task" || !outcomes["skip"] || !outcomes["encode_recommended"] || !outcomes["needs_review"] ||
		bytesRead.Load() != inputBytes-saved || forbiddenPaths.Load() != 0 || !lostReceipt.Load() {
		t.Fatal("automatic scope, replay or output isolation failed", state, outcomes, bytesRead.Load(), inputBytes, forbiddenPaths.Load())
	}
}

func TestAutomaticMediaEncodingReviewsVerifiedOutput(t *testing.T) {
	workerBin := os.Getenv("NFM_ASSESSMENT_WORKER")
	samples := os.Getenv("NFM_ASSESSMENT_FIXTURES")
	if workerBin == "" || samples == "" {
		t.Skip("requires a Worker binary and generated Linux media fixtures")
	}
	f := newFixture(t)
	f.http.Close()
	if err := f.app.Close(); err != nil {
		t.Fatal(err)
	}
	active := filepath.Join(f.root, "recordings")
	work := filepath.Join(f.directory, "worker")
	for _, dir := range []string{active, work} {
		if err := os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	managed := os.Getenv("NFM_MANAGED_AUTO") == "1"
	mode, command := "legacy", "check-once"
	if managed {
		mode, command = "managed", "run"
	}
	const profileJSON = `{"encoder":"libx264","preset":"fast","crf":27,"threads":1,"max_fps":30}`
	digest := sha256.Sum256([]byte("frame-interval-selection-v1\n" + profileJSON))
	profile := config.MediaEncodingProfile{Name: "course-avc", Revision: hex.EncodeToString(digest[:])}
	cfg := f.cfg.Snapshot()
	cfg.PublicURL = "https://test.example/"
	cfg.Principals[0].Grants = []config.Grant{{RootID: "test", Permissions: []string{"list", "read", config.VideoShare}}}
	cfg.Principals[1].Grants = []config.Grant{{RootID: "test", Permissions: []string{"list", "read", "upload", "jobs", config.VideoManage, config.VideoShare}}}
	cfg.Principals[2].Grants = nil
	cfg.VideoSharing = &config.VideoSharing{RootIDs: []string{"test"}}
	cfg.MediaVerification = &config.MediaVerification{Workers: []config.MediaVerificationWorker{{NodeProtocol: mode, PrincipalID: "worker", RootIDs: []string{"test"}}},
		OutputStorage: &config.MediaOutputStorage{CapacityBytes: 256 << 20, ReserveBytes: 1 << 20}}
	cfg.FileMonitoring = &config.FileMonitoring{QuietSeconds: 1, Roots: []config.MonitorRoot{{RootID: "test", Path: f.root,
		VideoRegistration: &config.VideoRegistration{}, AutomaticMedia: &config.AutomaticMedia{
			Directory: "recordings", MinBytes: 1, SkipBitrateBPS: 100_000_000, Dispatch: "automatic", Profile: profile,
		}}}}
	cfg.FileMonitoring.Defaults()
	variant := os.Getenv("NFM_TEST_LARGE_RECORDING")
	large := variant == "1" || variant == "gib"
	autoSave := os.Getenv("NFM_TEST_AUTO_SAVE") == "1"
	fixtureBytes := 129 << 20
	if variant == "gib" {
		fixtureBytes = 1 << 30
	}
	if large || autoSave {
		filters := config.MediaFilters{}
		if autoSave {
			filters.Plan = &config.MediaPlan{Global: config.MediaOptions{AutoSaveSource: &autoSave}}
		}
		if large {
			cfg.FileMonitoring.Roots[0].AutomaticMedia.MaxBytes = 128 << 20
			filters.Roots = map[string]config.MediaFilter{"test": {MaxBytes: new(int64(fixtureBytes))}}
			if autoSave {
				filters.Plan.Global.Size = &config.MediaFilter{MaxBytes: new(int64(fixtureBytes))}
			}
		}
		db, err := store.Open(cfg.DataDirectory)
		if err != nil {
			t.Fatal(err)
		}
		settings, _ := json.Marshal(config.Settings{MediaFilters: &filters})
		ok, err := db.WriteSettings(t.Context(), "", string(settings))
		if err != nil || !ok {
			t.Fatal(ok, err)
		}
		if err = db.Close(); err != nil {
			t.Fatal(err)
		}
	}
	app, err := New(cfg, "")
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	tls := httptest.NewTLSServer(app)
	defer tls.Close()
	f.app, f.http = app, tls

	wait := func(check func() bool) {
		t.Helper()
		deadline := time.Now().Add(12 * time.Second)
		for time.Now().Before(deadline) {
			if check() {
				return
			}
			time.Sleep(50 * time.Millisecond)
		}
		t.Fatal("monitor condition not reached")
	}
	wait(func() bool { state, _ := app.monitor.Status("test"); return state.State == "watching" })
	source, err := os.ReadFile(filepath.Join(samples, "high-fps.mp4"))
	if err != nil {
		t.Fatal(err)
	}
	if large {
		// Keep the same decodable frames. A valid ISO BMFF free box exercises
		// real transfer, quotas and readback without simulating course duration.
		if len(source)+8 >= fixtureBytes {
			t.Fatal("fixture too large")
		}
		size := fixtureBytes - len(source)
		source = binary.BigEndian.AppendUint32(source, uint32(size))
		source = append(source, "free"...)
	}
	const filename = "recordings/high-fps.mp4"
	target := filepath.Join(f.root, filename)
	// Extend the final box on the same descriptor before closing it. A
	// separate truncate after close invalidates the monitor's write evidence.
	upload, err := os.OpenFile(target+".uploading", os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = upload.Write(source); err == nil && large {
		err = upload.Truncate(int64(fixtureBytes))
	}
	closeErr := upload.Close()
	if err != nil || closeErr != nil {
		t.Fatal(err, closeErr)
	}
	originalSum := fixtureDigest(t, target+".uploading")
	started := time.Now()
	if err := os.Rename(target+".uploading", target); err != nil {
		t.Fatal(err)
	}
	wait(func() bool {
		state, _ := app.monitor.Status("test")
		records, err := app.store.ListMonitorCandidates(t.Context(), "test", state.Revision, 0, "", 10)
		if err != nil {
			t.Fatal(err)
		}
		return len(records) == 1 && records[0].MediaReady
	})
	const history = "/api/v1/admin/media-center/history"
	var estimate store.MediaEstimate
	code, body, _ := f.request("POST", history, f.adminKey, `{"action":"preview","root":"test","directory":"recordings"}`, nil)
	if code != 200 || json.Unmarshal(body, &estimate) != nil || estimate.Count != 1 || estimate.Bytes < 1 || estimate.Proof == "" {
		t.Fatal("scope preview", code, string(body))
	}
	if large && estimate.Bytes != int64(fixtureBytes) {
		t.Fatal(estimate.Bytes)
	}
	toolsVersion, err := exec.Command("/usr/bin/ffprobe", "-version").Output()
	if err != nil {
		t.Fatal(err)
	}
	status, err := os.ReadFile("/proc/self/status")
	if err != nil {
		t.Fatal(err)
	}
	cpu := ""
	for line := range strings.SplitSeq(string(status), "\n") {
		if value, ok := strings.CutPrefix(line, "Cpus_allowed_list:"); ok {
			cpu = strings.FieldsFunc(strings.TrimSpace(value), func(r rune) bool { return r == '-' || r == ',' })[0]
			break
		}
	}
	if cpu == "" {
		t.Fatal("unable to select a test CPU")
	}
	if managed {
		p := nodePreset{MediaEncodingProfile: profile}
		if json.Unmarshal([]byte(profileJSON), &p.Settings) != nil {
			t.Fatal("profile")
		}
		nodeCall(t, f, centerURL, f.adminKey, mediaChange{Op: "preset", Revision: "initial", Profile: p}, 200, nil)
	}
	settings, _ := json.Marshal(map[string]any{"node_protocol": mode, "work_mount": "/data", "work_directory": work, "cpu_list": cpu, "decode_threads": 1,
		"tool_version": strings.Fields(string(toolsVersion))[2], "encoding_profiles": map[string]json.RawMessage{profile.Name: []byte(profileJSON)}})
	cfgFile, certFile, keyFile := filepath.Join(f.directory, "worker.json"), filepath.Join(f.directory, "cert.pem"), filepath.Join(f.directory, "fixture.key")
	for name, data := range map[string][]byte{cfgFile: settings, certFile: pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: tls.Certificate().Raw}), keyFile: []byte(f.workerKey)} {
		if err := os.WriteFile(name, data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	ctx, cancel := context.WithTimeout(t.Context(), 220*time.Second)
	defer cancel()
	check := exec.CommandContext(ctx, workerBin, command, "-config", cfgFile)
	check.Env = []string{"NFM_SERVER_URL=" + tls.URL, "NFM_API_KEY_FILE=" + keyFile, "SSL_CERT_FILE=" + certFile, "TMPDIR=" + f.directory, "LANG=C"}
	if managed {
		var log bytes.Buffer
		check.Stdout = &log
		check.Stderr = &log
		if err := check.Start(); err != nil {
			t.Fatal(err)
		}
		for ctx.Err() == nil {
			tasks, err := app.store.MediaQueue(t.Context(), "")
			if err != nil || len(tasks) > 0 && tasks[0].State == "reported" {
				break
			}
			time.Sleep(200 * time.Millisecond)
		}
		expired := ctx.Err() != nil
		cancel()
		_ = check.Wait()
		if expired {
			t.Fatalf("managed automatic timeout: %s", log.String())
		}
	} else if data, err := check.CombinedOutput(); err != nil || !strings.Contains(string(data), `"status":"report_recorded"`) {
		t.Fatal(string(data), err)
	}

	code, body, _ = f.request("GET", "/api/v1/media-tasks?root=test", f.adminKey, "", nil)
	var tasks struct{ Items []automaticMediaView }
	if code != 200 || json.Unmarshal(body, &tasks) != nil || len(tasks.Items) != 1 {
		t.Fatal(code, string(body))
	}
	result := tasks.Items[0]
	if large {
		t.Logf("large fixture bytes=%d output=%d elapsed=%s", result.SourceBytes, result.OutputBytes, time.Since(started))
		if result.SourceBytes != int64(fixtureBytes) {
			t.Fatal("unexpected source size")
		}
	}
	if result.Kind != store.MediaKindEncode || result.Path != filename || !result.CanApprove || result.OutputBytes == 0 || result.Decision != "" {
		t.Fatal(result)
	}
	queue, err := app.store.MediaQueue(t.Context(), result.ID)
	if err != nil || len(queue) != 1 || queue[0].Kind != "automatic_encoding" {
		t.Fatal("automatic work classified incorrectly", queue, err)
	}
	if os.Getenv("NFM_EXPECT_EXECUTION") == "1" && queue[0].Backend != "cpu" || !managed && queue[0].Backend != "" {
		t.Fatal("unexpected execution metadata", queue[0].Backend)
	}
	reported, err := app.store.AutomaticMediaCheck(t.Context(), "test", result.ID)
	if err != nil || reported.Report == nil || reported.Report.Evidence.Source.VideoFrames != 240 ||
		reported.Report.Evidence.Candidate.VideoFrames != 120 {
		t.Fatal("frame-rate limit was not applied", reported.Report, err)
	}
	base := "/api/v1/media-tasks/" + result.ID
	headers := map[string]string{"Range": "bytes=0-31"}
	if code, _, _ := f.request("GET", base+"/preview?root=test", f.key, "", headers); code != 403 {
		t.Fatal(code)
	}
	code, body, h := f.request("GET", base+"/preview?root=test", f.adminKey, "", headers)
	if code != 206 || len(body) != 32 || h.Get("Content-Type") != "video/mp4" || string(body[4:8]) != "ftyp" {
		t.Fatal(code, string(body), h)
	}
	for _, decision := range []struct {
		action string
		status int
	}{{"approved", 200}, {"approved", 200}, {"rework", 409}} {
		raw, _ := json.Marshal(map[string]string{"root_id": "test", "decision": decision.action})
		if code, data, _ := f.request("POST", base+"/review", f.adminKey, string(raw), nil); code != decision.status {
			t.Fatal(code, string(data))
		}
	}
	version, err := app.roots["test"].Stat(filename)
	if err != nil {
		t.Fatal(err)
	}
	fileInput, _ := json.Marshal(fileShareInput{Root: "test", Kind: "video", Path: filename, Version: version.Version})
	code, body, _ = f.request("POST", "/api/v1/files/share", f.adminKey, string(fileInput), nil)
	var opened fileShareResult
	if code != 201 || json.Unmarshal(body, &opened) != nil || opened.VideoID == "" {
		t.Fatal(code, string(body))
	}
	out, err := app.store.GetVideo(t.Context(), "test", opened.VideoID)
	if err != nil {
		t.Fatal(err)
	}
	next, _, err := app.store.PublicationCandidate(t.Context(), "admin", out)
	if err != nil || next.ID != result.ID {
		t.Fatal(next.ID, err)
	}
	selected, _ := json.Marshal(fileShareInput{Root: "test", Kind: "video", Path: filename, Version: version.Version,
		VideoID: opened.VideoID, Revision: out.MappingRevision, CheckID: result.ID})
	code, body, _ = f.request("POST", "/api/v1/files/share", f.adminKey, string(selected), nil)
	var replacement fileShareResult
	if code != 201 || json.Unmarshal(body, &replacement) != nil || replacement.URL != opened.URL {
		t.Fatal(code, string(body))
	}
	link, err := url.Parse(replacement.URL)
	if err != nil {
		t.Fatal(err)
	}
	code, _, h = f.request("HEAD", link.RequestURI(), "", "", nil)
	if code != 200 || h.Get("X-NFM-Playback") == "" {
		t.Fatal(code, h)
	}
	code, body, _ = f.request("GET", h.Get("X-NFM-Playback"), "", "", headers)
	if code != 206 || len(body) != 32 || string(body[4:8]) != "ftyp" {
		t.Fatal(code, string(body))
	}
	if fixtureDigest(t, target) != originalSum {
		t.Fatal("original changed")
	}
	code, body, _ = f.request("GET", "/api/v1/admin/media-center/storage", f.adminKey, "", nil)
	var plan struct {
		Items []outputPlan `json:"items"`
	}
	if code != 200 || json.Unmarshal(body, &plan) != nil || len(plan.Items) != 1 || plan.Items[0].Reason != "published" || plan.Items[0].Proof != "" {
		t.Fatal("published output should be protected", code, string(body))
	}

	t.Run("place_and_publish", func(t *testing.T) {
		checkPlacedRecording(t, f, base, opened, string(fileInput), filename, originalSum, result, autoSave)
	})
}

// Verify a real Worker output through the file jobs used by the media center.
// A private preview alone cannot establish playback rights after source removal.
func checkPlacedRecording(t *testing.T, f *fixture, base string, first fileShareResult, fileInput, filename string, src [sha256.Size]byte, resultTask automaticMediaView, autoSave bool) {
	code, data, _ := f.request("POST", "/api/v1/files/share", f.key, fileInput, nil)
	var other fileShareResult
	if code != 201 || json.Unmarshal(data, &other) != nil || other.VideoID != first.VideoID || other.URL == "" || other.URL == first.URL {
		t.Fatal("independent application share", code, string(data))
	}
	const placement = `{"root_id":"test","directory":"recordings","retain_hours":0}`
	var job store.Job
	owner := "admin"
	if autoSave {
		if resultTask.Placement == nil {
			t.Fatal("verified output has no visible automatic save", resultTask)
		}
		owner = store.AutomaticPlacementOwner
		var err error
		job, err = f.app.store.GetJob(t.Context(), resultTask.Placement.ID, owner)
		if err != nil {
			t.Fatal("automatic save is not owned by the server", err)
		}
		if code, data, _ := f.request("POST", base+"/place", f.adminKey, placement, nil); code != 409 {
			t.Fatal("manual submission would duplicate the automatic save", code, string(data))
		}
	} else {
		for _, want := range []int{202, 200} {
			code, data, _ = f.request("POST", base+"/place", f.adminKey, placement, nil)
			var submitted store.Job
			if code != want || json.Unmarshal(data, &submitted) != nil || submitted.ID == "" || job.ID != "" && submitted.ID != job.ID {
				t.Fatal("placement retry", code, string(data))
			}
			job = submitted
		}
	}
	deadline := time.Now().Add(15 * time.Second)
	for job.State == "queued" || job.State == "running" {
		if time.Now().After(deadline) {
			t.Fatal("placement timeout")
		}
		time.Sleep(50 * time.Millisecond)
		var err error
		job, err = f.app.store.GetJob(t.Context(), job.ID, owner)
		if err != nil {
			t.Fatal(err)
		}
	}
	_, result, ok := mediaPlacementReceipt(job)
	if !ok || result.TargetPath == filename || filepath.Dir(result.TargetPath) != "recordings" {
		t.Fatal("invalid placement", job.State, string(job.Result))
	}
	placed, err := os.ReadFile(filepath.Join(f.root, result.TargetPath))
	if err != nil || len(placed) < 64 || sha256.Sum256(placed) == src {
		t.Fatal("missing output", err)
	}
	request, _ := json.Marshal(map[string]string{"root_id": "test", "placement_id": job.ID})
	code, data, _ = f.request("POST", base+"/publish-placement", f.adminKey, string(request), nil)
	var published struct {
		Published bool   `json:"published"`
		ID        string `json:"video_id"`
		Cleanup   string `json:"cleanup_job_id"`
	}
	if code != 200 || json.Unmarshal(data, &published) != nil || !published.Published || published.ID != first.VideoID || published.Cleanup != "" {
		t.Fatal("placement publication", code, string(data))
	}
	// Only the generated private copy is eligible after the retention period.
	holds, err := f.app.store.OutputHolds(t.Context(), 0, 10, 0)
	if err != nil || len(holds) != 1 || holds[0].Target != result.TargetPath {
		t.Fatal("placement accounting", holds, err)
	}
	h := holds[0]
	auth := requestAuth{principal: f.cfg.Principals[1]}
	if p := f.app.outputPlan(t.Context(), auth, h, time.Now().UnixMilli()); p.Reason != "retained" || p.Proof != "" {
		t.Fatal(p)
	}
	future := time.Now().Add(48 * time.Hour).UnixMilli()
	p := f.app.outputPlan(t.Context(), auth, h, future)
	if p.Reason != "placed" || p.Proof == "" {
		t.Fatal("no eligible placement", p)
	}
	f.app.playbackGate.RLock()
	blocked := f.app.executeReclaim(t.Context(), h, p, future)
	f.app.playbackGate.RUnlock()
	if blocked != store.ErrConflict {
		t.Fatal("playback failed to fence cleanup", blocked)
	}
	if err := f.app.executeReclaim(t.Context(), h, p, future); err != nil {
		t.Fatal(err)
	}
	if u, err := f.app.store.OutputUsage(t.Context()); err != nil || u.Reserved != 0 {
		t.Fatal(u, err)
	}
	original := filepath.Join(f.root, filename)
	if fixtureDigest(t, original) != src {
		t.Fatal("source changed during publication")
	}
	// Move only this generated fixture out of the share, without enabling cleanup.
	if err := os.Rename(original, filepath.Join(t.TempDir(), "retained.mp4")); err != nil {
		t.Fatal(err)
	}
	for _, link := range []fileShareResult{first, other} {
		u, err := url.Parse(link.URL)
		if err != nil {
			t.Fatal(err)
		}
		status, _, h := f.request("HEAD", u.RequestURI(), "", "", nil)
		stream := h.Get("X-NFM-Playback")
		if status != 200 || stream == "" {
			t.Fatal("old share did not resolve to the placed recording", status)
		}
		status, buf, _ := f.request("GET", stream, "", "", map[string]string{"Range": "bytes=32-63"})
		if status != 206 || !bytes.Equal(buf, placed[32:64]) {
			t.Fatal("placed recording range mismatch", status)
		}
	}
}

func fixtureDigest(t *testing.T, name string) (digest [sha256.Size]byte) {
	t.Helper()
	f, err := os.Open(name)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	sum := sha256.New()
	if _, err = io.Copy(sum, f); err != nil {
		t.Fatal(err)
	}
	copy(digest[:], sum.Sum(nil))
	return
}
