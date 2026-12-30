package nas

import (
	"github.com/a01lu01/nas-file-manager-server/internal/config"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestUGOSExplicitIdentityAndRevocation(t *testing.T) {
	d := t.TempDir()
	write := func(name, b string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(d, name), []byte(b), 0600); err != nil {
			t.Fatal(err)
		}
	}
	const raw = "User:x:1000:1000::/:/bin/sh\n"
	write("passwd", raw)
	write("group", "staff:x:1000:\n")
	cfg := config.NAS{Platform: "ugos", IdentityDirectory: d, MaxConnections: 1, Rules: []config.NASRule{{Users: []string{"User", "guest", "system", "daemon"}, Grants: []config.Grant{{RootID: "test", Permissions: []string{"read"}}}}}}
	if _, err := ReadIdentity(d, "User"); err == nil {
		t.Fatal("DSM UID boundary changed")
	}
	id, err := ReadAccount(cfg, "user")
	if err != nil || id.UID != "1000" {
		t.Fatal(err)
	}
	p := Principal(id, cfg.Rules)
	if _, ok := ResolveAccountOwner(cfg, p.ID); !ok {
		t.Fatal("owner missing")
	}
	m := New(cfg)
	defer m.Close()
	token := strings.Repeat("x", 43)
	m.sessions[tokenHash(token)] = Session{Principal: p, Expires: time.Now().Add(time.Minute)}
	if _, ok := m.Lookup(token); !ok {
		t.Fatal("login")
	}
	write("passwd", raw+"second:x:1000:1000::/:/bin/sh\n")
	if _, ok := m.Lookup(token); ok {
		t.Fatal("duplicate UID still active")
	}
	write("passwd", "guest:x:1001:1000::/:/bin/sh\nunknown:x:1002:1000::/:/bin/sh\nsystem:x:900:1000::/:/bin/sh\ndaemon:x:1010:1000::/:/usr/sbin/nologin\n")
	for _, name := range []string{"User", "unknown", "guest", "system", "daemon"} {
		if _, e := ReadAccount(cfg, name); e == nil {
			t.Fatal(name)
		}
	}
	if err := os.Mkdir(filepath.Join(d, "index"), 0700); err != nil {
		t.Fatal(err)
	}
	write("index/ugos-shares.conf", "[Dept]\npath = /volume2/Dept\n[bad]\npath = /volume2/bad\navailable=no\n")
	if len(VolumeFolders(d)) != 0 || len(PlatformFolders(d, "ugos")) != 1 {
		t.Fatal("platform share isolation")
	}
}
