package config

import (
	"path/filepath"
	"testing"
)

func nasConfig(t *testing.T) Config {
	t.Helper()
	c := testConfig(t.TempDir())
	c.Principals = nil
	c.PublicURL = "https://nfm.example.test"
	c.NAS = &NAS{Server: "192.0.2.1:445", IdentityDirectory: filepath.Join(t.TempDir(), "identity"), SessionMinutes: 60, MaxSessions: 16, MaxConnections: 4, Rules: []NASRule{{Groups: []string{"users"}, Grants: []Grant{{RootID: "test", Permissions: []string{"list", "read", "jobs", "copy", "delete", "upload"}}}}}}
	c.Roots = []Root{{ID: "test", Backend: "nas_smb", SMB: &SMBRoot{Share: "Data", Prefix: "project"}}}
	return c
}

func TestNASConfigurationScopeAndSnapshot(t *testing.T) {
	c := nasConfig(t)
	if err := c.Validate(); err != nil {
		t.Fatal(err)
	}
	copy := c.Snapshot()
	copy.NAS.Rules[0].Groups[0] = "other"
	copy.NAS.Rules[0].Grants[0].Permissions[0] = "other"
	copy.Roots[0].SMB.Prefix = "other"
	if c.NAS.Rules[0].Groups[0] != "users" || c.NAS.Rules[0].Grants[0].Permissions[0] != "list" || c.Roots[0].SMB.Prefix != "project" {
		t.Fatal("configuration mutated through snapshot")
	}
	for _, edit := range []func(*Config){
		func(c *Config) { c.PublicURL = "http://192.0.2.1:8787" },
		func(c *Config) { c.PublicURL = "https://user:password@nfm.example.test" },
		func(c *Config) { c.Roots[0].SMB.Prefix = "../other" },
		func(c *Config) {
			c.Roots = append(c.Roots, Root{ID: "overlap", Backend: "nas_smb", SMB: &SMBRoot{Share: "data", Prefix: "PROJECT/nested"}})
		},
		func(c *Config) {
			c.Principals = []Principal{{ID: "oa", Kind: "application", Enabled: true, KeySHA256: KeyHash("test"), Grants: []Grant{{RootID: "test", Permissions: []string{"read"}}}}}
		},
		func(c *Config) { c.NAS.Rules[0].Grants[0].RootID = "other" },
	} {
		value := nasConfig(t)
		edit(&value)
		if value.Validate() == nil {
			t.Fatal("invalid NAS config accepted")
		}
	}
}

func TestUploadDelegationRequiresAnIndependentNASRootMapping(t *testing.T) {
	c := nasConfig(t)
	c.UploadDelegations = []UploadDelegation{{RootID: "test", Path: filepath.Join(t.TempDir(), "files")}}
	c.NAS.Rules[0].Grants[0].Permissions = append(c.NAS.Rules[0].Grants[0].Permissions, "upload_finalize", "upload_cleanup")
	if err := c.Validate(); err != nil {
		t.Fatal(err)
	}
	copy := c.Snapshot()
	copy.UploadDelegations[0].Path = "changed"
	if c.UploadDelegations[0].Path == "changed" {
		t.Fatal("shared delegation snapshot")
	}
	for _, change := range []func(*Config){
		func(c *Config) { c.UploadDelegations[0].RootID = "unknown" },
		func(c *Config) { c.UploadDelegations[0].Path = c.DataDirectory },
		func(c *Config) { c.UploadDelegations[0].Path = "/" },
		func(c *Config) { c.Roots[0].ReadOnly = true },
		func(c *Config) { c.UploadDelegations = append(c.UploadDelegations, c.UploadDelegations[0]) },
	} {
		value := c.Snapshot()
		change(&value)
		if value.Validate() == nil {
			t.Fatal("accepted unsafe delegation")
		}
	}
}

func TestUploadEventsAreExplicitAndSnapshotIndependent(t *testing.T) {
	c := nasConfig(t)
	c.UploadEvents = &UploadEvents{RootIDs: []string{"test"}, MaxRecords: 10000, RetentionDays: 7}
	if err := c.Validate(); err != nil {
		t.Fatal(err)
	}
	copy := c.Snapshot()
	copy.UploadEvents.RootIDs[0] = "changed"
	if c.UploadEvents.RootIDs[0] != "test" {
		t.Fatal("shared event policy")
	}
	for _, edit := range []func(*Config){
		func(c *Config) { c.UploadEvents.RootIDs = []string{"missing"} },
		func(c *Config) { c.UploadEvents.RootIDs = []string{"test", "test"} },
		func(c *Config) { c.UploadEvents.MaxRecords = 0 },
		func(c *Config) { c.UploadEvents.RetentionDays = 366 },
		func(c *Config) { c.Roots[0].ReadOnly = true },
	} {
		value := c.Snapshot()
		edit(&value)
		if value.Validate() == nil {
			t.Fatal("invalid event policy accepted")
		}
	}
}

func TestFileMonitoringMappingAndBudgets(t *testing.T) {
	c := nasConfig(t)
	c.FileMonitoring = &FileMonitoring{Roots: []MonitorRoot{{RootID: "test", Path: filepath.Join(t.TempDir(), "files")}}}
	c.FileMonitoring.Defaults()
	if m := c.FileMonitoring; m.MaxDirectories != 16384 || m.MaxTotalDirectories != 65536 || m.ScanEntryBudget != 5000 {
		t.Fatal("incorrect watch defaults", m)
	}
	old := FileMonitoring{MaxDirectories: 2048, MaxTotalDirectories: 8192}
	old.Defaults()
	if old.MaxDirectories != 2048 || old.MaxTotalDirectories != 8192 {
		t.Fatal("explicit quotas changed")
	}
	if err := c.Validate(); err != nil {
		t.Fatal(err)
	}
	copy := c.Snapshot()
	copy.FileMonitoring.Roots[0].Path = "changed"
	if c.FileMonitoring.Roots[0].Path == "changed" {
		t.Fatal("shared monitoring policy")
	}
	for _, change := range []func(*Config){
		func(c *Config) { c.FileMonitoring.Roots[0].RootID = "missing" },
		func(c *Config) { c.FileMonitoring.Roots[0].Path = c.DataDirectory },
		func(c *Config) { c.FileMonitoring.Roots[0].Path = "/" },
		func(c *Config) { c.FileMonitoring.MaxDirectories = MaxWatchDirectories + 1 },
		func(c *Config) { c.FileMonitoring.MaxTotalDirectories = MaxTotalWatchDirectories + 1 },
		func(c *Config) { c.FileMonitoring.MaxPending = 0 },
		func(c *Config) { c.FileMonitoring.MaxChanges = -1 },
		func(c *Config) { c.FileMonitoring.ChangeRetentionDays = 366 },
		func(c *Config) { c.FileMonitoring.Roots = append(c.FileMonitoring.Roots, c.FileMonitoring.Roots[0]) },
	} {
		value := c.Snapshot()
		change(&value)
		if value.Validate() == nil {
			t.Fatal("invalid monitor policy accepted")
		}
	}
}
