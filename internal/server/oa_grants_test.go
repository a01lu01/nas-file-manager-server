package server

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestOATemporaryGrantDeltaAndRecovery(t *testing.T) {
	l := lifecycleLab(t)
	l.app.managementSettings().ACLRoots = map[string]string{"test": "/volume1/demo"}
	if e := os.Mkdir(filepath.Join(l.root, "collect"), 0700); e != nil {
		t.Fatal(e)
	}
	l.cfg.Principals[0].Grants[0].Permissions = append(l.cfg.Principals[0].Grants[0].Permissions, "oa_direct")
	l.app.setCredentials(l.cfg.Principals)
	l.mu.Lock()
	l.acl = []nasACLRule{{Type: "allow", OwnerName: "student", OwnerType: "user", Inherit: map[string]bool{"this_folder": true, "all_descendants": true}, Permission: map[string]bool{"read_data": true}}, {Type: "allow", OwnerName: "team", OwnerType: "group", Inherit: map[string]bool{}, Permission: map[string]bool{"read_attr": true}}}
	baseline := grantSignature(l.acl)
	l.mu.Unlock()
	now := time.Now().UnixMilli()
	request := func(key string, until int64) string {
		t.Helper()
		st, b, _ := l.request("POST", "/api/v1/nas/temporary-grants", l.key, fmt.Sprintf(`{"root_id":"test","directory":"collect","mode":"write","account":"student","expires_ms":%d}`, until), map[string]string{"X-NFM-Actor": "hr", "X-NFM-Ticket": "case", "Idempotency-Key": key})

		var response struct {
			ID    string `json:"grant_id"`
			State string `json:"state"`
		}
		if st != 200 || json.Unmarshal(b, &response) != nil || response.State != "active" {
			t.Fatal(st, string(b))
		}
		return response.ID
	}
	one := request("access-001", now+60000)
	two := request("access-002", now+90000)
	if one == two || request("access-001", now+60000) != one {
		t.Fatal("idempotency")
	}
	for range 2 {
		if v := l.do(t, "DELETE", "temporary-grants/"+one, nil, 200); v["state"] != "revoked" {
			t.Fatal(v)
		}
	}
	l.mu.Lock()
	if grantSignature(l.acl) == baseline {
		t.Error("prematurely revoked overlapping grant")
	}
	for _, rule := range l.acl {
		if rule.Permission["delete"] || rule.Permission["delete_sub"] {
			t.Error("unwanted delete right")
		}
	}
	l.mu.Unlock()
	if e := os.WriteFile(filepath.Join(l.root, "collect/a.txt"), []byte("hello"), 0600); e != nil {
		t.Fatal(e)
	}
	st, b, _ := l.request("POST", "/api/v1/transfer-tickets", l.key, `{"root_id":"test","path":"collect/a.txt","purpose":"download","grant_id":"`+two+`"}`, nil)
	var ticket struct{ Endpoint, Token string }
	if st != 201 || json.Unmarshal(b, &ticket) != nil {
		t.Fatal(st, string(b))
	}
	if st, _, _ := l.request("GET", "/api/v1/"+ticket.Endpoint, ticket.Token, "", nil); st != 200 {
		t.Fatal(st)
	}
	ctx := context.Background()
	g, e := l.app.store.TemporaryGrant(ctx, "oa", two, "")
	if e != nil {
		t.Fatal(e)
	}
	syncGrant := func(offline bool) {
		l.mu.Lock()
		l.offline = offline
		l.mu.Unlock()
		l.app.temporaryGrantIO.Lock()
		defer l.app.temporaryGrantIO.Unlock()
		l.app.reconcileGrantScope(ctx, g.Scope, now+100000)
	}
	syncGrant(true)
	if v := l.do(t, "GET", "temporary-grants/"+two, nil, 200); v["state"] != "revoking" {
		t.Fatal(v)
	}
	if st, _, _ := l.request("GET", "/api/v1/"+ticket.Endpoint, ticket.Token, "", nil); st != 403 {
		t.Fatal(st)
	}
	syncGrant(false)
	if v := l.do(t, "GET", "temporary-grants/"+two, nil, 200); v["state"] != "expired" {
		t.Fatal(v)
	}
	l.mu.Lock()
	if grantSignature(l.acl) != baseline {
		t.Error("original direct/group permission changed")
	}
	l.mu.Unlock()
	third := request("access-003", now+120000)
	l.mu.Lock()
	for _, rule := range l.acl {
		if rule.OwnerName == "student" {
			rule.Permission["delete"] = true
		}
	}
	manual := grantSignature(l.acl)
	l.mu.Unlock()
	if v := l.do(t, "DELETE", "temporary-grants/"+third, nil, 200); v["state"] != "needs_verification" {
		t.Fatal(v)
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if grantSignature(l.acl) != manual {
		t.Fatal("overwrote manual changes")
	}
}
