package server

import (
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/a01lu01/nas-file-manager-server/internal/config"
	"github.com/a01lu01/nas-file-manager-server/internal/store"
)

func TestMediaFilterSettingsBoundariesAndAuth(t *testing.T) {
	f := newFixture(t)
	uri := "/api/v1/admin/settings"
	for _, route := range []string{"storage", "history"} {
		status, _, _ := f.request("POST", "/api/v1/admin/media-center/"+route, f.key, "{}", nil)
		if status != 403 {
			t.Fatal(status, route)
		}
	}
	get := func() (reply struct {
		Revision string
		Settings config.Settings
	}) {
		code, b, _ := f.request("GET", uri, f.adminKey, "", nil)
		if code != 200 || json.Unmarshal(b, &reply) != nil {
			t.Fatal(code)
		}
		return
	}
	before := get()
	save := func(rev, values string, want int) {
		t.Helper()
		status, b, _ := f.request("POST", uri, f.adminKey, `{"revision":"`+rev+`","settings":`+values+`}`, nil)
		if status != want {
			t.Fatal(status, string(b))
		}
	}
	for _, bad := range []string{`"default":{"max_bytes":-1}`, `"default":{"min_bytes":0}`, `"default":{"skip_bitrate_bps":0}`, `"default":{"min_bytes":50,"max_bytes":49}`, `"roots":{"absent":{"min_bytes":1}}`, `"retain_hours":0`, `"retain_hours":9000`, `"default":{"min_bytes":1.1}`} {
		save(before.Revision, `{"media_filters":{`+bad+`}}`, 400)
	}
	save(before.Revision, `{"media_filters":{"default":{"max_bytes":0},"retain_hours":48},"media_since":{"untrusted":1}}`, 200)
	save(before.Revision, "{}", 412)
	next := get()
	if next.Settings.MediaSince["untrusted"] != 0 {
		t.Fatal("accepted client timestamp")
	}
	save(next.Revision, `{}`, 200)
	if v := get().Settings.MediaFilters; v == nil || *v.Default.MaxBytes != 0 || *v.RetainHours != 48 {
		t.Fatal(v)
	}
}
func TestMediaSettings029HandoffRoundTrip(t *testing.T) {
	raw, e := os.ReadFile("../../docs/fixtures/media-029.json")
	if e != nil {
		t.Fatal(e)
	}
	var fixture struct {
		Response struct {
			Settings config.Settings `json:"settings"`
		} `json:"settings_response"`
	}
	if e = json.Unmarshal(raw, &fixture); e != nil {
		t.Fatal(e)
	}
	filters := fixture.Response.Settings.MediaFilters
	if filters == nil || filters.Plan == nil || len(filters.Plan.Folders) != 2 {
		t.Fatal("invalid fixture")
	}
	// Verify cross-language sample data against the actual configuration merger.
	cfg := config.Config{MediaVerification: &config.MediaVerification{OutputStorage: &config.MediaOutputStorage{CapacityBytes: 256 << 20, ReserveBytes: 1 << 20}},
		FileMonitoring: &config.FileMonitoring{Roots: []config.MonitorRoot{{RootID: "training", AutomaticMedia: &config.AutomaticMedia{Directory: ".", MinBytes: 1, MaxBytes: 256 << 20, SkipBitrateBPS: 1, Profile: config.MediaEncodingProfile{Name: "test", Revision: strings.Repeat("a", 64)}}}}}}
	if e = cfg.ApplyMediaFilters(filters); e != nil {
		t.Fatal(e)
	}
	if cfg.MediaVerification.OutputStorage.CapacityBytes != 10<<30 {
		t.Fatal("quota")
	}
	for name, target := range map[string]string{"课程/样本.mov": "成品", "课程/公开课/样本.mov": "课程/公开课"} {
		opt := filters.Plan.Resolve("training", name)
		parent, filename, enabled := automaticTarget(opt, name)
		if !enabled || parent != target || filename != "样本_压缩.mp4" {
			t.Fatal(parent, filename, enabled)
		}
		rule := *cfg.FileMonitoring.AutomaticMediaFor("training")
		opt.Apply(&rule)
		if rule.MaxBytes != 0 || rule.MinBytes != 104857600 || rule.AcceptName("样片.mov") != (target != "成品") {
			t.Fatal(rule)
		}
	}
	f := newFixture(t)
	uri := "/api/v1/admin/settings"
	get := func() (result struct {
		Revision string
		Settings config.Settings
	}) { code, b, _ := f.request("GET", uri, f.adminKey, "", nil); if code != 200 || json.Unmarshal(b, &result) != nil {
		t.Fatal(code)
	}; return }
	filters.Plan.Folders = nil
	filters.CapacityBytes = nil
	filters.AutoReclaim = true
	filters.CompressedSuffixes = new("")
	data, e := json.Marshal(map[string]any{"revision": get().Revision, "settings": fixture.Response.Settings})
	if e != nil {
		t.Fatal(e)
	}
	code, reply, _ := f.request("POST", uri, f.adminKey, string(data), nil)
	if code != 200 {
		t.Fatal(code, string(reply))
	}
	saved := get().Settings.MediaFilters
	if saved == nil || saved.CompressedSuffixes == nil || *saved.CompressedSuffixes != "" || !saved.AutoReclaim || saved.Plan.Global.ResolvedSaveMode() != "stage" || *saved.Plan.Global.Size.MaxBytes != 0 {
		t.Fatal("lost empty, zero, stage or retention setting")
	}
	if f.app.autoReclaimEnabled() {
		t.Fatal("applied before restart")
	}
}

func TestMediaRuleStampAndFrozenLease(t *testing.T) {
	rule := config.AutomaticMedia{Directory: "course", Dispatch: "manual", MinBytes: 1, MaxBytes: 128 << 20, SkipBitrateBPS: 3_000_000,
		Profile: config.MediaEncodingProfile{Name: "course", Revision: strings.Repeat("a", 64)}}
	app := Server{config: config.Config{FileMonitoring: &config.FileMonitoring{Roots: []config.MonitorRoot{{RootID: "a", AutomaticMedia: &rule}, {RootID: "b", AutomaticMedia: &rule}}},
		MediaVerification: &config.MediaVerification{OutputStorage: &config.MediaOutputStorage{CapacityBytes: 256 << 20, ReserveBytes: 1 << 30}}}}
	var saved config.Settings
	if err := json.Unmarshal([]byte(`{"media_filters":{"default":{"max_bytes":134217728},"roots":{"a":{"max_bytes":0,"assess_manual":true}},"capacity_bytes":1073741824}}`), &saved); err != nil {
		t.Fatal(err)
	}
	resolved := app.config.Snapshot()
	if err := resolved.ApplyMediaFilters(saved.MediaFilters); err != nil {
		t.Fatal(err)
	}
	app.stampMediaRules(&saved, config.Settings{}, resolved, 150)
	active := resolved.FileMonitoring.AutomaticMediaFor("a")
	if saved.MediaSince["a"] != 150 || saved.MediaSince["b"] != 0 || !saved.MediaFilters.Assess("a") || saved.MediaFilters.Assess("b") || active.MaxBytes != 0 || rule.MaxBytes != 128<<20 || app.config.MediaVerification.OutputStorage.CapacityBytes != 256<<20 {
		t.Fatal("inheritance", saved)
	}
	scope := store.MediaAssessmentScope{RootID: "a", RootRevision: "mount", Rule: *active, RuleRevision: active.Revision()}
	check := store.MediaCheck{RootID: "a", Inputs: store.MediaCheckInputs{Source: store.VideoAsset{RootRevision: "mount"}, Profile: rule.Profile, Assessment: &store.MediaAssessmentInput{Policy: &rule, RuleRevision: rule.Revision(), SkipBitrateBPS: rule.SkipBitrateBPS}}}
	if !scopeMatchesAssessment(scope, check) {
		t.Fatal("new rule interrupted existing lease")
	}
	legacy := *check.Inputs.Assessment
	legacy.Policy = nil
	old := check
	old.Inputs.Assessment = &legacy
	if !scopeMatchesAssessment(scope, old) {
		t.Fatal("legacy lease lost")
	}
	old.Inputs.Source.RootRevision = "other"
	if scopeMatchesAssessment(scope, old) {
		t.Fatal("legacy lease crossed a mount")
	}
	scope.Rule.Directory = "changed"
	if scopeMatchesAssessment(scope, check) {
		t.Fatal("old scope accepted")
	}
}
