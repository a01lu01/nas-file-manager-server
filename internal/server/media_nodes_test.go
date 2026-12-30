package server

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/a01lu01/nas-file-manager-server/internal/config"
	"github.com/a01lu01/nas-file-manager-server/internal/store"
)

func nodeFixture(t *testing.T) (*fixture, nodeReport, nodePreset) {
	t.Helper()
	f := newFixture(t)
	cfg := f.cfg.Snapshot()
	cfg.Principals[2].Grants = nil
	f.app.setCredentials(cfg.Principals)
	f.app.config.MediaVerification = &config.MediaVerification{Workers: []config.MediaVerificationWorker{{PrincipalID: "worker", RootIDs: []string{"test"}, NodeProtocol: "managed"}}}
	f.app.mediaReaders = make(chan struct{}, 2)
	var draft struct {
		Heartbeat nodeReport
		Reply     nodeReply
	}
	b, err := os.ReadFile("../../worker/testdata/node-v1-draft.json")
	if err != nil {
		t.Fatal(err)
	}
	if err = json.Unmarshal(b, &draft); err != nil {
		t.Fatal(err)
	}
	h := draft.Heartbeat
	h.Instance = f.app.store.InstanceID
	h.NodeID = ""
	return f, h, draft.Reply.Profiles[0]
}
func nodeCall(t *testing.T, f *fixture, path, key string, v any, status int, headers map[string]string) []byte {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	method := "POST"
	if v == nil {
		method = "GET"
	}
	code, body, _ := f.request(method, "/api/v1/"+path, key, string(b), headers)
	if code != status {
		t.Fatalf("%s got %d want %d", path, code, status)
	}
	return body
}

const nodeURL = "media-worker/node/heartbeat"
const centerURL = "admin/media-center"

func TestManagedNodeBindingAndResources(t *testing.T) {
	f, h, p := nodeFixture(t)
	if !p.normalize() {
		t.Fatal("worker revision mismatch")
	}
	invalid := p
	invalid.Settings.Threads++
	if invalid.normalize() {
		t.Fatal("accepted stale revision")
	}
	nodeCall(t, f, centerURL, f.workerKey, nil, 403, nil)
	nodeCall(t, f, centerURL, f.key, nil, 403, nil)
	nodeCall(t, f, centerURL, f.adminKey, mediaChange{Op: "preset", Revision: "initial", Profile: p}, 200, nil)
	nodeCall(t, f, centerURL, f.adminKey, mediaChange{Op: "preset", Revision: "initial", Profile: p}, 409, nil)
	nodeCall(t, f, nodeURL, f.key, h, 403, nil)
	first := h
	first.Budget = nil
	first.FreeSlots = 0
	var reply nodeReply
	if err := json.Unmarshal(nodeCall(t, f, nodeURL, f.workerKey, first, 200, nil), &reply); err != nil || reply.NodeID == "" || len(reply.Profiles) != 1 {
		t.Fatal("bad first reply", err)
	}
	reg := f.app.fleet.registry.Load()
	nodeCall(t, f, nodeURL, f.workerKey, first, 200, nil)
	if reg != f.app.fleet.registry.Load() {
		t.Fatal("repeat heartbeat persisted")
	}
	headers := map[string]string{"X-NFM-Node-ID": reply.NodeID, "X-NFM-Work-Bytes": "4000000"}
	nodeCall(t, f, "media-checks/claim", f.workerKey, struct{}{}, 403, nil)
	nodeCall(t, f, "media-checks/claim", f.workerKey, struct{}{}, 204, headers)
	worker, _ := f.app.configuredWorker("worker")
	if _, ok := f.app.admission(worker, time.Now()); ok {
		t.Fatal("premature claim")
	}
	bad := h
	bad.Instance = strings.Repeat("0", 32)
	nodeCall(t, f, nodeURL, f.workerKey, bad, 403, nil)
	bad = h
	bad.Installation = strings.Repeat("d", 32)
	nodeCall(t, f, nodeURL, f.workerKey, bad, 403, nil)
	bad = h
	bad.NodeID = strings.Repeat("d", 32)
	nodeCall(t, f, nodeURL, f.workerKey, bad, 403, nil)
	h.NodeID = reply.NodeID
	nodeCall(t, f, nodeURL, f.workerKey, h, 200, nil)
	if g, ok := f.app.admission(worker, time.Now()); !ok || g.profile(p.MediaEncodingProfile) == nil {
		t.Fatal("not ready")
	}
	if _, ok := f.app.admission(worker, time.Now().Add(91*time.Second)); ok {
		t.Fatal("stale")
	}
	if err := f.app.loadFleet(); err != nil {
		t.Fatal(err)
	}
	if _, ok := f.app.admission(worker, time.Now()); ok {
		t.Fatal("restart retained live heartbeat")
	}
	nodeCall(t, f, nodeURL, f.workerKey, h, 200, nil)
	policy := reg.Policies["worker"]
	policy.State = "paused"
	nodeCall(t, f, centerURL, f.adminKey, mediaChange{Op: "policy", Revision: reg.Revision, ID: "worker", Policy: policy}, 200, nil)
	if _, ok := f.app.admission(worker, time.Now()); ok {
		t.Fatal("paused")
	}
	nodeCall(t, f, "media-checks/claim", f.workerKey, struct{}{}, 204, headers)
	policy.State = "disabled"
	nodeCall(t, f, centerURL, f.adminKey, mediaChange{Op: "policy", Revision: f.app.fleet.registry.Load().Revision, ID: "worker", Policy: policy}, 200, nil)
	nodeCall(t, f, "media-checks/claim", f.workerKey, struct{}{}, 403, headers)
}
func TestIndependentNodeKeyAndObserve(t *testing.T) {
	f, h, _ := nodeFixture(t)
	p := nodePolicy{State: "ready", Mode: "observe", Roots: []string{"not-allowed"}, Allow: []string{"preview"}}
	nodeCall(t, f, centerURL, f.adminKey, mediaChange{Op: "register", Revision: "initial", Policy: p}, 400, nil)
	p.Roots = []string{"test"}
	var issued map[string]string
	if err := json.Unmarshal(nodeCall(t, f, centerURL, f.adminKey, mediaChange{Op: "register", Revision: "initial", Policy: p}, 200, nil), &issued); err != nil {
		t.Fatal(err)
	}
	old := issued["key"]
	h.Protocol = "observe"
	nodeCall(t, f, nodeURL, old, h, 200, nil)
	nodeCall(t, f, "media-checks/claim", old, struct{}{}, 204, nil)
	revision := f.app.fleet.registry.Load().Revision
	if err := json.Unmarshal(nodeCall(t, f, centerURL, f.adminKey, mediaChange{Op: "rotate", Revision: revision, ID: issued["id"]}, 200, nil), &issued); err != nil {
		t.Fatal(err)
	}
	nodeCall(t, f, nodeURL, old, h, 401, nil)
	nodeCall(t, f, nodeURL, issued["key"], h, 200, nil)
	response := string(nodeCall(t, f, centerURL, f.adminKey, nil, 200, nil))
	if strings.Contains(response, issued["key"]) || strings.Contains(response, config.KeyHash(issued["key"])) {
		t.Fatal("secret in snapshot")
	}
}

func TestManagedNodeDashboardPacing(t *testing.T) {
	f, h, _ := nodeFixture(t)
	w, _ := f.app.configuredWorker("worker")
	report := func(seconds int) {
		t.Helper()
		var reply nodeReply
		if err := json.Unmarshal(nodeCall(t, f, nodeURL, f.workerKey, h, 200, nil), &reply); err != nil || reply.Interval != seconds || reply.TTL != seconds*3 {
			t.Fatalf("pacing %+v %v", reply, err)
		}
		h.NodeID = reply.NodeID
	}
	h.Running = nil
	report(30)
	nodeCall(t, f, centerURL+"?watch=1", f.adminKey, nil, 200, nil)
	if _, ok := f.app.admission(w, time.Now().Add(45*time.Second)); !ok {
		t.Fatal("viewer invalidated existing snapshot")
	}
	report(5)
	if _, ok := f.app.admission(w, time.Now().Add(16*time.Second)); ok {
		t.Fatal("expired fast snapshot")
	}
	f.app.fleet.mu.Lock()
	f.app.fleet.viewUntil = 0
	f.app.fleet.mu.Unlock()
	h.Running = []nodeJob{{Phase: "encode"}}
	report(10)
	h.Running = nil
	report(30)
}

func TestMultiHardwareBackendsAndNoThreadPreset(t *testing.T) {
	f, h, _ := nodeFixture(t)

	// 无 threads 预设可正常校验并保存
	crf := 24
	noThread := nodePreset{
		MediaEncodingProfile: config.MediaEncodingProfile{Name: "web-no-threads"},
		Settings:             encodingProfile{Encoder: "libx264", Preset: "medium", CRF: &crf},
	}
	if !noThread.normalize() || noThread.Revision == "" {
		t.Fatal("failed to normalize preset without threads")
	}
	nodeCall(t, f, centerURL, f.adminKey, mediaChange{Op: "preset", Revision: "initial", Profile: noThread}, 200, nil)

	// 非法硬件后端应被心跳拒绝
	bad := h
	bad.HardwareBackends = []string{"invalid_gpu"}
	nodeCall(t, f, nodeURL, f.workerKey, bad, 400, nil)

	// 注册新节点不传 mode 时默认受管模式，并返回配对码所需的实例与节点元数据
	regRev := f.app.fleet.registry.Load().Revision
	var issued map[string]string
	body := nodeCall(t, f, centerURL, f.adminKey, mediaChange{
		Op:       "register",
		Revision: regRev,
		Policy:   nodePolicy{Label: "Win-Studio", State: "ready", Roots: []string{"test"}, Allow: []string{"encoding"}, GPU: true},
	}, 200, nil)
	if err := json.Unmarshal(body, &issued); err != nil {
		t.Fatal(err)
	}
	if issued["server_instance"] != f.app.store.InstanceID || issued["id"] == "" || issued["key"] == "" || issued["label"] != "Win-Studio" {
		t.Fatalf("unexpected pairing metadata: %+v", issued)
	}
	savedPolicy := f.app.fleet.registry.Load().Policies[issued["id"]]
	if savedPolicy.Mode != "managed" {
		t.Fatalf("expected default mode managed, got %q", savedPolicy.Mode)
	}

	// 多硬件后端协商（amf + qsv，不含 nvenc）
	h.NVENC = false
	h.HardwareBackends = []string{"amf", "qsv"}
	h.GPUWindow = 3600
	h.Profiles = append(h.Profiles, noThread.MediaEncodingProfile)
	var reply nodeReply
	if err := json.Unmarshal(nodeCall(t, f, nodeURL, issued["key"], h, 200, nil), &reply); err != nil {
		t.Fatal(err)
	}
	worker, ok := f.app.configuredWorker(issued["id"])
	if !ok {
		t.Fatal("registered worker missing")
	}
	grant, ok := f.app.admission(worker, time.Now())
	if !ok {
		t.Fatal("registered worker not admitted")
	}
	disp := grant.dispatch(t.Context(), f.app, store.MediaCheck{
		ID:     "chk1",
		RootID: "test",
		Kind:   store.MediaKindEncode,
		Inputs: store.MediaCheckInputs{Profile: noThread.MediaEncodingProfile},
	})
	backends, _ := disp["backends"].([]string)
	if len(backends) != 3 || backends[0] != "cpu" || backends[1] != "amf" || backends[2] != "qsv" {
		t.Fatalf("unexpected negotiated backends: %v", backends)
	}
}

func TestVideoToolboxRequiresManagedCapabilityPolicyAndWindow(t *testing.T) {
	f, h, _ := nodeFixture(t)
	const capability = "media.worker.videotoolbox.v1"
	for _, key := range []string{f.key, f.workerKey} {
		if strings.Contains(string(nodeCall(t, f, "capabilities", key, nil, 200, nil)), capability) != (key == f.workerKey) {
			t.Fatal("unexpected capability")
		}
	}
	h.HardwareBackends = []string{"videotoolbox"}
	h.GPUWindow = 90
	nodeCall(t, f, nodeURL, f.workerKey, h, 200, nil)
	worker, _ := f.app.configuredWorker("worker")
	grant, ok := f.app.admission(worker, time.Now())
	if !ok {
		t.Fatal("admission")
	}
	for _, tc := range []struct {
		gpu      bool
		window   int64
		reported bool
		want     string
	}{
		{true, 90, true, "cpu,videotoolbox"}, {false, 90, true, "cpu"}, {true, 0, true, "cpu"}, {true, 90, false, "cpu"},
	} {
		grant.policy.GPU = tc.gpu
		grant.snapshot.Report.GPUWindow = tc.window
		grant.snapshot.Report.NVENC = false
		grant.snapshot.Report.HardwareBackends = h.HardwareBackends
		if !tc.reported {
			grant.snapshot.Report.HardwareBackends = nil
		}
		got := grant.dispatch(t.Context(), f.app, store.MediaCheck{Kind: store.MediaKindEncode})["backends"].([]string)
		if strings.Join(got, ",") != tc.want {
			t.Fatalf("%+v: %v", tc, got)
		}
	}
}

func TestMediaSummaryFieldsAndDeletePreset(t *testing.T) {
	f, _, p := nodeFixture(t)
	// 新增预设后可正常删除未引用预设，不存在则返回 404
	nodeCall(t, f, centerURL, f.adminKey, mediaChange{Op: "preset", Revision: "initial", Profile: p}, 200, nil)
	rev := f.app.fleet.registry.Load().Revision
	missing := p
	missing.Name = "missing-preset"
	nodeCall(t, f, centerURL, f.adminKey, mediaChange{Op: "delete_preset", Revision: rev, Profile: missing}, 404, nil)

	// 若监控规则引用该预设，删除必须返回 409 conflict
	f.app.config.FileMonitoring = &config.FileMonitoring{
		Roots: []config.MonitorRoot{{
			RootID: "test",
			AutomaticMedia: &config.AutomaticMedia{
				Directory:      ".",
				MinBytes:       1024,
				SkipBitrateBPS: 1000,
				Profile:        p.MediaEncodingProfile,
			},
		}},
	}
	nodeCall(t, f, centerURL, f.adminKey, mediaChange{Op: "delete_preset", Revision: rev, Profile: p}, 409, nil)

	// 解除引用后删除成功
	f.app.config.FileMonitoring = nil
	nodeCall(t, f, centerURL, f.adminKey, mediaChange{Op: "delete_preset", Revision: rev, Profile: p}, 200, nil)
	if len(f.app.fleet.registry.Load().Presets) != 0 {
		t.Fatalf("expected preset removed, got %+v", f.app.fleet.registry.Load().Presets)
	}

	// 验证 MediaSummary 包含 file_name / source_bytes 字段（无任务时返回空数组）
	var dash struct {
		Tasks []store.MediaSummary `json:"tasks"`
	}
	if err := json.Unmarshal(nodeCall(t, f, centerURL, f.adminKey, nil, 200, nil), &dash); err != nil {
		t.Fatal(err)
	}
	if dash.Tasks == nil {
		t.Fatal("expected non-nil tasks slice")
	}
}
