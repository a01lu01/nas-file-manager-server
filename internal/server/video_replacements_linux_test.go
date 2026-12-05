//go:build linux

package server

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/a01lu01/nas-file-manager-server/internal/config"
	"github.com/a01lu01/nas-file-manager-server/internal/files"
	"github.com/a01lu01/nas-file-manager-server/internal/monitor"
)

type replacementTestFS struct {
	files.FileSystem
	output string
	denied atomic.Bool
}

func (fs *replacementTestFS) OpenFile(name string, flags int, mode os.FileMode) (files.File, error) {
	if name == fs.output && fs.denied.Load() {
		return nil, os.ErrPermission
	}
	return fs.FileSystem.OpenFile(name, flags, mode)
}

func TestLinuxManagedVideoReplacementRequiresCurrentEvidence(t *testing.T) {
	f := newFixture(t)
	cfg := f.cfg.Snapshot()
	cfg.Principals[1].Grants = []config.Grant{{RootID: "test", Permissions: []string{"read", "list", config.VideoManage}}}
	f.app.setCredentials(cfg.Principals)
	policy := &config.FileMonitoring{Roots: []config.MonitorRoot{{RootID: "test", Path: f.root}}, QuietSeconds: 1}
	policy.Defaults()
	f.app.monitor.Close()
	controller, err := monitor.New(policy, f.app.store)
	if err != nil {
		t.Fatal(err)
	}
	f.app.monitor = controller
	wait := func(check func() bool) {
		t.Helper()
		deadline := time.Now().Add(15 * time.Second)
		for time.Now().Before(deadline) {
			if check() {
				return
			}
			time.Sleep(50 * time.Millisecond)
		}
		t.Fatal("replacement fixture not ready")
	}
	wait(func() bool { state, _ := controller.Status("test"); return state.State == "watching" })
	originalName, outputName, wrongName := "原片.mov", "压缩 成品.MP4", "incorrect.mov"
	root := f.app.roots["test"]
	restricted := &replacementTestFS{FileSystem: root.FS, output: outputName}
	root.FS = restricted
	header := func(brand string) []byte {
		result := make([]byte, 20)
		binary.BigEndian.PutUint32(result[:4], uint32(len(result)))
		copy(result[4:8], "ftyp")
		copy(result[8:12], brand)
		copy(result[16:20], brand)
		return result
	}
	original, output := header("qt  "), header("isom")
	for name, contents := range map[string][]byte{originalName: original, outputName: output, wrongName: original} {
		if err := os.WriteFile(filepath.Join(f.root, name), contents, 0600); err != nil {
			t.Fatal(err)
		}
	}
	request := func(method, route, key string, input any, status int, code string) []byte {
		t.Helper()
		body := ""
		if input != nil {
			value, err := json.Marshal(input)
			if err != nil {
				t.Fatal(err)
			}
			body = string(value)
		}
		got, response, _ := f.request(method, "/api/v1/"+route, key, body, nil)
		if got != status || code != "" && !bytes.Contains(response, []byte(`"code":"`+code+`"`)) {
			t.Fatalf("%s %s: got %d %s; want %d %s", method, route, got, response, status, code)
		}
		return response
	}
	candidates := func(response []byte) []candidateView {
		t.Helper()
		var page struct {
			Candidates []candidateView `json:"candidates"`
		}
		if err := json.Unmarshal(response, &page); err != nil {
			t.Fatal(err)
		}
		return page.Candidates
	}
	items := map[string]candidateView{}
	wait(func() bool {
		for _, item := range candidates(request("GET", "file-monitoring/candidates?root=test", f.key, nil, 200, "")) {
			if item.InspectionReady {
				items[item.Path] = item
			}
		}
		return len(items) == 3
	})
	item := items[originalName]
	register := func(item candidateView, expected int, code string) string {
		var receipt struct {
			ID string `json:"video_id"`
		}
		body := request("POST", "videos", f.key, map[string]any{"root_id": "test", "candidate_id": item.ID, "version": item.Version}, expected, code)
		if err := json.Unmarshal(body, &receipt); err != nil {
			t.Fatal(err)
		}
		return receipt.ID
	}
	videoID := register(item, 201, "")
	getVideo := func(key string) videoView {
		t.Helper()
		var video videoView
		if err := json.Unmarshal(request("GET", "videos/"+videoID+"?root=test", key, nil, 200, ""), &video); err != nil {
			t.Fatal(err)
		}
		return video
	}
	initial := getVideo(f.adminKey)
	if !initial.CanManageReplacement || getVideo(f.key).CanManageReplacement {
		t.Fatal("management is not separate from read access", initial)
	}
	endpoint := "videos/" + videoID + "/replacement"
	input := func(candidate candidateView, revision int64, confirmed bool) map[string]any {
		return map[string]any{"root_id": "test", "candidate_id": candidate.ID, "version": candidate.Version, "mapping_revision": revision, "confirmed": confirmed}
	}
	readDetail := func(body []byte) replacementDetail {
		t.Helper()
		for _, private := range []string{f.root, "read_identity", "output_json", "proposed_by", "kept_by", "creator"} {
			if strings.Contains(string(body), private) {
				t.Fatal("private replacement data leaked", private)
			}
		}
		var value replacementDetail
		if err := json.Unmarshal(body, &value); err != nil {
			t.Fatal(err)
		}
		return value
	}
	for _, key := range []string{f.key, f.workerKey} {
		request("GET", endpoint+"?root=test", key, nil, 403, "permission_denied")
		request("POST", endpoint, key, input(items[outputName], initial.MappingRevision, true), 403, "permission_denied")
		request("GET", "file-monitoring/candidates?root=test&purpose=video_replacement", key, nil, 403, "permission_denied")
	}
	detail := readDetail(request("GET", endpoint+"?root=test", f.adminKey, nil, 200, ""))
	if detail.Replacement != nil || detail.SourcePath != originalName || !detail.SourceReady {
		t.Fatal(detail)
	}
	request("POST", endpoint, f.adminKey, input(items[outputName], initial.MappingRevision, false), 400, "invalid_request")
	request("POST", endpoint, f.adminKey, input(items[wrongName], initial.MappingRevision, true), 422, "video_replacement_mp4_required")
	request("POST", endpoint, f.adminKey, input(items[outputName], initial.MappingRevision+1, true), 409, "video_mapping_changed")
	filtered := candidates(request("GET", "file-monitoring/candidates?root=test&purpose=video_replacement", f.adminKey, nil, 200, ""))
	if len(filtered) != 1 || filtered[0].Path != outputName {
		t.Fatal(filtered)
	}
	pending := readDetail(request("POST", endpoint, f.adminKey, input(filtered[0], initial.MappingRevision, true), 201, "")).Replacement
	if pending == nil || pending.State != "pending_media_check" || pending.OutputPath != outputName || pending.StaleMapping {
		t.Fatal(pending)
	}
	repeated := readDetail(request("POST", endpoint, f.adminKey, input(filtered[0], initial.MappingRevision, true), 200, "")).Replacement
	if repeated == nil || repeated.ID != pending.ID {
		t.Fatal(repeated)
	}
	register(filtered[0], 409, "video_replacement_output_in_use")
	if current := getVideo(f.adminKey); current != initial || current.Published {
		t.Fatal("the candidate changed a video or its publication", initial, current)
	}
	verifyMediaFenced := exerciseMediaCheckRoutes(t, f, videoID, initial.MappingRevision, pending.ID, original, output)
	restricted.denied.Store(true)
	hidden := readDetail(request("GET", endpoint+"?root=test", f.adminKey, nil, 200, "")).Replacement
	if hidden == nil || hidden.ID != pending.ID || hidden.OutputPath != "" || hidden.OutputSize != 0 {
		t.Fatal("an unreadable candidate was disclosed", hidden)
	}
	keep := map[string]any{"root_id": "test", "mapping_revision": initial.MappingRevision, "replacement_id": pending.ID}
	request("POST", endpoint+"/keep", f.key, keep, 403, "permission_denied")
	kept := readDetail(request("POST", endpoint+"/keep", f.adminKey, keep, 200, "")).Replacement
	if kept == nil || kept.ID != pending.ID || kept.State != "kept_current" || kept.OutputPath != "" || kept.CanReopen {
		t.Fatal(kept)
	}
	verifyMediaFenced()
	request("POST", endpoint+"/reopen", f.key, keep, 403, "permission_denied")
	request("POST", endpoint+"/reopen", f.adminKey, keep, 409, "video_replacement_output_unavailable")
	restricted.denied.Store(false)
	reviewed := readDetail(request("GET", endpoint+"?root=test", f.adminKey, nil, 200, "")).Replacement
	if reviewed == nil || reviewed.ID != kept.ID || !reviewed.CanReopen || reviewed.OutputPath != outputName {
		t.Fatal("the kept candidate could not be reviewed", reviewed)
	}
	page := candidates(request("GET", "file-monitoring/candidates?root=test&purpose=video_replacement&video_id="+videoID, f.adminKey, nil, 200, ""))
	if len(page) != 0 {
		t.Fatal("the picker still offered a closed version for ordinary submission", page)
	}
	request("POST", endpoint, f.adminKey, input(filtered[0], initial.MappingRevision, true), 409, "video_replacement_kept")
	reopened := readDetail(request("POST", endpoint+"/reopen", f.adminKey, keep, 200, "")).Replacement
	if reopened == nil || reopened.ID == kept.ID || reopened.State != "pending_media_check" || reopened.OutputPath != outputName || reopened.CanReopen {
		t.Fatal(reopened)
	}
	retried := readDetail(request("POST", endpoint+"/reopen", f.adminKey, keep, 200, "")).Replacement
	if retried == nil || *retried != *reopened {
		t.Fatal(retried)
	}
	request("POST", endpoint+"/keep", f.adminKey, keep, 409, "video_mapping_changed")
	nowKeep := map[string]any{"root_id": "test", "mapping_revision": initial.MappingRevision, "replacement_id": reopened.ID}
	keptAgain := readDetail(request("POST", endpoint+"/keep", f.adminKey, nowKeep, 200, "")).Replacement
	if keptAgain == nil || keptAgain.State != "kept_current" || !keptAgain.CanReopen || keptAgain.OutputPath != outputName {
		t.Fatal(keptAgain)
	}
	request("POST", endpoint+"/reopen", f.adminKey, keep, 409, "video_mapping_changed")
	for name, want := range map[string][]byte{originalName: original, outputName: output} {
		got, err := os.ReadFile(filepath.Join(f.root, name))
		if err != nil || !bytes.Equal(got, want) {
			t.Fatal("an on-disk file changed", name, err)
		}
	}
	if current := getVideo(f.adminKey); current != initial {
		t.Fatalf("registered source changed: %+v", current)
	}
	active := readDetail(request("POST", endpoint+"/reopen", f.adminKey, nowKeep, 200, "")).Replacement
	if active == nil || active.State != "pending_media_check" {
		t.Fatal(active)
	}
	originalPath := filepath.Join(f.root, originalName)
	recycled := filepath.Join(t.TempDir(), originalName)
	if err := os.Rename(originalPath, recycled); err != nil {
		t.Fatal(err)
	}
	waiting := readDetail(request("GET", endpoint+"?root=test", f.adminKey, nil, 200, ""))
	if waiting.SourceReady || waiting.Replacement == nil || waiting.Replacement.ID != active.ID || waiting.Replacement.OutputPath != outputName {
		t.Fatal("missing original did not preserve the candidate and report the source status", waiting)
	}
	if err := os.Rename(recycled, originalPath); err != nil {
		t.Fatal(err)
	}
	restored := readDetail(request("GET", endpoint+"?root=test", f.adminKey, nil, 200, ""))
	if !restored.SourceReady || restored.Replacement == nil || restored.Replacement.ID != active.ID {
		t.Fatal("restoring the same original did not update the source status", restored)
	}
}
