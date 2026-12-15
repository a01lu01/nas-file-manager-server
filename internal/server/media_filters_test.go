package server

import (
	"encoding/json"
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
