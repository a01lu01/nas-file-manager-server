package server

import (
	"github.com/a01lu01/nas-file-manager-server/internal/config"
	"slices"
	"testing"
)

func TestOAAccessEstimates(t *testing.T) {
	a := nasAccount{ID: "X", State: "enabled", Name: "staff", Groups: []string{"team", "users"}}
	share := []shareAccessEntry{{"team", "group", "rw"}}
	if shareLevel(a, share) != "rw" || shareLevel(a, append(share, shareAccessEntry{"staff", "user", "na"})) != oaDeny {
		t.Fatal("share precedence")
	}
	self := nasACL{Directory: true, Rules: []nasACLRule{{OwnerType: "group", OwnerName: "team", Type: "allow", Permission: map[string]bool{"read_data": true, "write_data": true}, Inherit: map[string]bool{"this_folder": true}}}}
	if got := pathAssessment(a, "rw", oaAllow, self, nasACL{}, false); got["read"] != "allow" || got["write"] != "allow" || got["delete"] != "unknown" {
		t.Fatal(got)
	}
	self.Rules = append(self.Rules, nasACLRule{OwnerType: "user", OwnerName: "staff", Type: "deny", Permission: map[string]bool{"write_data": true}, Inherit: map[string]bool{"this_folder": true}})
	if got := pathAssessment(a, "rw", oaAllow, self, nasACL{}, false); got["create"] != "deny" || got["write"] != "deny" {
		t.Fatal(got)
	}
	if got := pathAssessment(a, "ro", oaDeny, self, nasACL{}, false); got["read"] != "deny" || got["rename"] != "deny" {
		t.Fatal(got)
	}
	p := groupDelta{ID: "X", Add: []string{"new"}, Remove: []string{"team"}}
	allowed := []string{"team", "new"}
	v, ok := planGroups(a, p, allowed)
	if !ok || !slices.Equal(v.Keep, []string{"users"}) {
		t.Fatal(v)
	}
	a.Groups = []string{"users"}
	next, ok := planGroups(a, p, allowed)
	if !ok || next.Revision == v.Revision || len(next.Remove) != 0 || !slices.Equal(next.Add, []string{"new"}) {
		t.Fatal(next)
	}
	p.Add = []string{"team"}
	if _, ok := planGroups(a, p, allowed); ok {
		t.Fatal("conflicting plan")
	}
}

func TestOAReadScopeUsesOnlyVerifiedMounts(t *testing.T) {
	s := Server{applicationMounts: []applicationMount{
		{id: "live", aclRoot: "smb", available: true, verifiedBase: "/volume1/Team"},
		{id: "offline", verifiedBase: "/volume1/Private"},
		{id: "label", available: true, label: "/volume1/Other"},
	}}
	cfg := &config.AccountManagement{}
	s.config.Administration = &config.Administration{Accounts: cfg}
	if s.grantBase("live") != "" {
		t.Fatal("missing share authority")
	}
	cfg.Shares = []string{"Team", "Private", "Other"}
	if s.grantBase("live") != "/volume1/Team" || s.grantBase("offline") != "" || s.grantBase("label") != "" {
		t.Fatal("dynamic grant scope")
	}
	cfg.ACLRoots = map[string]string{"manual": "/volume2/Other"}
	if s.grantBase("live") != "" {
		t.Fatal("explicit scope bypass")
	}
	if m := s.oaBases(&config.AccountManagement{}); len(m) != 1 || m["live"] != "/volume1/Team" {
		t.Fatal(m)
	}
	if m := s.oaBases(&config.AccountManagement{ACLRoots: map[string]string{"manual": "/volume2/Other"}}); len(m) != 1 || m["live"] != "" {
		t.Fatal("explicit ACL scope bypassed")
	}
}
