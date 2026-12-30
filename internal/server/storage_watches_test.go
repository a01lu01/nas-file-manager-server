package server

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/a01lu01/nas-file-manager-server/internal/config"
	"github.com/a01lu01/nas-file-manager-server/internal/files"
	"github.com/a01lu01/nas-file-manager-server/internal/nas"
)

func watchFixture(t *testing.T) (*Server, volumeCatalog, config.Settings) {
	t.Helper()
	f := newFixture(t)
	c := f.cfg.Snapshot()
	c.PublicURL = "https://example.test/nfm/"
	c.NAS = &config.NAS{Server: "127.0.0.1:445", IdentityDirectory: t.TempDir(), SessionMinutes: 60, MaxSessions: 8, MaxConnections: 2}
	c.Administration = &config.Administration{Users: []string{"admin"}, StorageWatches: &config.StoragePolicy{Groups: []string{"staff"}, Roots: []string{"teaching"}}}
	c.ClientDiscovery = &config.ClientDiscovery{SMB: []string{"smb://example.test/"}, WebDAV: []config.ClientWebDAV{{BaseURL: "https://example.test:5300/", SharesAtRoot: true}}}
	c.Roots = append(c.Roots, config.Root{ID: "teaching", ReadOnly: true, Backend: "nas_smb", SMB: &config.SMBRoot{Share: "教学部"}})
	c.Volumes = []config.Volume{{ID: "volume1", Label: "/volume1", Locations: []config.VolumeLocation{{RootID: "teaching", Path: "展示名"}}}}
	c.FileMonitoring = &config.FileMonitoring{Roots: []config.MonitorRoot{{RootID: "teaching", OnDemand: true, VideoRegistration: &config.VideoRegistration{}}}}
	c.FileMonitoring.Defaults()
	c.VideoSharing = &config.VideoSharing{RootIDs: []string{"teaching"}}
	dir := filepath.Join(c.NAS.IdentityDirectory, "samba")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "smb.share.conf"), []byte("[教学部]\npath=/volume1/教学部\n[资料]\npath=/volume1/资料\n[docker]\npath=/volume1/docker\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := c.Validate(); err != nil {
		t.Fatal(err)
	}
	server := &Server{baseConfig: c, store: f.app.store, nas: nas.New(*c.NAS)}
	t.Cleanup(server.nas.Close)
	settings := config.Settings{StorageWatches: []config.StorageWatch{{VolumeID: "volume1", RootID: "teaching", Jobs: true, Finalize: true, Media: true}}}
	return server, server.volumeCatalog(), settings
}

func TestStorageWatchCapabilities(t *testing.T) {
	s, cat, settings := watchFixture(t)
	for _, test := range []struct {
		name        string
		read, write bool
	}{{"no bind", false, false}, {"ro", true, false}, {"rw", true, true}} {
		t.Run(test.name, func(t *testing.T) {
			c, _, states, err := s.resolveStorage(settings, cat, false, func(target string) (bool, bool) {
				if !strings.HasPrefix(target, "/srv/nfm-watches/") || strings.Contains(target, "教学") {
					t.Fatal(target)
				}
				return test.read, test.write
			})
			if err != nil || len(states) != 1 {
				t.Fatal(err, states)
			}
			if len(c.UploadDelegations) != btoi(test.write) || len(c.FileMonitoring.Roots[0].WatchDirectories) != btoi(test.read) {
				t.Fatal(c.UploadDelegations, c.FileMonitoring)
			}
			id := states[0].ResolvedID
			root, _ := configuredRoot(c, id)
			person := nas.Principal(nas.Identity{Name: "alice", Groups: []string{"staff"}}, c.NAS.Rules)
			outside := nas.Principal(nas.Identity{Name: "nobody"}, c.NAS.Rules)
			if root.ReadOnly || id != "teaching" || len(outside.Grants) > 0 || permitted(person, id, "upload_finalize") || permitted(person, id, "upload") != test.write || !permitted(person, id, "move") || permitted(c.Principals[0], id, "jobs") {
				t.Fatal(root, person)
			}
			api := &Server{config: c, store: s.store, nas: s.nas, delegates: map[string]*files.Root{}, deferredKey: make([]byte, 32)}
			if test.write {
				api.delegates[id] = &files.Root{}
			}
			caps := api.rootCapabilities(requestAuth{principal: person, uid: 1025, token: "session", clientID: "app"}, root)
			for _, cap := range []string{"jobs.copy", "jobs.move", "jobs.delete"} {
				if !slices.Contains(caps, cap) {
					t.Fatal(caps)
				}
			}
			for _, cap := range []string{"uploads.smb_deferred_finalize", "uploads.webdav_deferred_finalize"} {
				if slices.Contains(caps, cap) != test.write {
					t.Fatal(caps)
				}
			}
			if !s.baseConfig.Roots[1].ReadOnly || len(s.baseConfig.NAS.Rules) != 0 || len(s.baseConfig.ClientDiscovery.WebDAV[0].Roots) != 0 {
				t.Fatal("changed defaults")
			}
		})
	}
}

func btoi(ok bool) int {
	if ok {
		return 1
	}
	return 0
}

func TestStorageWatchSubtreesUseRealSource(t *testing.T) {
	s, cat, settings := watchFixture(t)
	w := &settings.StorageWatches[0]
	w.Directory = "培训课/冬季 A"
	volumes := s.baseConfig.Snapshot().Volumes
	dynamic := cat["volume1"][1].ID
	volumes[0].Locations = append(volumes[0].Locations, config.VolumeLocation{RootID: dynamic, Directory: "英语", Path: "自定义"})
	settings.Volumes = &volumes
	plans, err := s.watchPlans(settings, cat, false)
	if err != nil || len(plans) != 1 || plans[0].target != "/srv/nfm-watches/888c15d30a5e50609cc15dfa5cd4b283" {
		t.Fatal("host binding mismatch", plans, err)
	}
	settings.StorageWatches = append(settings.StorageWatches, config.StorageWatch{VolumeID: "volume1", RootID: dynamic, LocationDirectory: "英语", Directory: "2026", Jobs: true})
	c, web, status, err := s.resolveStorage(settings, cat, false, func(string) (bool, bool) { return true, true })
	if err != nil || len(status) != 2 || len(web) != 1 {
		t.Fatal(err, web, status)
	}
	if !c.Roots[1].ReadOnly || !c.Roots[2].ReadOnly || permitted(nas.Principal(nas.Identity{Name: "admin"}, c.NAS.Rules), "teaching", "delete") {
		t.Fatal("granted parent")
	}
	for i, want := range []string{"教学部/培训课/冬季 A", "资料/英语/2026"} {
		root, _ := configuredRoot(c, status[i].ResolvedID)
		maps := c.ClientDiscovery.RootMappings(root)
		if len(maps) != 2 || maps[0].Share+"/"+maps[0].Path != want || maps[1].Path != want || root.WatchParent == "" {
			t.Fatal(root, maps)
		}
	}
	volumes[0].Locations[1].Path = "另一个别名"
	_, _, again, err := s.resolveStorage(settings, cat, false, func(string) (bool, bool) { return true, true })
	if err != nil || !reflect.DeepEqual(status, again) {
		t.Fatal("alias retargeted", err)
	}
	settings.StorageWatches = []config.StorageWatch{}
	c, _, status, err = s.resolveStorage(settings, cat, false, watchMount)
	if err != nil || len(status) != 0 || len(c.UploadDelegations) != 0 || len(c.Roots) != 3 || len(c.NAS.Rules) != 0 {
		t.Fatal("disabled watch still active", err)
	}
}

func TestStorageWatchRejectsInvalidSelections(t *testing.T) {
	s, cat, settings := watchFixture(t)
	for _, path := range []string{"/", "../x", "folder//next", ".nfm-internal", "a/@eaDir", "x\\y", "#recycle", "."} {
		settings.StorageWatches[0].Directory = path
		if _, err := s.watchPlans(settings, cat, false); !errors.Is(err, errWatch) {
			t.Fatal(path, err)
		}
	}
	w := settings.StorageWatches[0]
	w.Directory = "A"
	sub := w
	sub.Directory = "a/child"
	for _, set := range [][]config.StorageWatch{{w, sub}, {{VolumeID: "volume1", RootID: cat["volume1"][1].ID, Jobs: true}}, {{VolumeID: "volume1", RootID: "teaching"}}, {{VolumeID: "volume1", RootID: "teaching", LocationDirectory: "invented", Media: true}}} {
		if _, err := s.watchPlans(config.Settings{StorageWatches: set}, cat, false); !errors.Is(err, errWatch) {
			t.Fatal(set, err)
		}
	}
	settings.StorageWatches = []config.StorageWatch{w}
	if err := s.checkWatchAccess(t.Context(), requestAuth{principal: config.Principal{Kind: "administrator"}}, cat, config.Settings{}, settings); !errors.Is(err, os.ErrPermission) {
		t.Fatal("API key changed watch", err)
	}
	if _, _, status, err := s.resolveStorage(settings, nil, true, watchMount); err != nil || len(status) != 0 {
		t.Fatal("offline", err)
	}
	if _, _, _, err := s.resolveStorage(settings, nil, false, watchMount); !errors.Is(err, errWatch) {
		t.Fatal("unavailable", err)
	}
}

func TestStorageWatchRestartResolvesAndRevokes(t *testing.T) {
	s, cat, settings := watchFixture(t)
	base := s.baseConfig.Snapshot()
	base.DataDirectory = filepath.Join(t.TempDir(), "state")
	start := func() *Server {
		app, err := New(base, "")
		if err != nil {
			t.Fatal(err)
		}
		return app
	}
	save := func(app *Server, next config.Settings) {
		raw, err := json.Marshal(next)
		if err != nil {
			t.Fatal(err)
		}
		_, old, err := readConfiguredSettings(t.Context(), app.store)
		if err != nil {
			t.Fatal(err)
		}
		ok, err := app.store.WriteSettings(t.Context(), old, string(raw))
		if err != nil || !ok {
			t.Fatal(err)
		}
	}
	initial := start()
	save(initial, settings)
	if len(initial.storageWatches) != 0 {
		t.Fatal("changed before restart")
	}
	initial.Close()
	active := start()
	if len(active.storageWatches) != 1 || !active.storageWatches[0].ActiveJobs || active.storageWatches[0].ActiveFinalize || active.storageWatches[0].ActiveMedia || len(active.delegates) != 0 {
		t.Fatal("expected only SMB jobs without bind", active.storageWatches)
	}
	save(active, config.Settings{StorageWatches: []config.StorageWatch{}})
	active.Close()
	revoked := start()
	defer revoked.Close()
	if len(revoked.storageWatches) != 0 || !revoked.config.Roots[1].ReadOnly || len(revoked.config.NAS.Rules) > 0 {
		t.Fatal("old permissions survived restart")
	}
	fake := []config.Volume{{ID: "volume1", Label: "/volume1", Locations: []config.VolumeLocation{{RootID: "test", Path: "fake"}}}}
	if err := s.checkVolumeSelections(t.Context(), requestAuth{}, cat, config.Settings{}, config.Settings{Volumes: &fake}); !errors.Is(err, files.ErrInvalidPath) {
		t.Fatal("legacy alias accepted", err)
	}
}

func TestBindingDriftIndependentOfPermissions(t *testing.T) {
	target := "/srv/nfm-watches/" + strings.Repeat("a", 32)
	actual := parseWatchBindings("12 11 0:1 / " + target + " rw,nosuid - btrfs disk rw")
	plan := watchPlan{StorageWatch: config.StorageWatch{Jobs: true, Media: true, Finalize: true}, target: target}
	if bindingsDiffer([]watchPlan{plan}, actual) || !bindingsDiffer(nil, actual) || !bindingsDiffer([]watchPlan{plan}, nil) {
		t.Fatal(actual)
	}
	plan.Finalize = false
	if !bindingsDiffer([]watchPlan{plan}, actual) {
		t.Fatal("stale writable bind")
	}
}
func TestMediaOnlySubdirectoryScope(t *testing.T) {
	s, cat, saved := watchFixture(t)
	saved.StorageWatches[0].MediaDirectory = "courses/2026"
	c, _, statuses, err := s.resolveStorage(saved, cat, false, func(string) (bool, bool) { return true, true })
	if err != nil || len(statuses) != 1 {
		t.Fatal(err)
	}
	watch := c.FileMonitoring.Roots[0].WatchDirectories[0]
	if !watch.Within || watch.Prefix != "courses/2026" || c.UploadDelegations[0].Path != watch.Path || !statuses[0].ActiveJobs {
		t.Fatal(watch)
	}
	for _, bad := range []string{"../x", "@eaDir", "a/#recycle", "/x"} {
		saved.StorageWatches[0].MediaDirectory = bad
		if _, err := s.watchPlans(saved, cat, false); err == nil {
			t.Fatal(bad)
		}
	}
}

func watchMount(target string) (bool, bool) {
	binds, _ := watchBindings()
	return mountedAccess(target, binds)
}

func TestMediaWatchManualHEIFWithoutJobsOrUpload(t *testing.T) {
	s, cat, cfg := watchFixture(t)
	w := &cfg.StorageWatches[0]
	w.Jobs = false
	w.Finalize = false
	w.DisableMonitoring = true
	w.DisableEncoding = true
	w.MediaDirectory = "photos"
	c, _, active, err := s.resolveStorage(cfg, cat, false, func(string) (bool, bool) { return true, false })
	if err != nil {
		t.Fatal(err)
	}
	s.config = c
	s.storageWatches = active
	s.config.MediaVerification = &config.MediaVerification{Workers: []config.MediaVerificationWorker{{FollowMediaWatches: true}}}
	user := nas.Principal(nas.Identity{Name: "admin"}, c.NAS.Rules)
	if !s.mediaFileWriteAllowed(user, "teaching") || permitted(user, "teaching", "upload") || permitted(user, "teaching", "delete") || len(c.FileMonitoring.Roots[0].WatchDirectories) > 0 {
		t.Fatal("manual grant changed unrelated rights", user.Grants)
	}
	for _, name := range []string{"photos/a.heic", "photos/b.heic", "photos/c.heic", "photos/d.heif"} {
		if !s.mediaOperation("teaching", name, "heif") || s.mediaOperation("teaching", name, "encoding") {
			t.Fatal(name)
		}
	}
	for _, name := range []string{"photo/a.heic", "photos2/b.heic", "photos/../d.heif"} {
		if s.mediaOperation("teaching", name, "heif") {
			t.Fatal(name)
		}
	}
	s.storageWatches[0].DisableHEIF = true
	if s.mediaOperation("teaching", "photos/a.heic", "heif") {
		t.Fatal("revoked")
	}
}

func TestMediaSubdirectoryRulesDoNotExpandMount(t *testing.T) {
	w := config.StorageWatch{Media: true, MediaDirectory: "Photos", MediaRules: []config.MediaRule{
		{Directory: "HR", DisableHEIF: true}, {Directory: "HR/public", DisableEncoding: true},
	}}
	s := Server{storageWatches: []watchStatus{{ResolvedID: "scope", MediaReadable: true, StorageWatch: w}}}
	for _, tc := range []struct {
		name        string
		heif, video bool
	}{
		{"Photos/HR/private/x.heic", false, true}, {"Photos/hr/x.heic", false, true}, {"Photos/HR/public/x.heic", true, false},
		{"Photos/HR2/photo.heic", true, true}, {"Other/photo.heic", false, false},
	} {
		if s.mediaOperation("scope", tc.name, "heif") != tc.heif || s.mediaOperation("scope", tc.name, "encoding") != tc.video {
			t.Fatal(tc)
		}
	}
	s.storageWatches[0].DisableHEIF = true
	if s.mediaOperation("scope", "Photos/HR/public/photo.heic", "heif") {
		t.Fatal("child expanded disabled permission")
	}
}
