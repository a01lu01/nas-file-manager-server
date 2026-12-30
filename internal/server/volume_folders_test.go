package server

import (
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/a01lu01/nas-file-manager-server/internal/config"
	"github.com/a01lu01/nas-file-manager-server/internal/nas"
)

func TestVolumeFolderCatalogAndRestart(t *testing.T) {
	for _, platform := range []string{"dsm", "ugos"} {
		t.Run(platform, func(t *testing.T) { checkFolderCatalog(t, platform) })
	}
}

func checkFolderCatalog(t *testing.T, platform string) {
	f := newFixture(t)
	c := f.cfg
	c.PublicURL = "https://example.test/"
	c.NAS = &config.NAS{Server: "127.0.0.1:445", IdentityDirectory: t.TempDir(), SessionMinutes: 60, MaxSessions: 8, MaxConnections: 2}
	c.NAS.Platform = platform
	c.Administration = &config.Administration{Users: []string{"admin"}}
	c.Roots = append(c.Roots, config.Root{ID: "teaching", Backend: "nas_smb", SMB: &config.SMBRoot{Share: "教学部"}}, config.Root{ID: "pilot", Backend: "nas_smb", SMB: &config.SMBRoot{Share: "docker", Prefix: "tests/one"}})
	c.Volumes = []config.Volume{{ID: "volume1", Label: "/volume1", Locations: []config.VolumeLocation{{RootID: "teaching", Path: "教学部"}, {RootID: "pilot", Path: "docker/tests/one"}}}}
	if err := c.Validate(); err != nil {
		t.Fatal(err)
	}
	sub, index := "samba", "smb.share.conf"
	if platform == "ugos" {
		sub, index = "index", "ugos-shares.conf"
	}
	dir := filepath.Join(c.NAS.IdentityDirectory, sub)
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	data := "[教学部]\npath=/volume1/教学部\n[docker]\npath=/volume1/docker\n[课程]\npath=/volume1/课程\n[other]\npath=/volume2/other\n"
	if err := os.WriteFile(filepath.Join(dir, index), []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	server := &Server{baseConfig: c}
	catalog := server.volumeCatalog()
	options := catalog["volume1"]
	if len(options) != 3 || options[0].ID != "teaching" || !options[1].Scoped || options[2].Path != "课程" {
		t.Fatal(catalog)
	}
	if _, ok := catalog.lookup("volume1", options[1].ID); ok {
		t.Fatal("must not expand a scoped share")
	}
	if _, ok := catalog.lookup("volume2", options[2].ID); ok {
		t.Fatal("cross-volume lookup")
	}
	if got := configuredLocation(c, c.Roots[2]); got["path"] != "docker/tests/one" {
		t.Fatal(got)
	}
	v := c.Snapshot().Volumes
	v[0].Locations = append(v[0].Locations, config.VolumeLocation{RootID: options[2].ID, Path: "自定义路径", Directory: "中文/课程 A"})
	saved := config.Settings{Volumes: &v}
	applied, ids, err := server.applyVolumeSettings(saved, catalog, false)
	if err != nil || len(ids) != 1 {
		t.Fatal(err, ids)
	}
	actual := applied.Volumes[0].Locations[2]
	def, ok := configuredRoot(applied, actual.RootID)
	if !ok || def.ID != ids[0] || def.SMB.Share != "课程" || def.SMB.Prefix != "中文/课程 A" || !def.ReadOnly || actual.Directory != "" || actual.Path != "自定义路径" {
		t.Fatal(def, actual)
	}
	if len(c.Roots) != 3 || v[0].Locations[2].Directory == "" || len(applied.NAS.Rules) != 0 {
		t.Fatal("base config or stored setting modified")
	}
	server.webVolumeRoots = ids
	session := nas.Session{Name: "admin", Principal: config.Principal{Enabled: true}}
	if p := server.webPrincipal(session); !permitted(p, ids[0], "list") || !permitted(p, ids[0], "read") || permitted(p, ids[0], "upload") || permitted(p, ids[0], "delete") {
		t.Fatal("invalid web grant")
	}
	session.ClientID = "app"
	if len(server.webPrincipal(session).Grants) != 0 {
		t.Fatal("unexpected native grant")
	}
	session.ClientID, session.Name = "", "other"
	if len(server.webPrincipal(session).Grants) != 0 {
		t.Fatal("unexpected user grant")
	}
	saved.Galleries = &[]config.Gallery{{ID: "gallery", RootID: actual.RootID, Directory: "album", Label: "Books"}}
	loaded, again, err := server.applyVolumeSettings(saved, server.volumeCatalog(), true)
	if err != nil || !slices.Equal(ids, again) || len(loaded.Roots) != 4 || len(loaded.Galleries) != 1 || loaded.Galleries[0].RootID != actual.RootID {
		t.Fatal(err, again)
	}
	// Simulate disabling the selected share without dropping the stored gallery.
	if err := os.WriteFile(filepath.Join(dir, index), []byte("[课程]\npath=/volume1/课程\navailable = no\n"), 0600); err != nil {
		t.Fatal(err)
	}
	disabled := server.volumeCatalog()
	if len(disabled["volume1"]) != 0 {
		t.Fatal("disabled share offered for selection")
	}
	offline, mounted, err := server.applyVolumeSettings(saved, disabled, true)
	if err != nil || len(mounted) != 0 || len(offline.Roots) != 3 || len(offline.Volumes[0].Locations) != 2 || len(offline.Galleries) != 0 || len(*saved.Galleries) != 1 {
		t.Fatal("restart with missing share", err, mounted)
	}
	if _, _, err := server.applyVolumeSettings(saved, nil, false); err == nil {
		t.Fatal("stale share saved")
	}
	if err := os.WriteFile(filepath.Join(dir, index), []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	if _, recovered, err := server.applyVolumeSettings(saved, server.volumeCatalog(), true); err != nil || !slices.Equal(recovered, ids) {
		t.Fatal("share did not reappear under original scope", err)
	}
	v[0].Locations[2].Directory = "../private"
	if _, _, err := server.applyVolumeSettings(saved, catalog, false); err == nil {
		t.Fatal("invalid directory saved")
	}
}

func TestSettingsFoldersAdminOnlyAndPaged(t *testing.T) {
	f := newFixture(t)
	for i := range 102 {
		if err := os.Mkdir(filepath.Join(f.root, fmt.Sprintf("目录 %03d", i)), 0700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(f.root, "file.jpg"), []byte("x"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(f.root, filepath.Join(f.root, "link")); err != nil {
		t.Fatal(err)
	}
	grants := []config.Grant{{RootID: "test", Permissions: []string{"list"}}}
	const endpoint = "/api/v1/admin/settings/folders?volume_id=volume1&root_id=test&path="
	fetch := func(key, path string, want int) []byte {
		t.Helper()
		code, body, _ := f.request("GET", endpoint+path, key, "", nil)
		if code != want {
			t.Fatalf("%d want %d %s", code, want, body)
		}
		return body
	}
	fetch("", ".", 401)
	fetch(f.key, ".", 403)
	fetch(f.adminKey, ".", 403)
	cfg := f.cfg.Snapshot()
	cfg.Principals[1].Grants = grants
	f.app.setCredentials(cfg.Principals)
	fetch(f.adminKey, "..", 400)
	var p struct {
		Folders []string
		More    bool
	}
	if err := json.Unmarshal(fetch(f.adminKey, ".", 200), &p); err != nil || len(p.Folders) != 100 || !p.More || p.Folders[0] != "目录 000" {
		t.Fatal(err, len(p.Folders), p.More)
	}
	if err := json.Unmarshal(fetch(f.adminKey, ".&after="+url.QueryEscape(p.Folders[99]), 200), &p); err != nil || p.More || !slices.Equal(p.Folders, []string{"目录 100", "目录 101"}) {
		t.Fatal(err, p)
	}
	if err := json.Unmarshal(fetch(f.adminKey, url.QueryEscape("目录 100"), 200), &p); err != nil || len(p.Folders) != 0 {
		t.Fatal(err, p)
	}
}

func TestSettingsFolderSelectionChecksSourceBeforeSaving(t *testing.T) {
	f := newFixture(t)
	cfg := f.cfg.Snapshot()
	cfg.Principals[1].Grants = []config.Grant{{RootID: "test", Permissions: []string{"list"}}}
	f.app.setCredentials(cfg.Principals)
	for _, directory := range []string{"中文 A", "B"} {
		if err := os.Mkdir(filepath.Join(f.root, directory), 0700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(f.root, "test.jpg"), []byte("data"), 0600); err != nil {
		t.Fatal(err)
	}
	save := func(entries ...config.VolumeLocation) int {
		t.Helper()
		volumes := []config.Volume{{ID: "volume1", Label: "/volume1", Locations: entries}}
		input, err := json.Marshal(map[string]any{"revision": config.KeyHash(""), "settings": config.Settings{Volumes: &volumes}})
		if err != nil {
			t.Fatal(err)
		}
		code, _, _ := f.request("POST", "/api/v1/admin/settings", f.adminKey, string(input), map[string]string{"Content-Type": "application/json"})
		return code
	}
	for _, invalid := range []string{"not-present", "test.jpg", "../B"} {
		if code := save(config.VolumeLocation{RootID: "test", Directory: invalid, Path: "别名"}); code == 200 {
			t.Fatal("invalid source saved", invalid)
		}
	}
	a := config.VolumeLocation{RootID: "test", Directory: "中文 A", Path: "别名/一"}
	b := config.VolumeLocation{RootID: "test", Directory: "B", Path: "别名/二"}
	if code := save(a, config.VolumeLocation{RootID: "test", Directory: "中文 A/sub", Path: "另一个位置"}); code != 400 {
		t.Fatal("overlap", code)
	}
	if code := save(a, b); code != 200 {
		t.Fatal("save", code)
	}
	settings, _, err := readConfiguredSettings(t.Context(), f.app.store)
	if err != nil || settings.Volumes == nil || len(*settings.Volumes) != 1 || !slices.Equal((*settings.Volumes)[0].Locations, []config.VolumeLocation{a, b}) {
		t.Fatal(err, settings)
	}
}
