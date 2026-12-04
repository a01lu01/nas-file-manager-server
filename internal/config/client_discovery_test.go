package config

import "testing"

func discoverableNAS(t *testing.T) Config {
	t.Helper()
	c := nasConfig(t)
	c.PublicURL = "https://nas.example.test:5301/nfm-dev/"
	c.ClientDiscovery = &ClientDiscovery{
		SMB: []string{"smb://nas.example.test/"},
		WebDAV: []ClientWebDAV{{BaseURL: "https://nas.example.test:5300/dav/",
			Roots: []ClientWebDAVRoot{{RootID: "test", Path: "Data/project 中文"}}}},
	}
	return c
}

func TestClientDiscoverySnapshotAndMappings(t *testing.T) {
	c := discoverableNAS(t)
	if err := c.Validate(); err != nil {
		t.Fatal(err)
	}
	mappings := c.ClientDiscovery.RootMappings(c.Roots[0])
	if len(mappings) != 2 || mappings[0].Protocol != "smb" || mappings[0].Share != "Data" ||
		mappings[0].Path != "project" || mappings[1].Protocol != "webdav" || mappings[1].Path != "Data/project 中文" {
		t.Fatalf("unexpected root bindings: %+v", mappings)
	}
	copy := c.Snapshot()
	copy.ClientDiscovery.SMB[0] = "smb://other.example.test/"
	copy.ClientDiscovery.WebDAV[0].Roots[0].Path = "wrong"
	if c.ClientDiscovery.SMB[0] == copy.ClientDiscovery.SMB[0] ||
		c.ClientDiscovery.WebDAV[0].Roots[0].Path == copy.ClientDiscovery.WebDAV[0].Roots[0].Path {
		t.Fatal("client discovery snapshot shares mutable config")
	}
}

func TestClientDiscoveryRejectsAmbiguousOrUntrustedEndpoints(t *testing.T) {
	for name, change := range map[string]func(*Config){
		"http public address":             func(c *Config) { c.PublicURL = "http://127.0.0.1/" },
		"missing public prefix separator": func(c *Config) { c.PublicURL = "https://nas.example.test" },
		"duplicate SMB":                   func(c *Config) { c.ClientDiscovery.SMB = append(c.ClientDiscovery.SMB, "smb://NAS.EXAMPLE.TEST:445/") },
		"SMB share in endpoint":           func(c *Config) { c.ClientDiscovery.SMB[0] += "Data/" },
		"encoded traversal":               func(c *Config) { c.ClientDiscovery.WebDAV[0].BaseURL += "%2e%2e/" },
		"query":                           func(c *Config) { c.ClientDiscovery.WebDAV[0].BaseURL += "?redirect=another" },
		"credentials":                     func(c *Config) { c.ClientDiscovery.WebDAV[0].BaseURL = "https://user:pass@nas.example.test/" },
		"wrong root":                      func(c *Config) { c.ClientDiscovery.WebDAV[0].Roots[0].RootID = "unregistered" },
		"parent directory":                func(c *Config) { c.ClientDiscovery.WebDAV[0].Roots[0].Path = "Data/../other" },
		"overlap across WebDAV bases": func(c *Config) {
			c.ClientDiscovery.WebDAV = append(c.ClientDiscovery.WebDAV, ClientWebDAV{
				BaseURL: "https://nas.example.test:5300/",
				Roots:   []ClientWebDAVRoot{{RootID: "test", Path: "dav/Data"}},
			})
		},
	} {
		t.Run(name, func(t *testing.T) {
			c := discoverableNAS(t)
			change(&c)
			if err := c.Validate(); err == nil {
				t.Fatal("expected an invalid discovery configuration")
			}
		})
	}
}
