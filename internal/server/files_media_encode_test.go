package server

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/a01lu01/nas-file-manager-server/internal/config"
	"github.com/a01lu01/nas-file-manager-server/internal/store"
)

func TestFileMediaEncodeQueueSummaryPreferredClaimAndVoluntaryYield(t *testing.T) {
	f := newFixture(t)
	f.http.Close()
	if err := f.app.Close(); err != nil {
		t.Fatal(err)
	}
	cfg := f.cfg.Snapshot()
	cfg.Principals[1].Grants = []config.Grant{{RootID: "test", Permissions: []string{"list", "read", config.VideoManage, config.VideoShare}}}
	cfg.Principals[2].Grants = nil
	cfg.FileMonitoring = &config.FileMonitoring{
		Roots:        []config.MonitorRoot{{RootID: "test", OnDemand: true}},
		QuietSeconds: 1,
	}
	cfg.FileMonitoring.Defaults()
	cfg.MediaVerification = &config.MediaVerification{
		Workers:       []config.MediaVerificationWorker{{PrincipalID: "worker", RootIDs: []string{"test"}, NodeProtocol: "managed"}},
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
	claimBody := nodeCall(t, f, "media-checks/claim", f.workerKey, claimReq, 200, workerHeaders)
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
		Check mediaCheckView `json:"check"`
	}
	if err := json.Unmarshal(reclaimBody, &reclaimed); err != nil || reclaimed.Check.Attempts != 1 {
		t.Fatalf("expected attempts=1 after voluntary yield, got %s %v", reclaimBody, err)
	}
}
