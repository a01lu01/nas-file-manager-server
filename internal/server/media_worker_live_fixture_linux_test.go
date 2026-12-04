package server

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/a01lu01/nas-file-manager-server/internal/config"
	"github.com/a01lu01/nas-file-manager-server/internal/monitor"
	"github.com/a01lu01/nas-file-manager-server/internal/store"
)

func TestMediaWorkerWithLiveReadOnlyFixture(t *testing.T) {
	workerBin, mediaDir := os.Getenv("NFM_WORKER_INTEROP_BIN"), os.Getenv("NFM_WORKER_FIXTURE_DIR")
	if workerBin == "" || mediaDir == "" {
		t.Skip("standalone media worker and generated HDD fixtures required")
	}
	f := newFixture(t)
	cfg := f.cfg.Snapshot()
	cfg.Principals[1].Grants = []config.Grant{{RootID: "test", Permissions: []string{"read", "list", config.VideoManage}}}
	cfg.Principals[2].Grants = nil
	f.app.setCredentials(cfg.Principals)
	f.app.config.MediaVerification = &config.MediaVerification{Workers: []config.MediaVerificationWorker{
		{PrincipalID: "worker", RootIDs: []string{"test"}},
	}}
	f.app.config.MediaVerification.OutputStorage = &config.MediaOutputStorage{CapacityBytes: 128 << 20, ReserveBytes: 1 << 20}
	output, err := openMediaOutputStorage(f.cfg.DataDirectory)
	if err != nil {
		t.Fatal(err)
	}
	f.app.mediaOutput = output
	f.app.mediaReaders = make(chan struct{}, 1)
	policy := &config.FileMonitoring{Roots: []config.MonitorRoot{{RootID: "test", Path: f.root}}, QuietSeconds: 1}
	policy.Defaults()
	f.app.monitor.Close()
	controller, err := monitor.New(policy, f.app.store)
	if err != nil {
		t.Fatal(err)
	}
	f.app.monitor = controller
	wait := func(ready func() bool) {
		t.Helper()
		for timeout := time.Now().Add(10 * time.Second); time.Now().Before(timeout); time.Sleep(50 * time.Millisecond) {
			if ready() {
				return
			}
		}
		t.Fatal("fixture monitor timed out")
	}
	wait(func() bool { state, _ := controller.Status("test"); return state.State == "watching" })
	files := map[string]string{"原片样例.mov": "source.mov", "压缩样例.mp4": "same-node.mp4"}
	sums := map[string]string{}
	var bytesCopied int64
	for name, sample := range files {
		source, err := os.Open(filepath.Join(mediaDir, sample))
		if err != nil {
			t.Fatal(err)
		}
		dst, err := os.OpenFile(filepath.Join(f.root, name), os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0o600)
		if err != nil {
			source.Close()
			t.Fatal(err)
		}
		hash := sha256.New()
		count, err := io.Copy(io.MultiWriter(dst, hash), source)
		source.Close()
		if closeErr := dst.Close(); closeErr != nil || err != nil {
			t.Fatal(closeErr, err)
		}
		sums[name] = fmt.Sprintf("%x", hash.Sum(nil))
		bytesCopied += count
	}
	request := func(method, route, key string, input any, expected int, headers map[string]string) []byte {
		t.Helper()
		body := ""
		if input != nil {
			raw, err := json.Marshal(input)
			if err != nil {
				t.Fatal(err)
			}
			body = string(raw)
		}
		code, result, _ := f.request(method, "/api/v1/"+route, key, body, headers)
		if code != expected {
			t.Fatalf("%s got %d expected %d: %s", route, code, expected, result)
		}
		return result
	}
	items := map[string]candidateView{}
	wait(func() bool {
		var page struct{ Candidates []candidateView }
		if err := json.Unmarshal(request("GET", "file-monitoring/candidates?root=test", f.key, nil, 200, nil), &page); err != nil {
			t.Fatal(err)
		}
		for _, item := range page.Candidates {
			if item.InspectionReady {
				if _, ok := files[item.Path]; ok {
					items[item.Path] = item
				}
			}
		}
		return len(items) == 2
	})
	source := items["原片样例.mov"]
	candidate := items["压缩样例.mp4"]
	for _, item := range items {
		request("POST", "file-monitoring/candidates/"+item.ID+"/inspect", f.key, map[string]any{
			"root_id": "test", "version": item.Version,
		}, 200, nil)
	}
	var registered struct {
		ID string `json:"video_id"`
	}
	if err := json.Unmarshal(request("POST", "videos", f.key, map[string]any{
		"root_id": "test", "candidate_id": source.ID, "version": source.Version,
	}, 201, nil), &registered); err != nil || registered.ID == "" {
		t.Fatal(registered, err)
	}
	var video videoView
	if err := json.Unmarshal(request("GET", "videos/"+registered.ID+"?root=test", f.adminKey, nil, 200, nil), &video); err != nil {
		t.Fatal(err)
	}
	replacementRoute := "videos/" + video.ID + "/replacement"
	var proposed replacementDetail
	if err := json.Unmarshal(request("POST", replacementRoute, f.adminKey, map[string]any{
		"root_id": "test", "candidate_id": candidate.ID, "version": candidate.Version,
		"mapping_revision": video.MappingRevision, "confirmed": true,
	}, 201, nil), &proposed); err != nil || proposed.Replacement == nil {
		t.Fatal(proposed, err)
	}
	var check mediaCheckView
	if err := json.Unmarshal(request("POST", replacementRoute+"/checks", f.adminKey, map[string]any{
		"root_id": "test", "replacement_id": proposed.Replacement.ID, "mapping_revision": video.MappingRevision,
	}, 201, map[string]string{"Idempotency-Key": "worker-hdd-interop"}), &check); err != nil {
		t.Fatal(err)
	}
	var loseReceipt atomic.Bool
	loseReceipt.Store(true)
	var loseUploadReceipt, uploadReceiptLost atomic.Bool
	var readBackBytes atomic.Int64
	handler := http.StripPrefix("/nfm-dev", f.app)
	tls := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/nfm-dev/api/v1/media-checks/"+check.ID+"/report" && loseReceipt.CompareAndSwap(true, false) {
			receipt := httptest.NewRecorder()
			handler.ServeHTTP(receipt, r)
			if receipt.Code == http.StatusOK {
				w.WriteHeader(http.StatusServiceUnavailable)
				return
			}
			w.WriteHeader(receipt.Code)
			w.Write(receipt.Body.Bytes())
			return
		}
		if strings.HasSuffix(r.URL.Path, "/output/content") {
			if r.Method == http.MethodPut && loseUploadReceipt.CompareAndSwap(true, false) {
				receipt := httptest.NewRecorder()
				handler.ServeHTTP(receipt, r)
				if receipt.Code == http.StatusOK {
					uploadReceiptLost.Store(true)
					w.WriteHeader(http.StatusServiceUnavailable)
					return
				}
				w.WriteHeader(receipt.Code)
				w.Write(receipt.Body.Bytes())
				return
			}
			if r.Method == http.MethodGet {
				if first, last, ok := parseMediaRange(r.Header.Get("Range"), 128<<20); ok {
					readBackBytes.Add(last - first + 1)
				}
			}
		}
		handler.ServeHTTP(w, r)
	}))
	defer tls.Close()
	root := filepath.Join(f.directory, "worker")
	if err := os.Mkdir(root, 0700); err != nil {
		t.Fatal(err)
	}
	configFile := filepath.Join(f.directory, "worker-config.json")
	profileBytes := []byte(`{"encoder":"libx264","preset":"fast","crf":24,"threads":18}`)
	profile := store.MediaEncodingProfile{Name: "fixture-avc", Revision: fmt.Sprintf("%x", sha256.Sum256(profileBytes))}
	configJSON, _ := json.Marshal(map[string]any{"work_mount": "/data", "work_directory": root,
		"tool_version": "6.1.1-3ubuntu5", "cpu_list": "0-17,40-57", "decode_threads": 18,
		"encoding_profiles": map[string]json.RawMessage{profile.Name: profileBytes}})
	certPath := filepath.Join(f.directory, "fixture-certificate.pem")
	cert := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: tls.Certificate().Raw})
	keyPath := filepath.Join(f.directory, "fixture-worker.key")
	for path, content := range map[string][]byte{configFile: configJSON, certPath: cert, keyPath: []byte(f.workerKey)} {
		if err := os.WriteFile(path, content, 0600); err != nil {
			t.Fatal(err)
		}
	}
	run := func(want string, failed bool) []byte {
		t.Helper()
		ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
		defer cancel()
		cmd := exec.CommandContext(ctx, workerBin, "check-once", "-config", configFile)
		cmd.Env = []string{"NFM_SERVER_URL=" + tls.URL + "/nfm-dev/", "NFM_API_KEY_FILE=" + keyPath,
			"SSL_CERT_FILE=" + certPath, "TMPDIR=" + f.directory, "LANG=C"}
		data, err := cmd.CombinedOutput()
		if (err != nil) != failed || !bytes.Contains(data, []byte(`"status":"`+want+`"`)) {
			t.Fatal(string(data), err)
		}
		return data
	}
	start := time.Now()
	run("stopped", true)
	getCheck := func() mediaCheckView {
		t.Helper()
		var value struct{ Check mediaCheckView }
		if err := json.Unmarshal(request("GET", replacementRoute+"/checks?root=test", f.adminKey, nil, 200, nil), &value); err != nil {
			t.Fatal(err)
		}
		if value.Check.ID != check.ID || value.Check.State != "reported" || value.Check.Report == nil || value.Check.Report.Outcome != "decoded" {
			t.Fatal(value)
		}
		return value.Check
	}
	saved := getCheck()
	run("report_recorded", false)
	if repeated := getCheck(); repeated.Report.ReceivedMS != saved.Report.ReceivedMS {
		t.Fatal("retried receipt changed archived report")
	}
	elapsed := time.Since(start)
	report, err := os.ReadFile(filepath.Join(root, check.ID, "latest-report.json"))
	if err != nil {
		t.Fatal(err)
	}
	type inputSummary struct {
		File struct {
			Transfer string `json:"transfer_sha256"`
			Local    string `json:"disk_sha256"`
		}
		Media struct {
			Frames int   `json:"decoded_video_frames"`
			Tracks []int `json:"decoded_track_indexes"`
		}
	}
	var summary struct {
		Observations      []string
		Source, Candidate inputSummary
	}
	if err := json.Unmarshal(report, &summary); err != nil {
		t.Fatal(err)
	}
	for name, item := range map[string]inputSummary{"原片样例.mov": summary.Source, "压缩样例.mp4": summary.Candidate} {
		if item.File.Transfer != sums[name] || item.File.Local != sums[name] ||
			item.Media.Frames != 540 || len(item.Media.Tracks) != 2 || len(summary.Observations) != 0 {
			t.Fatal(name, item, summary.Observations)
		}
	}
	if strings.Contains(string(report), f.workerKey) || strings.Contains(string(report), mediaDir) {
		t.Fatal("local report exposed a credential or fixture path")
	}
	if state := request("GET", replacementRoute+"?root=test", f.adminKey, nil, 200, nil); !bytes.Contains(state, []byte(`"state":"pending_media_check"`)) {
		t.Fatal("read-only worker changed replacement decision")
	}
	request("POST", replacementRoute+"/checks/"+check.ID+"/cancel", f.adminKey, map[string]string{"root_id": "test"}, 200, nil)
	if empty := run("no_task", false); !bytes.Contains(empty, []byte(`"retry_after_seconds":30`)) {
		t.Fatal(string(empty))
	}
	t.Logf("real HTTPS routes, %d bytes, 2×540 frames with audio, durable report with lost-receipt recovery in %.3fs", bytesCopied, elapsed.Seconds())

	request("POST", replacementRoute+"/keep", f.adminKey, map[string]any{
		"root_id": "test", "replacement_id": proposed.Replacement.ID, "mapping_revision": video.MappingRevision,
	}, 200, nil)
	encodeRoute := "videos/" + video.ID + "/encoding/checks"
	encodeBody := map[string]any{"root_id": "test", "mapping_revision": video.MappingRevision, "profile": profile}
	request("POST", encodeRoute, f.key, encodeBody, 403, map[string]string{"Idempotency-Key": "encode-hdd-fixture"})
	var encoding mediaCheckView
	if err := json.Unmarshal(request("POST", encodeRoute, f.adminKey, encodeBody, 201,
		map[string]string{"Idempotency-Key": "encode-hdd-fixture"}), &encoding); err != nil || encoding.Profile != profile {
		t.Fatal(encoding, err)
	}
	request("POST", "media-checks/claim", f.workerKey, map[string]any{}, 204, nil)
	wrongProfile := profile
	wrongProfile.Revision = strings.Repeat("e", 64)
	request("POST", "media-checks/claim", f.workerKey, map[string]any{"profiles": []store.MediaEncodingProfile{wrongProfile}}, 204, nil)
	loseUploadReceipt.Store(true)
	start = time.Now()
	run("report_recorded", false)
	report, err = os.ReadFile(filepath.Join(root, encoding.ID, "latest-report.json"))
	if err != nil {
		t.Fatal(err)
	}
	var encoded struct {
		AttemptID string `json:"attempt_id"`
		Candidate inputSummary
	}
	if err := json.Unmarshal(report, &encoded); err != nil {
		t.Fatal(err)
	}
	processed, err := f.app.store.MediaReportAttempt(t.Context(), encoding.ID, "worker", encoded.AttemptID, time.Now().UnixMilli())
	if err != nil || processed.State != "reported" || processed.Report == nil || processed.Report.Outcome != "decoded" {
		t.Fatal(processed, err)
	}
	record, err := f.app.store.GetMediaOutput(t.Context(), processed)
	if err != nil || record.State != "verified" || record.Offset != record.SizeBytes || record.SHA256 != encoded.Candidate.File.Transfer ||
		record.SHA256 != encoded.Candidate.File.Local || encoded.Candidate.Media.Frames != 540 ||
		record.SizeBytes != readBackBytes.Load() || !uploadReceiptLost.Load() {
		t.Fatal(record, encoded, readBackBytes.Load(), uploadReceiptLost.Load(), err)
	}
	if bytes, err := os.ReadFile(filepath.Join(output.Config.Path, (mediaOutputAccess{check: processed}).name())); err != nil ||
		fmt.Sprintf("%x", sha256.Sum256(bytes)) != record.SHA256 {
		t.Fatal("archived blob differs from the worker readback", err)
	}
	original, err := os.ReadFile(filepath.Join(f.root, "原片样例.mov"))
	if err != nil || fmt.Sprintf("%x", sha256.Sum256(original)) != sums["原片样例.mov"] {
		t.Fatal("the original changed", err)
	}
	if state := request("GET", "videos/"+video.ID+"?root=test", f.adminKey, nil, 200, nil); bytes.Contains(state, []byte(`"published":true`)) {
		t.Fatal("private storage must not publish the output")
	}
	t.Logf("output staging with lost offset acknowledgement, %d bytes written and read back, SHA-256 matches in %.3fs",
		record.SizeBytes, time.Since(start).Seconds())
}
