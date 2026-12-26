package main

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func policyFixture(t *testing.T) *workArea {
	t.Helper()
	w := testNodeWork(t, "managed")
	w.c.Rate = 24 << 20
	w.c.RangeBytes = 4 << 20
	w.c.DecodeLimitS = 14400
	w.c.FreeReserve = 1 << 30
	w.c.CacheHours = 24
	if err := w.loadPolicy(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(w.policy.close)
	if err := w.acceptReply(time.Now(), testInstance, allowedReply(w.node)); err != nil {
		t.Fatal(err)
	}
	return w
}

func TestPolicyConsoleRevisionAndPersistence(t *testing.T) {
	w := policyFixture(t)
	c := newConsole(w, "", consoleAssets())
	callUI(t, c, "GET", "/api/settings", "", "", 401)
	token := loginUI(t, c, "")
	get := func() policyView {
		raw := callUI(t, c, "GET", "/api/settings", token, "", 200)
		var view policyView
		if err := json.Unmarshal([]byte(raw), &view); err != nil || strings.Contains(raw, w.c.Directory) || strings.Contains(raw, testNode) || strings.Contains(raw, testInstance) {
			t.Fatal("unexpected settings response", err)
		}
		return view
	}
	current := get()
	if current.Revision != 1 || !current.Values.Reuse || len(current.Grant) != 6 || current.Shared || current.Filter {
		t.Fatal("deployment defaults")
	}
	if raw := callUI(t, c, "GET", "/api/overview?settings=1", token, "", 200); !strings.Contains(raw, "\"policy\"") {
		t.Fatal("settings omitted")
	}
	if raw := callUI(t, c, "GET", "/api/overview", token, "", 200); strings.Contains(raw, "\"policy\"") {
		t.Fatal("settings leaked into polling")
	}
	callUI(t, c, "POST", "/api/settings", token, `{"revision":1,"values":{"name":"lost defaults"}}`, 400)
	callUI(t, c, "POST", "/api/settings", token, `{"revision":1,"reset":true,"serverURL":"x"}`, 400)
	callUI(t, c, "POST", "/api/settings", token, `{"revision":1,"reset":true}{}`, 400)
	current.Values.Name = "本机 02"
	current.Values.GalleryWait = 8
	current.Values.Rate = 13 << 20
	current.Values.Range = 256 << 10
	current.Values.X264 = false
	body, _ := json.Marshal(map[string]any{"revision": 1, "values": current.Values})
	callUI(t, c, "POST", "/api/settings", token, string(body), 200)
	callUI(t, c, "POST", "/api/settings", token, string(body), 409)
	if view := get(); view.Revision != 2 || view.Values.GalleryWait != 8 || view.Pending {
		t.Fatal("wrong new settings")
	}
	if w.c.Rate != 24<<20 || w.currentArea().c.Rate != 13<<20 || w.currentArea().c.RangeBytes != 256<<10 {
		t.Fatal("invalid runtime limits")
	}
	if pulse := w.pulse(t.Context()); pulse.Name != "本机 02" || len(pulse.Encoders) != 0 || pulse.Rate != 13<<20 {
		t.Fatal("heartbeat did not apply local settings")
	}
	if stat, e := w.root.Stat(policyFile); e != nil || runtime.GOOS != "windows" && stat.Mode().Perm() != 0600 {
		t.Fatal("settings permissions", e)
	}
	if e := w.loadPolicy(); e != nil || w.policy.saved.Revision != 2 || w.currentArea().c.local.Name != "本机 02" {
		t.Fatal("restart lost edits", e)
	}
	t.Cleanup(w.policy.close)
	callUI(t, c, "POST", "/api/settings", token, `{"revision":2,"reset":true}`, 200)
	if w.currentArea().c.Rate != 24<<20 || w.currentArea().c.local.Name != nodeLabel() || w.node.identity.NodeID != testNode {
		t.Fatal("reset modified deployment or identity")
	}
}

func TestPolicyDrainBeforeApplyAndRestart(t *testing.T) {
	w := policyFixture(t)
	old, finish := w.beginSlot("active.json")
	update := w.defaults()
	update.Rate = 5 << 20
	if err := w.savePolicy(1, update, false); err != nil {
		t.Fatal(err)
	}
	if w.currentArea() != old || !old.draining() || old.c.Rate != 24<<20 || !w.policyView(t.Context()).Pending {
		t.Fatal("running task changed")
	}
	if a, _ := w.beginSlot("active.json"); a != nil {
		t.Fatal("new task claimed during drain")
	}
	if w.pulse(t.Context()).FreeSlots != 0 {
		t.Fatal("available while draining")
	}
	if err := writeState(w.root, "active-2.json", struct{}{}); err != nil {
		t.Fatal(err)
	}
	finish()
	if w.currentArea() != old {
		t.Fatal("second checkpoint lost")
	}
	if err := w.loadPolicy(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(w.policy.close)
	if w.currentArea().c.Rate != 24<<20 {
		t.Fatal("incomplete task resumed with new limits")
	}
	recovering, done := w.beginSlot("active-2.json")
	if recovering == nil || recovering.c.Rate != 24<<20 {
		t.Fatal("second slot could not recover")
	}
	if err := w.root.Remove("active-2.json"); err != nil {
		t.Fatal(err)
	}
	done()
	if w.currentArea().c.Rate != 5<<20 || w.policyView(t.Context()).Pending {
		t.Fatal("saved settings not applied")
	}
	if extra, _ := w.beginSlot("active-2.json"); extra != nil {
		t.Fatal("extra slot still in use")
	}
	var record policyRecord
	if _, e := readState(w.root, policyFile, &record); e != nil || record.Previous != nil {
		t.Fatal("previous disk retained after drain", e)
	}
}

func TestPolicyCorruptionAndConcurrency(t *testing.T) {
	w := policyFixture(t)
	if err := w.root.WriteFile(policyFile, []byte("{bad"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := w.loadPolicy(); err != nil || !w.policy.damaged {
		t.Fatal("corruption not detected", err)
	}
	t.Cleanup(w.policy.close)
	if a, _ := w.beginSlot("active.json"); a != nil {
		t.Fatal("started under damaged settings")
	}
	if codeOf(w.savePolicy(1, w.defaults(), false)) != "policy_damaged" {
		t.Fatal("missing recovery gate")
	}
	if err := w.savePolicy(1, localSettings{}, true); err != nil {
		t.Fatal(err)
	}
	var wins atomic.Int64
	var group sync.WaitGroup
	for i := range 12 {
		group.Go(func() {
			if i%3 == 0 {
				_, finish := w.beginSlot("active.json")
				if finish != nil {
					defer finish()
				}
				w.pulse(t.Context())
				w.policyView(t.Context())
				return
			}
			v := w.defaults()
			v.GalleryWait = i % 10
			if err := w.savePolicy(2, v, false); err == nil {
				wins.Add(1)
			} else if codeOf(err) != "policy_changed" {
				t.Errorf("race %v", err)
			}
		})
	}
	group.Wait()
	if wins.Load() != 1 || w.policy.saved.Revision != 3 || w.policy.active != 0 {
		t.Fatal("stale write accepted")
	}
}

func TestPolicyValidationAndTimeBudget(t *testing.T) {
	w := policyFixture(t)
	invalid := []struct {
		code string
		edit func(*localSettings)
	}{
		{"policy_cpu", func(p *localSettings) { p.Threads = 99999 }},
		{"policy_cpu", func(p *localSettings) { p.EncodeThreads = -1 }},
		{"policy_cpu", func(p *localSettings) { p.CPUSet = "0,0" }},
		{"policy_cpu", func(p *localSettings) { p.NUMA = "0" }},
		{"policy_cpu", func(p *localSettings) { p.Timeout = 29 }},
		{"policy_cpu", func(p *localSettings) { p.MaxLoad = 101 }},
		{"policy_jobs", func(p *localSettings) { p.Slots = 2 }},
		{"policy_jobs", func(p *localSettings) { p.Jobs = []string{"automatic_encoding"} }},
		{"policy_jobs", func(p *localSettings) { p.Jobs = []string{"heif", "heif"} }},
		{"policy_jobs", func(p *localSettings) { p.Name = "a\nb" }},
		{"policy_disk", func(p *localSettings) { p.Disk = "/tmp" }},
		{"policy_gpu", func(p *localSettings) { p.GPU = true }},
		{"policy_gpu", func(p *localSettings) { p.Coordinate = true }},
		{"policy_gpu", func(p *localSettings) { p.GPUHold = 901 }},
		{"policy_gpu", func(p *localSettings) { p.Preset = "p8" }},
		{"policy_gpu", func(p *localSettings) { p.CQ = 0 }},
		{"policy_gpu", func(p *localSettings) { p.GPUWait = 301 }},
		{"policy_hours", func(p *localSettings) { p.Hours = &gpuWindow{Start: "12:00", End: "12:00"} }},
		{"policy_network", func(p *localSettings) { p.GalleryWait = 11 }},
		{"policy_network", func(p *localSettings) { p.Range = 8<<20 + 1 }},
		{"policy_network", func(p *localSettings) { p.Rate = 257 << 20 }},
		{"policy_storage", func(p *localSettings) { p.CacheHours = 0 }},
		{"policy_storage", func(p *localSettings) { p.Reserve = 0 }},
	}
	for i, row := range invalid {
		p := w.defaults()
		row.edit(&p)
		if _, err := w.validatePolicy(p); codeOf(err) != row.code {
			t.Errorf("case %d, want %s got %v", i, row.code, err)
		}
	}
	v := w.defaults()
	v.MaxLoad = 75
	v.Hours = &gpuWindow{Start: "22:00", End: "08:00", Timezone: "UTC"}
	if err := w.savePolicy(1, v, false); err != nil {
		t.Fatal(err)
	}
	a := w.currentArea()
	busy, free := 75.0, 74.99
	at := func(hour int) time.Time { return time.Date(2026, 3, 2, hour, 0, 0, 0, time.UTC) }
	if a.newWorkBlock(at(8), &free) != "policy_closed" || a.newWorkBlock(at(22), &free) != "" || a.newWorkBlock(at(6), nil) != "policy_load" || a.newWorkBlock(at(2), &busy) != "policy_load" {
		t.Fatal("window or CPU threshold")
	}
	if c := (settings{Threads: 2, local: &localSettings{EncodeThreads: 5}}); c.effectiveEncodeThreads(8) != 5 || c.effectiveEncodeThreads(0) != 5 || c.effectiveEncodeThreads(3) != 3 {
		t.Fatal("thread cap")
	}
}

func TestPolicyClaimFiltersAndGrants(t *testing.T) {
	w := policyFixture(t)
	w.c.HEIFFmpeg = "/deployed/ffmpeg"
	v := w.defaults()
	v.Jobs = []string{"encoding", "heif"}
	if err := w.savePolicy(1, v, false); codeOf(err) != "policy_filter" {
		t.Fatal("uncapable server", err)
	}
	w.node.filter = true
	if err := w.savePolicy(1, v, false); err != nil {
		t.Fatal(err)
	}
	a := w.currentArea()
	if a.accepts("verification") || !a.accepts("encoding") || a.accepts("preview") {
		t.Fatal("local filter ignored")
	}
	var calls atomic.Int64
	api := testAPI(t, func(resp http.ResponseWriter, r *http.Request) {
		expected := "encoding"
		if strings.Contains(r.URL.Path, "gallery-images") {
			expected = "heif"
		}
		if r.Header.Get("X-NFM-Task-Kinds") != expected {
			t.Error("missing task header")
		}
		calls.Add(1)
		resp.WriteHeader(http.StatusNoContent)
	})
	api.reports, api.outputs = true, true
	grant := allowedReply(w.node)
	grant.Profiles = []selectedProfile{w.library.list()[0]}
	if err := w.acceptReply(time.Now(), testInstance, grant); err != nil {
		t.Fatal(err)
	}
	for _, enable := range []bool{false, true} {
		api.filter = enable
		if _, _, _, err := a.requestLease(t.Context(), api, 1<<25); err != nil {
			t.Fatal(err)
		}
		if _, err := a.runGalleryImage(t.Context(), api, 0, 1<<20); err != nil {
			t.Fatal(err)
		}
		if !enable && calls.Load() != 0 {
			t.Fatal("claimed incompatible tasks")
		}
	}
	if calls.Load() != 2 || api.kinds != "" {
		t.Fatal("bad request isolation", calls.Load())
	}
	r := allowedReply(w.node)
	r.Kinds = []string{"verification"}
	if err := w.acceptReply(time.Now(), testInstance, r); err != nil || a.accepts("encoding") || a.accepts("verification") {
		t.Fatal("Server permission expanded", err)
	}
}

func TestPolicyCacheAndProbes(t *testing.T) {
	w := policyFixture(t)
	c := newConsole(w, "", consoleAssets())
	token := loginUI(t, c, "")
	callUI(t, c, "POST", "/api/settings/checks", token, `{"probe":"disk"}`, 200)
	callUI(t, c, "POST", "/api/settings/checks", token, `{"probe":"server"}`, 400)
	callUI(t, c, "POST", "/api/settings/checks", token, `{"probe":"gpu"}`, 400)
	callUI(t, c, "POST", "/api/settings/checks", token, `{"probe":"unknown"}`, 400)
	task := sampleLease()
	dir, err := w.attempt(task)
	if err != nil {
		t.Fatal(err)
	}
	defer dir.Close()
	digest := strings.Repeat("e", 64)
	input := inputReport{Bytes: evidence{Bytes: 4, DiskSHA256: digest, TransferSHA256: digest}}
	for _, key := range []string{"candidate.media", "source.media", "keep.txt"} {
		if e := dir.WriteFile(key, []byte("test"), 0600); e != nil {
			t.Fatal(e)
		}
	}
	if err := w.recordCacheReceipt(activeCheck{testInstance, task}, checkReport{CheckID: task.Check.ID, AttemptID: task.AttemptID, Source: input, Candidate: input}); err != nil {
		t.Fatal(err)
	}
	callUI(t, c, "POST", "/api/settings/cache", token, `{"revision":1,"action":"clear"}`, 400)
	clear := `{"revision":1,"action":"clear","confirm":true}`
	_, done := w.beginSlot("active.json")
	callUI(t, c, "POST", "/api/settings/cache", token, clear, 409)
	done()
	var total cacheSummary
	inspect := callUI(t, c, "POST", "/api/settings/cache", token, `{"revision":1,"action":"inspect"}`, 200)
	if json.Unmarshal([]byte(inspect), &total) != nil || total.Files != 2 || total.Bytes != 8 {
		t.Fatal("unexpected cache size", inspect)
	}
	if _, e := dir.Stat("source.media"); e != nil {
		t.Fatal("inspect removed data")
	}
	callUI(t, c, "POST", "/api/settings/cache", token, clear, 200)
	if _, e := dir.Stat("source.media"); !os.IsNotExist(e) {
		t.Fatal("not removed")
	}
	if _, e := dir.Stat("keep.txt"); e != nil {
		t.Fatal("unowned file removed")
	}
	totalMem := int64(300)
	used := int64(290)
	other := int64(100)
	if selectGPU([]adapterSample{{Index: 1, Total: &totalMem, Used: &used}, {Index: 2, Total: &totalMem, Used: &other}}) != 2 {
		t.Fatal("GPU selection")
	}
}

func TestPolicySharedSchedulerSlotsNUMAAndGPU(t *testing.T) {
	w := policyFixture(t)
	cpus, _ := cpuSet(w.c.CPUList)
	var ids []int
	for id := range cpus {
		ids = append(ids, id)
	}
	if len(ids) < 2 {
		t.Skip("two allowed CPUs required")
	}
	low, high := strconv.Itoa(ids[0]), strconv.Itoa(ids[1])
	cq := 34.5
	w.c.CPUList = low
	w.c.Shared = &resourceSettings{NUMA0: low, NUMA1: high, GPUPreset: "p5", GPUCQ: &cq, GPUFFmpeg: "/deployed/ffmpeg", GPUHold: 900}
	w.shared = &sharedScheduler{cpu: make(chan struct{}, 1), gpu: make(chan struct{}, 1), client: &resourceClient{}}
	w.node.nvenc = true
	v := w.defaults()
	v.Slots = 2
	v.NUMA = "0"
	v.Coordinate = false
	v.GPU = false
	if err := w.savePolicy(1, v, false); err != nil {
		t.Fatal(err)
	}
	a, done := w.beginSlot("active-2.json")
	if a == nil || a.capacity() != 2 || a.c.Shared.GPUFFmpeg != "" {
		t.Fatal("shared slots or CPU-only switch")
	}
	tools, release, err := a.cpuTools(t.Context())
	if err != nil || tools.CPUList != low {
		t.Fatal("manual NUMA binding", err)
	}
	release()
	v.Slots = 1
	v.Coordinate = true
	v.GPU = true
	v.Device = 3
	v.Preset = "p7"
	v.CQ = 27
	w.samples.last = time.Now()
	w.samples.stats.Adapters = []adapterSample{{Index: 3}}
	if err := w.savePolicy(2, v, false); err != nil {
		t.Fatal(err)
	}
	if w.currentArea() != a || a.c.Shared.GPUFFmpeg != "" {
		t.Fatal("switched under active slot")
	}
	done()
	current := w.currentArea()
	device, err := current.c.gpuDevice(t.Context(), current.c.Directory)
	if err != nil || device.device != 3 || *device.GPUCQ != 27 || device.GPUPreset != "p7" || w.c.Shared.GPUPreset != "p5" {
		t.Fatal("GPU overrides not isolated", err)
	}
	if second, _ := w.beginSlot("active-2.json"); second != nil {
		t.Fatal("second slot should be disabled")
	}
	w.shared.gpu <- struct{}{}
	if result, err := w.selfCheck(t.Context(), "gpu"); err != nil || result.OK || !result.Skipped {
		t.Fatal("no server permission for synthetic probe", err)
	}
	<-w.shared.gpu
}

func TestPolicyServiceCheckAndDiskIsolation(t *testing.T) {
	w := policyFixture(t)
	api := testAPI(t, func(out http.ResponseWriter, r *http.Request) {
		if !strings.HasSuffix(r.URL.Path, "/capabilities") {
			t.Error("self-test must not claim a task")
		}
		json.NewEncoder(out).Encode(map[string]any{"api_version": 1, "instance_id": testInstance, "capabilities": []string{"media.verification.worker", nodeCapability, taskFilterCapability}})
	})
	w.initPairing("env", "https://nas.example", "", api)
	if got, e := w.selfCheck(t.Context(), "server"); e != nil || !got.OK || api.filter {
		t.Fatal("invalid connection check", e)
	}
	base := w.c.Directory
	w.c.WorkDisks = map[string]workDisk{"invalid": {Mount: base, Directory: filepath.Join(base, "other")}, "private": {Mount: base, Directory: "../secret"}}
	view := w.policyView(t.Context())
	if len(view.Disks) != 1 || view.Disks[0] != "default" {
		t.Fatal("nested or relative disk exposed")
	}
	if v := w.defaults(); v.Disk != "default" {
		t.Fatal("no default work disk")
	}
	v := w.defaults()
	v.Disk = "invalid"
	if err := w.savePolicy(1, v, false); codeOf(err) != "policy_disk" {
		t.Fatal("nested disk", err)
	}
	if w.policy.saved.Revision != 1 {
		t.Fatal("partial save")
	}
}
