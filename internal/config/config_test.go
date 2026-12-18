package config

import (
	"path/filepath"
	"strings"
	"testing"
)

func testConfig(directory string) Config {
	return Config{ListenAddress: "127.0.0.1:8787", DataDirectory: filepath.Join(directory, "db"), ConcurrentJobs: 1,
		MaxQueuedJobs: 100, MaxUploadBytes: 1 << 30, MaxActiveUploads: 128, Roots: []Root{{ID: "test", Path: filepath.Join(directory, "files"), Backend: "delegated_local"}},
		Principals: []Principal{{ID: "oa", Kind: "application", Enabled: true, KeySHA256: KeyHash("nfm.oa.test"), Grants: []Grant{{RootID: "test", Permissions: []string{"list", "read"}}}}}}
}

func TestValidation(t *testing.T) {
	tests := []struct {
		name string
		edit func(*Config)
	}{
		{"unknown backend", func(c *Config) { c.Roots[0].Backend = "nas_acl" }},
		{"host root", func(c *Config) { c.Roots[0].Path = "/" }},
		{"data inside root", func(c *Config) { c.DataDirectory = filepath.Join(c.Roots[0].Path, "db") }},
		{"short overlap", func(c *Config) { c.DataDirectory = filepath.Join(c.Roots[0].Path, "a") }},
		{"nested roots", func(c *Config) {
			c.Roots = append(c.Roots, Root{ID: "other", Path: filepath.Join(c.Roots[0].Path, "a"), Backend: "delegated_local"})
		}},
		{"unknown permission", func(c *Config) { c.Principals[0].Grants[0].Permissions = []string{"root"} }},
		{"bad key", func(c *Config) { c.Principals[0].KeySHA256 = "secret" }},
		{"duplicate principal", func(c *Config) { c.Principals = append(c.Principals, c.Principals[0]) }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := testConfig(t.TempDir())
			tt.edit(&c)
			if c.Validate() == nil {
				t.Fatal("accepted invalid configuration")
			}
		})
	}
	if err := testConfig(t.TempDir()).Validate(); err != nil {
		t.Fatal(err)
	}
}

func TestStrictJSON(t *testing.T) {
	for _, input := range []string{`{"typo":true}`, `{} {}`, `{"roots":[]`} {
		if _, err := Decode(strings.NewReader(input)); err == nil {
			t.Fatal("accepted", input)
		}
	}
}

func TestVideoManagementDoesNotBelongToApplicationOrWorkerKeys(t *testing.T) {
	for _, kind := range []string{"administrator", "application", "worker"} {
		t.Run(kind, func(t *testing.T) {
			cfg := testConfig(t.TempDir())
			cfg.Principals[0].Kind = kind
			cfg.Principals[0].Grants[0].Permissions = append(cfg.Principals[0].Grants[0].Permissions, VideoManage)
			if err := cfg.Validate(); (err == nil) != (kind == "administrator") {
				t.Fatal(kind, err)
			}
		})
	}
	cfg := nasConfig(t)
	cfg.NAS.Rules = append(cfg.NAS.Rules, NASRule{Users: []string{"LocalManager"}, Grants: []Grant{{RootID: "test", Permissions: []string{VideoManage}}}})
	if err := cfg.Validate(); err != nil {
		t.Fatal(err)
	}
}

func TestTrustedOriginsValidation(t *testing.T) {
	origin := func(scheme, rest string) string { return scheme + "://" + rest }
	lan := origin("http", "127.0.0.1:8787")
	tlsOrigin := origin("https", "nfm.example.test:8443")

	cfg := testConfig(t.TempDir())
	cfg.TrustedOrigins = []string{lan, tlsOrigin}
	if err := cfg.Validate(); err != nil {
		t.Fatalf("unexpected error for valid trusted_origins: %v", err)
	}
	snapshot := cfg.Snapshot()
	snapshot.TrustedOrigins[0] = origin("http", "localhost:8787")
	if cfg.TrustedOrigins[0] != lan {
		t.Fatal("Snapshot did not clone TrustedOrigins")
	}

	invalid := []string{
		"",
		"*",
		origin("http", "*"),
		origin("https", "*.example.test"),
		lan + "/",
		lan + "/nfm",
		lan + "?a=1",
		lan + "#frag",
		origin("http", "user:pass@127.0.0.1:8787"),
		origin("ftp", "127.0.0.1:8787"),
		"127.0.0.1:8787",
	}
	for _, value := range invalid {
		c := testConfig(t.TempDir())
		c.TrustedOrigins = []string{value}
		if err := c.Validate(); err == nil {
			t.Fatalf("accepted invalid trusted_origin %q", value)
		}
	}
}

func TestAccountManagementOptionalPrefixProtectedUsersAndOperations(t *testing.T) {
	acct := &AccountManagement{
		Username:       "nfm-acct-svc",
		UsersPrefix:    "",
		ProtectedUsers: []string{"ceo", "IT-Backup"},
	}
	for _, allowed := range []string{"zhangsan", "li.si", "wang_wu", "chen-01"} {
		if !acct.AllowsUser(allowed) {
			t.Fatalf("expected %q to be allowed when user_prefix is empty", allowed)
		}
	}
	for _, blocked := range []string{"admin", "ADMIN", "guest", "root", "nfm-acct-svc", "ceo", "CEO", "it-backup"} {
		if acct.AllowsUser(blocked) {
			t.Fatalf("expected protected or builtin user %q to be blocked", blocked)
		}
	}

	if !ValidAccountOperations([]string{"read", "create", "groups", "permissions", "profile", "credentials", "state"}) {
		t.Fatal("expected all known account operations to be valid")
	}
	if !ValidAccountOperations(nil) || !ValidAccountOperations([]string{}) {
		t.Fatal("expected empty account operations list to be valid")
	}
	if ValidAccountOperations([]string{""}) || ValidAccountOperations([]string{"read", "read"}) || ValidAccountOperations([]string{"unknown"}) {
		t.Fatal("accepted invalid account operations list")
	}
}
