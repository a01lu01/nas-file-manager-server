package config

import "testing"

func TestMediaVerificationPolicyRequiresSeparateScopedWorker(t *testing.T) {
	cfg := testConfig(t.TempDir())
	cfg.FileMonitoring = &FileMonitoring{Roots: []MonitorRoot{{RootID: "test", Path: cfg.Roots[0].Path}}}
	cfg.FileMonitoring.Defaults()
	cfg.Principals = append(cfg.Principals, Principal{ID: "media", Kind: "worker", KeySHA256: KeyHash("test-worker-secret"), Enabled: true})
	cfg.MediaVerification = &MediaVerification{Workers: []MediaVerificationWorker{{PrincipalID: "media", RootIDs: []string{"test"}}}}
	if err := cfg.Validate(); err != nil {
		t.Fatal(err)
	}
	cfg.MediaVerification.ReviewMailTo = "review@example.invalid"
	if cfg.Validate() == nil {
		t.Fatal("review mail without transport accepted")
	}
	cfg.SMTP = &SMTP{Address: "smtp.example.invalid:465", From: "sender@example.invalid", ImplicitTLS: true}
	if err := cfg.Validate(); err != nil {
		t.Fatalf("review mail depends on account provisioning: %v", err)
	}
	snapshot := cfg.Snapshot()
	snapshot.MediaVerification.Workers[0].RootIDs[0] = "outside"
	if cfg.MediaVerification.Workers[0].RootIDs[0] != "test" {
		t.Fatal("shared policy mutation")
	}
	snapshot.SMTP.From = "mutated@example.invalid"
	if cfg.SMTP.From != "sender@example.invalid" {
		t.Fatal("shared transport mutation")
	}
	for _, change := range []func(*Config){
		func(value *Config) { value.FileMonitoring = nil },
		func(value *Config) { value.MediaVerification.Workers[0].PrincipalID = "oa" },
		func(value *Config) { value.MediaVerification.Workers[0].RootIDs = []string{"test", "test"} },
		func(value *Config) { value.MediaVerification.Workers[0].RootIDs = []string{"missing"} },
		func(value *Config) { value.MediaVerification.MaxNodeLeases = 5 },
		func(value *Config) { value.MediaVerification.MaxReadStreams = -1 },
		func(value *Config) {
			value.Principals[1].Grants = []Grant{{RootID: "test", Permissions: []string{"read"}}}
		},
	} {
		candidate := cfg.Snapshot()
		change(&candidate)
		if err := candidate.Validate(); err == nil {
			t.Fatal("accepted unsafe worker scope or limits")
		}
	}
	cfg.Principals[1].Enabled = false
	if err := cfg.Validate(); err != nil {
		t.Fatal("could not revoke a configured node without removing its scope", err)
	}
}
