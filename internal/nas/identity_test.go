package nas

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/a01lu01/nas-file-manager-server/internal/config"
)

func TestIdentityUsesCanonicalNameAndPrimaryGroup(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "passwd"), []byte("root:x:0:0::/:/bin/sh\nguest:x:1025:100::/:/bin/sh\nWenHongyu:x:1039:100::/:/bin/sh\n"), 0600)
	os.WriteFile(filepath.Join(dir, "group"), []byte("users:x:100:\nstaff:x:101:WenHongyu\n"), 0600)
	identity, err := ReadIdentity(dir, "wenhongyu")
	if err != nil || identity.Name != "WenHongyu" || identity.UID != "1039" || len(identity.Groups) != 2 {
		t.Fatal(identity, err)
	}
	for _, name := range []string{"root", "guest", "x/../WenHongyu", "DOMAIN\\WenHongyu", "missing"} {
		if _, err := ReadIdentity(dir, name); err == nil {
			t.Fatal(name)
		}
	}
	principal := Principal(identity, []config.NASRule{{Groups: []string{"users"}, Grants: []config.Grant{{RootID: "one", Permissions: []string{"read"}}}}, {Users: []string{"WenHongyu"}, Grants: []config.Grant{{RootID: "one", Permissions: []string{"list", "read"}}}}})
	if !strings.HasPrefix(principal.ID, "nas-1039-") || len(principal.Grants) != 1 || len(principal.Grants[0].Permissions) != 2 {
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
