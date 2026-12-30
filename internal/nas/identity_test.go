package nas

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/a01lu01/nas-file-manager-server/internal/config"
)

func TestIdentityUsesCanonicalNameAndPrimaryGroup(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "passwd"), []byte("root:x:0:0::/:/bin/sh\nguest:x:1025:100::/:/bin/sh\nExampleUser:x:12002:100::/:/bin/sh\n"), 0600)
	os.WriteFile(filepath.Join(dir, "group"), []byte("users:x:100:\nstaff:x:101:ExampleUser\n"), 0600)
	identity, err := ReadIdentity(dir, "exampleuser")
	if err != nil || identity.Name != "ExampleUser" || identity.UID != "12002" || len(identity.Groups) != 2 {
		t.Fatal(identity, err)
	}
	for _, name := range []string{"root", "guest", "x/../ExampleUser", "DOMAIN\\ExampleUser", "missing"} {
		if _, err := ReadIdentity(dir, name); err == nil {
			t.Fatal(name)
		}
	}
	principal := Principal(identity, []config.NASRule{{Groups: []string{"users"}, Grants: []config.Grant{{RootID: "one", Permissions: []string{"read"}}}}, {Users: []string{"ExampleUser"}, Grants: []config.Grant{{RootID: "one", Permissions: []string{"list", "read"}}}}})
	if !strings.HasPrefix(principal.ID, "nas-12002-") || len(principal.Grants) != 1 || len(principal.Grants[0].Permissions) != 2 {
		t.Fatal(principal)
	}
}

func TestExpiredAndRevokedBrowserSessions(t *testing.T) {
	m := New(config.NAS{MaxConnections: 2})
	defer m.Close()
	token := "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	m.sessions[tokenHash(token)] = Session{Expires: time.Now().Add(time.Minute)}
	if _, ok := m.Lookup(token); !ok {
		t.Fatal("active token")
	}
	m.Logout(token)
	if _, ok := m.Lookup(token); ok {
		t.Fatal("revoked token")
	}
	m.sessions[tokenHash(token)] = Session{Expires: time.Now().Add(-time.Minute)}
	if _, ok := m.Lookup(token); ok {
		t.Fatal("expired token")
	}
}

func TestNASVideoManagementIsAnExplicitRootGrant(t *testing.T) {
	rules := []config.NASRule{
		{Groups: []string{"users"}, Grants: []config.Grant{{RootID: "shared", Permissions: []string{"list", "read"}}, {RootID: "other", Permissions: []string{"list", "read"}}}},
		{Users: []string{"VideoManager"}, Grants: []config.Grant{{RootID: "shared", Permissions: []string{config.VideoManage}}}},
	}
	manager := Principal(Identity{Name: "VideoManager", UID: "1500", Groups: []string{"users"}}, rules)
	reader := Principal(Identity{Name: "Reader", UID: "1501", Groups: []string{"users"}}, rules)
	if len(manager.Grants) != 2 || len(reader.Grants) != 2 ||
		!slices.Equal(manager.Grants[0].Permissions, []string{"list", "read", config.VideoManage}) ||
		!slices.Equal(manager.Grants[1].Permissions, []string{"list", "read"}) ||
		!slices.Equal(reader.Grants[0].Permissions, []string{"list", "read"}) ||
		!slices.Equal(reader.Grants[1].Permissions, []string{"list", "read"}) {
		t.Fatal(manager.Grants, reader.Grants)
	}
}
