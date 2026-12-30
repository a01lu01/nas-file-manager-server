package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/a01lu01/nas-file-manager-server/internal/config"
)

func TestNASStatusSamplingCadence(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, stop := context.WithCancel(t.Context())
		defer stop()
		var count atomic.Int32
		stall := make(chan struct{})
		sampler := newNASStatusSampler(func() nasStatusObservation {
			number := count.Add(1)
			if number == 2 {
				select {
				case <-stall:
				case <-ctx.Done():
				}
			}
			return nasStatusObservation{cpu: &nasCPUUsage{UsagePercent: float64(number)}}
		})
		start := time.Now()
		go sampler.run(ctx)
		synctest.Wait()
		first := sampler.snapshot(time.Now())
		for range 100 {
			if snapshot := sampler.snapshot(time.Now()); !reflect.DeepEqual(snapshot, first) {
				t.Fatalf("request changed shared sample: %+v", snapshot)
			}
		}
		if count.Load() != 1 || first.CPU.Status != nasAvailable || first.CPU.SampledMS != start.UnixMilli() {
			t.Fatal("missing first sample", count.Load(), first)
		}
		time.Sleep(9 * time.Second)
		synctest.Wait()
		if count.Load() != 1 {
			t.Fatal("sampled too soon", count.Load())
		}
		time.Sleep(time.Second)
		synctest.Wait()
		if count.Load() != 2 {
			t.Fatal("10 second refresh did not start", count.Load())
		}
		time.Sleep(11 * time.Second)
		synctest.Wait()
		stale := sampler.snapshot(time.Now())
		if count.Load() != 2 || stale.CPU.Status != nasStale || stale.CPU.Value.UsagePercent != 1 {
			t.Fatal("in-flight refresh must serve the previous sample with its age", stale)
		}
		close(stall)
		synctest.Wait()
		if current := sampler.snapshot(time.Now()); current.CPU.Status != nasAvailable || current.CPU.Value.UsagePercent < 2 {
			t.Fatal("did not recover after refresh", current)
		}
	})
}

func TestNASStatusMissingStaleZeroAndRecovered(t *testing.T) {
	at := time.Unix(1_000, 0)
	s := newNASStatusSampler(nil)
	s.update(nasStatusObservation{}, at)
	first := s.snapshot(at)
	if first.CPU.Status != nasUnavailable || first.CPU.Value != nil || first.CPU.SampledMS != 0 ||
		first.Memory.Status != nasUnavailable || first.Storage.Status != nasUnavailable {
		t.Fatal("missing readings", first)
	}
	observation := nasStatusObservation{
		cpu: &nasCPUUsage{}, memory: &nasMemoryUsage{nasCapacity: nasCapacity{TotalBytes: 100, AvailableBytes: 100}},
		volumes: []nasVolumeObservation{{id: "mounted", label: "Data", capacity: &nasCapacity{TotalBytes: 100, UsedBytes: 100}},
			{id: "inaccessible", label: "Archive"}},
	}
	at = at.Add(nasSampleInterval)
	s.update(observation, at)
	fresh := s.snapshot(at)
	if fresh.CPU.Value == nil || fresh.CPU.Value.UsagePercent != 0 || fresh.CPU.Status != nasAvailable ||
		fresh.Memory.Value.UsedBytes != 0 || fresh.Memory.Status != nasAvailable ||
		(*fresh.Storage.Value)[0].Status != nasAvailable || (*fresh.Storage.Value)[0].Value.AvailableBytes != 0 ||
		(*fresh.Storage.Value)[1].Status != nasUnavailable || (*fresh.Storage.Value)[1].Value != nil {
		t.Fatal("zero metrics must keep their values", fresh)
	}
	raw, err := json.Marshal(fresh)
	if err != nil || !strings.Contains(string(raw), `"value":{"usage_percent":0}`) ||
		!strings.Contains(string(raw), `"value":{"total_bytes":100,"used_bytes":0,"available_bytes":100,"usage_percent":0}`) ||
		!strings.Contains(string(raw), `"id":"inaccessible","label":"Archive","status":"unavailable"}`) {
		t.Fatal("invalid status response shape", string(raw), err)
	}
	s.update(nasStatusObservation{volumes: []nasVolumeObservation{{id: "mounted"}, {id: "inaccessible"}}}, at.Add(nasSampleInterval))
	degraded := s.snapshot(at.Add(nasSampleInterval))
	staleVolume := (*degraded.Storage.Value)[0]
	if degraded.CPU.Status != nasStale || degraded.CPU.SampledMS != at.UnixMilli() || degraded.Memory.Status != nasStale ||
		degraded.Storage.Status != nasAvailable || staleVolume.Status != nasStale || staleVolume.Value.TotalBytes != 100 ||
		(*degraded.Storage.Value)[1].Status != nasUnavailable {
		t.Fatal("incorrect partial failure", degraded, staleVolume)
	}
	s.update(nasStatusObservation{}, at.Add(nasStaleAfter))
	if stale := s.snapshot(at.Add(nasStaleAfter)); stale.Storage.Status != nasStale || stale.Storage.Value == nil {
		t.Fatal("failed volume inventory must retain its last sample", stale)
	}
	recoveredAt := at.Add(3 * nasSampleInterval)
	s.update(observation, recoveredAt)
	recovered := s.snapshot(recoveredAt)
	if recovered.CPU.Status != nasAvailable || recovered.CPU.SampledMS != recoveredAt.UnixMilli() ||
		(*recovered.Storage.Value)[0].Status != nasAvailable || (*recovered.Storage.Value)[0].Label != "Data" {
		t.Fatal("failed metrics did not recover", recovered)
	}
	expired := s.snapshot(recoveredAt.Add(nasStaleAfter))
	if expired.Storage.Status != nasStale || (*expired.Storage.Value)[0].Status != nasStale ||
		(*s.snapshot(recoveredAt).Storage.Value)[0].Status != nasAvailable {
		t.Fatal("snapshot expiry modified the shared volume readings", expired)
	}
}

func TestNASStatusApplicationPermissionAndAudit(t *testing.T) {
	f := newFixture(t)
	const path = "/api/v1/nas/status"
	const registry = "/api/v1/admin/applications"
	read := func(key string, want int, callID string) string {
		t.Helper()
		status, body, headers := f.request("GET", path+"?ignored=private-marker", key, "", nil)
		if status != want || headers.Get("Cache-Control") != "no-store" {
			t.Fatalf("status got %d want %d, %v %s", status, want, headers, body)
		}
		if callID != "" {
			records := f.app.callLog.query(appCallFilter{RequestID: headers.Get("X-Request-ID"), Operation: "nas_status"})
			if len(records) != 1 || records[0].ApplicationID != callID || records[0].Path != path ||
				records[0].Status != want || (want == 403 && records[0].PermissionCause != "application_grant") {
				t.Fatalf("incorrect NAS status audit entry: %+v", records)
			}
		}
		return string(body)
	}
	adminBody := read(f.adminKey, 200, "")
	if !strings.Contains(adminBody, `"scope":"nas_host"`) || !strings.Contains(adminBody, `"sample_interval_seconds":10`) ||
		strings.Contains(adminBody, f.directory) {
		t.Fatal(adminBody)
	}
	read("", 401, "unknown")
	read(f.key, 403, "oa")
	read(f.workerKey, 403, "")

	list := func() (string, map[string]bool) {
		t.Helper()
		status, body, _ := f.request("GET", registry, f.adminKey, "", nil)
		var result struct {
			Revision     string `json:"revision"`
			Applications []struct {
				ID   string `json:"id"`
				Read *bool  `json:"nas_status_read"`
			}
		}
		if status != 200 || json.Unmarshal(body, &result) != nil || result.Revision == "" {
			t.Fatal(status, string(body))
		}
		rights := map[string]bool{}
		for _, app := range result.Applications {
			if app.Read == nil {
				t.Fatal("missing nas_status_read", app.ID)
			}
			rights[app.ID] = *app.Read
		}
		return result.Revision, rights
	}
	save := func(id string, existing, rotate bool, read *bool, grants []config.Grant, want int) string {
		t.Helper()
		revision, _ := list()
		payload := map[string]any{
			"id": id, "revision": revision, "label": "Monitor fixture", "existing": existing,
			"enabled": true, "rotate": rotate, "grants": grants,
		}
		if read != nil {
			payload["nas_status_read"] = *read
		}
		raw, _ := json.Marshal(payload)
		status, body, _ := f.request("POST", registry, f.adminKey, string(raw), nil)
		var result struct{ Key string }
		if status != want || json.Unmarshal(body, &result) != nil {
			t.Fatal(status, string(body))
		}
		return result.Key
	}
	empty := []config.Grant{}
	save("empty-fixture", false, false, nil, empty, 400)
	filesKey := save("files-fixture", false, false, nil, []config.Grant{{RootID: "test", Permissions: []string{"list"}}}, 201)
	read(filesKey, 403, "files-fixture")
	key := save("status-fixture", false, false, new(true), empty, 201)
	read(key, 200, "status-fixture")
	_, rights := list()
	if rights["oa"] || rights["files-fixture"] || !rights["status-fixture"] {
		t.Fatal("invalid status grants", rights)
	}
	status, caps, _ := f.request("GET", "/api/v1/capabilities", key, "", nil)
	if status != 200 || !strings.Contains(string(caps), `"nas.status.read"`) {
		t.Fatal(status, string(caps))
	}
	for _, route := range []string{"/api/v1/files?root=test", "/api/v1/nas/accounts", registry} {
		if status, body, _ := f.request("GET", route, key, "", nil); status != http.StatusForbidden {
			t.Fatalf("NAS status permission granted extra access to %s: %d %s", route, status, body)
		}
	}
	rotated := save("status-fixture", true, true, nil, empty, 200)
	read(key, 401, "status-fixture")
	read(rotated, 200, "status-fixture")
	f.http.Close()
	if err := f.app.Close(); err != nil {
		t.Fatal(err)
	}
	restarted, err := New(f.cfg, f.configPath)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { restarted.Close() })
	f.app, f.http = restarted, httptest.NewServer(restarted)
	t.Cleanup(f.http.Close)
	read(rotated, 200, "status-fixture")
	save("status-fixture", true, false, new(false), empty, 200)
	read(rotated, 403, "status-fixture")
	_, rights = list()
	if rights["status-fixture"] {
		t.Fatal("status permission not revoked", rights)
	}
}

func TestNASStatusRequiresWebAdminOrApplicationKey(t *testing.T) {
	s := &Server{baseConfig: config.Config{Administration: &config.Administration{Users: []string{"fixture-admin"}}}}
	p := config.Principal{Kind: "application"}
	if !s.nasStatusAllowed(requestAuth{principal: p, name: "fixture-admin", token: "web"}) ||
		s.nasStatusAllowed(requestAuth{principal: p, name: "fixture-admin", token: "native", clientID: "fixture-device"}) ||
		s.nasStatusAllowed(requestAuth{principal: p, name: "other", token: "web"}) {
		t.Fatal("wrong NAS session scope")
	}
}
