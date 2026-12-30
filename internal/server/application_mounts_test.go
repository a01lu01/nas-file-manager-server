package server

import (
	"encoding/json"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/a01lu01/nas-file-manager-server/internal/config"
	"github.com/a01lu01/nas-file-manager-server/internal/files"
	"github.com/a01lu01/nas-file-manager-server/internal/monitor"
	"github.com/a01lu01/nas-file-manager-server/internal/store"
)

func TestApplicationMountCatalogueAndGrants(t *testing.T) {
	f := newFixture(t)
	s := f.app
	s.stopJobs()
	s.jobWorkers.Wait()
	setup, cat, settings := watchFixture(t)
	cfg, _, states, err := setup.resolveStorage(settings, cat, false, func(string) (bool, bool) { return true, true })
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	states[0].target = dir
	cfg.Roots = append(cfg.Roots, config.Root{ID: "other", Backend: "nas_smb", ReadOnly: true, SMB: &config.SMBRoot{Share: "Private"}})
	cfg.Volumes[0].Locations = append(cfg.Volumes[0].Locations, config.VolumeLocation{RootID: "other", Path: "只显示"})
	s.config = cfg
	s.storageWatches = states
	s.initApplicationMounts()
	s.startJobs()
	if len(s.applicationMounts) != 2 || !s.applicationMounts[0].available || s.applicationMounts[1].available {
		t.Fatal(s.applicationMounts)
	}
	id := s.applicationMounts[0].id
	if s.rootSlots[id] == nil || s.rootSlots[id] != s.rootSlots["teaching"] {
		t.Fatal("not serialized with NAS")
	}
	for _, name := range []string{"@eaDir", "#recycle", ".nfm-private", "office.txt"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("hello"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(f.root, filepath.Join(dir, "escape")); err != nil {
		t.Fatal(err)
	}
	call := func(method, url, key, body string, want int) string {
		t.Helper()
		status, reply, _ := f.request(method, "/api/v1/"+url, key, body, map[string]string{"Idempotency-Key": "oa-mount-upload"})
		if status != want {
			t.Fatalf("%s %s: got %d, want %d: %.240s", method, url, status, want, reply)
		}
		return string(reply)
	}
	const admin = "admin/applications"
	reg := call("GET", admin, f.adminKey, "", 200)
	if !strings.Contains(reg, id) || !strings.Contains(reg, "只显示") || strings.Contains(reg, dir) || strings.Contains(reg, "Private") {
		t.Fatal(reg)
	}
	var result struct{ Key, Revision string }
	if err := json.Unmarshal([]byte(reg), &result); err != nil {
		t.Fatal(err)
	}
	var key string
	save := func(grants []config.Grant, show bool, status int) {
		t.Helper()
		data, _ := json.Marshal(map[string]any{"id": "collector", "label": "Office", "enabled": true, "existing": key != "", "revision": result.Revision, "show_mounts": show, "grants": grants})
		reply := call("POST", admin, f.adminKey, string(data), status)
		if status >= 400 {
			return
		}
		result.Key = ""
		if err := json.Unmarshal([]byte(reply), &result); err != nil {
			t.Fatal(err)
		}
		if key == "" {
			key = result.Key
			if key == "" {
				t.Fatal("missing key")
			}
		} else if result.Key != "" {
			t.Fatal("unexpected key rotation")
		}
	}
	old := []config.Grant{{RootID: "test", Permissions: []string{"list", "read", "upload", "delete", "copy", "jobs"}}}
	grant := func(id string, perms ...string) []config.Grant {
		return append(slices.Clone(old), config.Grant{RootID: id, Permissions: perms})
	}
	save(old, false, 201)
	for _, other := range []string{key, f.key, f.adminKey, f.workerKey} {
		if strings.Contains(call("GET", "roots", other, "", 200), id) {
			t.Fatal("catalog not opted in")
		}
	}
	save(old, true, 200)
	listing := call("GET", "roots", key, "", 200)
	var scope struct {
		Roots []struct {
			ID                        string
			Permissions, Capabilities []string
			CatalogOnly               bool `json:"catalog_only"`
		}
		Volumes []config.Volume
	}
	if err := json.Unmarshal([]byte(listing), &scope); err != nil || len(scope.Roots) != 3 || len(scope.Roots[0].Permissions) != 6 || len(scope.Volumes) != 0 || strings.Contains(listing, dir) || !strings.Contains(listing, "展示名") || !strings.Contains(listing, "只显示") {
		t.Fatal(listing)
	}
	for _, item := range scope.Roots[1:] {
		if !item.CatalogOnly || item.Permissions == nil || item.Capabilities == nil || len(item.Capabilities)+len(item.Permissions) > 0 {
			t.Fatal(item)
		}
	}
	list := "files?root=" + id + "&path=."
	content := "files/content?root=" + id + "&path=office.txt"
	mkdir := `{"root_id":"` + id + `","path":"收集"}`
	upload := `{"root_id":"` + id + `","path":"收集/report.txt","size_bytes":3}`
	call("GET", list, key, "", 403)
	call("GET", content, key, "", 403)
	call("POST", "directories", key, mkdir, 403)
	call("POST", "uploads", key, upload, 403)
	for _, bad := range [][]config.Grant{grant(id, "delete", "jobs"), grant(id, "copy", "jobs"), grant(id, "video_share"), grant(id, "list", "list"), grant(s.applicationMounts[1].id, "list"), grant("teaching", "list"), append(grant(id, "read"), config.Grant{RootID: id, Permissions: []string{"upload"}})} {
		save(bad, true, 400)
	}
	save(grant(id, "list"), true, 200)
	filesList := call("GET", list, key, "", 200)
	if strings.Contains(filesList, "@eaDir") || strings.Contains(filesList, "#recycle") || strings.Contains(filesList, ".nfm-private") || !strings.Contains(filesList, "office.txt") {
		t.Fatal(filesList)
	}
	call("GET", content, key, "", 403)
	call("POST", "directories", key, mkdir, 403)
	roots := call("GET", "roots", key, "", 200)
	if err := json.Unmarshal([]byte(roots), &scope); err != nil || len(scope.Volumes) != 1 || len(scope.Volumes[0].Locations) != 1 || scope.Volumes[0].Locations[0].RootID != id {
		t.Fatal(roots)
	}
	save(grant(id, "read"), true, 200)
	call("GET", list, key, "", 403)
	if call("GET", content, key, "", 200) != "hello" {
		t.Fatal("unexpected data")
	}
	call("GET", "files/content?root="+id+"&path=@eaDir", key, "", 400)
	if status, _, _ := f.request("GET", "/api/v1/files/stat?root="+id+"&path=escape", key, "", nil); status == 200 {
		t.Fatal("symlink")
	}
	save(grant(id, "upload"), true, 200)
	call("GET", list, key, "", 403)
	call("GET", content, key, "", 403)
	call("POST", "directories", key, strings.Replace(mkdir, "收集", "#recycle/bad", 1), 400)
	call("POST", "directories", key, mkdir, 201)
	var u uploadView
	if err := json.Unmarshal([]byte(call("POST", "uploads", key, upload, 201)), &u); err != nil {
		t.Fatal(err)
	}
	route := "uploads/" + u.ID
	call("PUT", route+"/content?offset=0", key, "ab", 200)
	call("PUT", route+"/content?offset=2", key, "c", 200)
	call("POST", route+"/complete", key, "", 200)
	if b, err := os.ReadFile(filepath.Join(dir, "收集", "report.txt")); err != nil || string(b) != "abc" {
		t.Fatal(err)
	}
	save(grant(id, "list", "read", "upload"), false, 200)
	call("GET", list, key, "", 200)
	call("GET", content, key, "", 200)
	if strings.Contains(call("GET", "roots", key, "", 200), "只显示") {
		t.Fatal("ungranted names should be hidden")
	}
	call("POST", "file-deletions", key, `{"root_id":"`+id+`","source_path":"office.txt"}`, 403)
	save(old, true, 200)
	call("GET", list, key, "", 403)
	call("GET", content, key, "", 403)
	call("POST", "uploads", key, upload, 403)
	save([]config.Grant{}, true, 200)
	if strings.Contains(call("GET", "roots", key, "", 200), `"id":"test"`) {
		t.Fatal("catalogue leaked a static grant")
	}
}

func TestMountIdentityAndUnavailableGrants(t *testing.T) {
	s, cat, settings := watchFixture(t)
	snapshot := func(read, write bool, edit func(*Server)) *Server {
		t.Helper()
		cfg, _, states, err := s.resolveStorage(settings, cat, false, func(string) (bool, bool) { return read, write })
		if err != nil {
			t.Fatal(err)
		}
		states[0].target = t.TempDir()
		item := &Server{config: cfg, storageWatches: states, roots: map[string]*files.Root{}}
		if edit != nil {
			edit(item)
		}
		item.initApplicationMounts()
		t.Cleanup(func() { item.Close() })
		return item
	}
	active := snapshot(true, true, nil)
	id := active.applicationMounts[0].id
	app := managedApp{Principal: config.Principal{ID: "office", Kind: "application", Enabled: true, KeySHA256: config.KeyHash("app")}, MountGrants: []config.Grant{{RootID: id, Permissions: []string{"list", "read", "upload"}}}}
	for _, row := range []struct {
		server *Server
		rights int
	}{
		{active, 3}, {snapshot(true, false, nil), 2}, {snapshot(false, false, nil), 0},
		{snapshot(true, true, func(s *Server) { s.config.Volumes[0].Locations[0].Path = "重命名" }), 3},
		{snapshot(true, true, func(s *Server) { s.storageWatches[0].Directory = "sub" }), 0},
		{snapshot(true, true, func(s *Server) { s.config.Volumes[0].Locations[0].Directory = "new" }), 0},
		{snapshot(true, false, func(s *Server) { s.storageWatches[0].MediaDirectory = "sub" }), 0},
	} {
		effective, err := row.server.mergedApplicationPrincipals(row.server.config.Principals, []managedApp{app})
		if err != nil {
			t.Fatal(err)
		}
		current := effective[len(effective)-1]
		n := 0
		for _, g := range current.Grants {
			n += len(g.Permissions)
		}
		if n != row.rights {
			t.Fatalf("rights %d, want %d", n, row.rights)
		}
	}
}

func TestMountPolicyInheritanceAndJobs(t *testing.T) {
	f := newFixture(t)
	s := f.app
	s.stopJobs()
	s.jobWorkers.Wait()
	setup, cat, settings := watchFixture(t)
	cfg, _, states, err := setup.resolveStorage(settings, cat, false, func(string) (bool, bool) { return true, true })
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	states[0].target = dir
	cfg.FileMonitoring.Roots[0].WatchDirectories = nil
	s.config = cfg
	s.storageWatches = states
	s.initApplicationMounts()
	s.monitor.Close()
	s.monitor, err = monitor.New(s.applicationMonitoring(), s.store)
	if err != nil {
		t.Fatal(err)
	}
	s.startJobs()
	id := s.applicationMounts[0].id
	call := func(method, route, key string, body any, want int) string {
		t.Helper()
		raw, _ := json.Marshal(body)
		if body == nil {
			raw = nil
		}
		status, data, _ := f.request(method, "/api/v1/"+route, key, string(raw), map[string]string{"Idempotency-Key": "policy-test-" + route})
		if status != want {
			t.Fatalf("%s got %d want %d: %.200s", route, status, want, data)
		}
		return string(data)
	}
	const admin = "admin/applications"
	var result struct{ Key, Revision string }
	if err = json.Unmarshal([]byte(call("GET", admin, f.adminKey, nil, 200)), &result); err != nil {
		t.Fatal(err)
	}
	var key string
	save := func(p mountPolicy, status int) {
		t.Helper()
		reply := call("POST", admin, f.adminKey, map[string]any{"id": "policy", "label": "OA", "enabled": true, "existing": key != "", "revision": result.Revision, "show_mounts": true, "grants": []config.Grant{}, "mount_policy": p}, status)
		if status >= 400 {
			return
		}
		result.Key = ""
		if json.Unmarshal([]byte(reply), &result) != nil {
			t.Fatal("application save")
		}
		if key == "" {
			key = result.Key
			if key == "" {
				t.Fatal("key missing")
			}
		} else if result.Key != "" {
			t.Fatal("key changed")
		}
	}
	all := []string{"list", "read", "upload", "jobs", "delete", "copy", "move", config.VideoShare}
	block := config.Grant{RootID: id, Permissions: []string{}}
	for _, bad := range []mountPolicy{
		{all, nil}, {nil, []config.Grant{}}, {all, []config.Grant{block, block}},
		{all, []config.Grant{{RootID: "teaching", Permissions: all}}},
		{all, []config.Grant{{RootID: id, Permissions: nil}}},
		{all, []config.Grant{{RootID: id, Permissions: []string{"move"}}}},
		{[]string{"list", "list"}, []config.Grant{}}, {[]string{"video_share", "read"}, []config.Grant{}},
		{[]string{"upload_finalize"}, []config.Grant{}},
	} {
		save(bad, 400)
	}
	p := mountPolicy{all, []config.Grant{block}}
	save(p, 201)
	list := "files?root=" + id + "&path=."
	call("GET", list, key, nil, 403)
	if !strings.Contains(call("GET", "roots", key, nil, 200), `"catalog_only":true`) {
		t.Fatal("empty exception lost")
	}
	p.Overrides[0].Permissions = []string{"list"}
	save(p, 200)
	call("GET", list, key, nil, 200)
	mkdir := map[string]string{"root_id": id, "path": "inbox"}
	call("GET", "files/archive?root="+id+"&path=inbox", key, nil, 403)
	call("POST", "directories", key, mkdir, 403)
	share := map[string]string{"root_id": id, "kind": "folder", "path": "inbox"}
	call("POST", "files/share", key, share, 403)
	p.Overrides = []config.Grant{}
	save(p, 200)
	f.key = key
	roots := call("GET", "roots", key, nil, 200)
	for _, cap := range []string{"jobs.copy", "jobs.move", "jobs.delete", "shares.create", "uploads.http"} {
		if !strings.Contains(roots, cap) {
			t.Fatalf("missing %s: %.900s", cap, roots)
		}
	}
	call("POST", "directories", key, mkdir, 201)
	call("GET", "files?root=test&path=.", key, nil, 403)
	call("GET", "files?root=teaching&path=.", key, nil, 403)
	if err = os.WriteFile(filepath.Join(dir, "inbox", "report.txt"), []byte("ok"), 0600); err != nil {
		t.Fatal(err)
	}
	var link fileShareResult
	if err = json.Unmarshal([]byte(call("POST", "files/share", key, share, 201)), &link); err != nil || link.ID == "" {
		t.Fatal(err)
	}
	if !strings.Contains(call("GET", "shares", key, nil, 200), link.ID) {
		t.Fatal("share not listed")
	}
	token := path.Base(link.URL)
	if _, _, _, release, ok := s.openPublicFolder(t.Context(), token); !ok {
		t.Fatal("link inaccessible")
	} else {
		release()
	}
	withoutSharing := mountPolicy{[]string{"read", "list"}, []config.Grant{}}
	save(withoutSharing, 200)
	if _, _, _, release, ok := s.openPublicFolder(t.Context(), token); ok {
		release()
		t.Fatal("link still active after removing share permission")
	}
	save(p, 200)
	call("POST", "shares/"+link.ID+"/revoke", key, map[string]string{"kind": "folder"}, 200)
	call("POST", "files/share", key, map[string]string{"root_id": id, "kind": "folder", "path": "#recycle"}, 400)
	submit := func(route, from, to string) {
		t.Helper()
		current, err := s.roots[id].Stat(from)
		if err != nil {
			t.Fatal(err)
		}
		q := jobRequest{RootID: id, Source: from, SourceVersion: current.Version}
		if to != "" {
			q.TargetParent = "."
			q.TargetName = "#recycle"
			call("POST", route, key, q, 400)
			q.TargetName = to
		}
		var job store.Job
		if err = json.Unmarshal([]byte(call("POST", route, key, q, 202)), &job); err != nil {
			t.Fatal(err)
		}
		if done := f.waitJob(job.ID); done.State != "succeeded" {
			t.Fatalf("%s %s %s %s", route, done.State, done.ErrorCode, done.Result)
		}
	}
	t.Run("collect-rename-query-zip", func(t *testing.T) { checkOACollectAndArchive(t, f, id, dir) })
	p.Permissions = append(slices.Clone(all), config.TrainingRead, config.TrainingProgress)
	save(p, 200)
	t.Run("preserve-course-on-move", func(t *testing.T) { checkOACourseMove(t, f, id, dir) })
	save(mountPolicy{Permissions: all, Overrides: []config.Grant{}}, 200)
	submit("file-copies", "inbox", "archive")
	submit("file-moves", "archive", "draft")
	submit("file-deletions", "draft", "")
	if data, err := os.ReadFile(filepath.Join(dir, "inbox", "report.txt")); err != nil || string(data) != "ok" {
		t.Fatal(err)
	}
	save(mountPolicy{[]string{}, []config.Grant{}}, 200)
	call("GET", list, key, nil, 403)
	call("GET", "files/search?root="+id, key, nil, 403)
	call("POST", "files/share", key, share, 403)
}
func TestNewMountPolicyIsLimitedByBinding(t *testing.T) {
	p := &mountPolicy{[]string{"list", "read", "upload", "jobs", "move", "video_share"}, []config.Grant{}}
	app := managedApp{MountPolicy: p}
	s := &Server{roots: map[string]*files.Root{"first": {}, "next": {}}, applicationMounts: []applicationMount{{id: "first", available: true, readOnly: true}, {id: "offline"}}}
	s.applicationMounts = append(s.applicationMounts, applicationMount{id: "next", available: true, sharing: true})
	got := s.activeMountGrants(app)
	if len(got) != 2 || !slices.Equal(got[0].Permissions, []string{"list", "read"}) || !slices.Equal(got[1].Permissions, p.Permissions) {
		t.Fatal(got)
	}
	if len(s.activeMountGrants(managedApp{})) != 0 {
		t.Fatal("legacy app gained access")
	}
}
