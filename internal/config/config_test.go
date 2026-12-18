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

func TestAccountManagementGroupsSourceAndExcludedGroups(t *testing.T) {
	baseAccount := func() *AccountManagement {
		return &AccountManagement{
			DSMURL:       "https://dsm.example.test:5001",
			Username:     "nfm-acct-svc",
			PasswordFile: "/run/secrets/dsm-pass",
		}
	}

	// 1. 默认与静态模式向后兼容
	staticAcct := baseAccount()
	staticAcct.Groups = []string{"classroom"}
	if staticAcct.EffectiveGroupsSource() != "static" || staticAcct.UsesDSMGroups() {
		t.Fatalf("expected default groups_source to be static")
	}
	if err := staticAcct.Validate(); err != nil {
		t.Fatalf("expected valid static account management config, got %v", err)
	}

	// 2. 方式 B（dsm 模式）配合 excluded_groups 通过校验，并检查 Snapshot 深拷贝
	cfg := testConfig(t.TempDir())
	dsmAcct := baseAccount()
	dsmAcct.GroupsSource = "dsm"
	dsmAcct.ExcludedGroups = []string{"legacy-temp", "IT-Hidden"}
	if dsmAcct.EffectiveGroupsSource() != "dsm" || !dsmAcct.UsesDSMGroups() {
		t.Fatalf("expected dsm groups_source to be active")
	}
	if err := dsmAcct.Validate(); err != nil {
		t.Fatalf("expected valid dsm groups_source config, got %v", err)
	}
	cfg.Administration = &Administration{Users: []string{"nfm-admin"}, Accounts: dsmAcct}
	snap := cfg.Snapshot()
	snap.Administration.Accounts.ExcludedGroups[0] = "mutated"
	if cfg.Administration.Accounts.ExcludedGroups[0] != "legacy-temp" {
		t.Fatal("Snapshot did not clone ExcludedGroups")
	}

	// 3. AllowsGroupName 永久硬排除内置群组及 excluded_groups（大小写不敏感）
	for _, blocked := range []string{"administrators", "ADMINISTRATORS", "users", "Users", "http", "HTTP", "root", "legacy-temp", "LEGACY-TEMP", "it-hidden", "", " bad "} {
		if dsmAcct.AllowsGroupName(blocked) {
			t.Fatalf("expected group %q to be rejected by AllowsGroupName", blocked)
		}
	}
	for _, allowed := range []string{"dept-rd", "sales_team", "市场部"} {
		if !dsmAcct.AllowsGroupName(allowed) {
			t.Fatalf("expected group %q to be allowed by AllowsGroupName", allowed)
		}
	}

	// 4. dsm 模式与非空 groups 互斥、非法 groups_source、重复或非法 excluded_groups 均拦截
	conflict := baseAccount()
	conflict.GroupsSource = "dsm"
	conflict.Groups = []string{"classroom"}
	if err := conflict.Validate(); err == nil {
		t.Fatal("expected error when groups_source=dsm and groups is non-empty")
	}

	badSource := baseAccount()
	badSource.GroupsSource = "ldap"
	if err := badSource.Validate(); err == nil {
		t.Fatal("expected error for unsupported groups_source")
	}

	dupExcluded := baseAccount()
	dupExcluded.GroupsSource = "dsm"
	dupExcluded.ExcludedGroups = []string{"temp", "TEMP"}
	if err := dupExcluded.Validate(); err == nil {
		t.Fatal("expected error for duplicate excluded_groups")
	}
}

