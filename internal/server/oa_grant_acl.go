package server

import (
	"context"
	"encoding/json"
	"path"
	"slices"
	"strings"

	"github.com/a01lu01/nas-file-manager-server/internal/config"
	"github.com/a01lu01/nas-file-manager-server/internal/store"
)

// Split by subject, preserving unrelated rules, deny entries and inheritance.
// Multiple leases on this subject share a single direct allow delta.
func grantRules(acl nasACL, user string) (subject, others []nasACLRule) {
	subject = []nasACLRule{}
	others = []nasACLRule{}
	for _, v := range acl.Rules {
		if v.Level != 0 {
			continue
		}
		if v.OwnerType == "user" && strings.EqualFold(v.OwnerName, user) {
			subject = append(subject, v)
		} else {
			others = append(others, v)
		}
	}
	return
}
func grantSignature(rules []nasACLRule) string { return config.KeyHash(aclRuleSignature(rules)) }
func desiredRules(initial []nasACLRule, user, mode string) ([]nasACLRule, bool) {
	out := slices.Clone(initial)
	if mode == "" {
		return out, true
	}
	required := map[string]bool{"read_data": true, "exe_file": true, "read_attr": true, "read_ext_attr": true, "read_perm": true}
	if mode == "write" {
		for _, k := range []string{"write_data", "append_data", "write_attr", "write_ext_attr"} {
			required[k] = true
		}
	}
	match := -1
	for i, rule := range initial {
		if rule.Type != "allow" {
			return nil, false
		}
		if rule.Inherit["this_folder"] && rule.Inherit["all_descendants"] {
			if match >= 0 {
				return nil, false
			}
			match = i
		}
	}
	if match < 0 {
		out = append(out, nasACLRule{OwnerType: "user", OwnerName: user, Type: "allow", Permission: required, Inherit: map[string]bool{"this_folder": true, "all_descendants": true, "child_folders": false, "child_files": false}})
	} else {
		for k, v := range out[match].Permission {
			if v {
				required[k] = true
			}
		}
		out[match].Permission = required
	}
	return out, true
}
func (s *Server) reconcileGrantScope(ctx context.Context, scope string, now int64) {
	items, err := s.store.OpenGrants(ctx, scope)
	if err != nil || len(items) == 0 {
		return
	}
	first := items[0]
	uncertain := func() {
		for i := range items {
			items[i].State = "needs_verification"
		}
		_ = s.saveTemporary(ctx, items)
	}
	mode := ""
	var marker *store.TemporaryGrant
	for i := range items {
		g := &items[i]
		if g.State == "needs_verification" {
			return
		}
		if g.Before != "" && len(g.Baseline) > 0 {
			marker = g
		}
		if g.Expires <= now || g.Revoke || g.State == "revoking" {
			g.State = "revoking"
			s.liveGrants.Delete(g.ID)
			continue
		}
		p, valid := s.credential(g.Owner)
		a := requestAuth{principal: p}
		if !valid || !fillApplicationHash(&a) || !s.grantAuthority(a, g.Root, g.Mode) {
			g.Revoke = true
			g.State = "revoking"
			s.liveGrants.Delete(g.ID)
			continue
		}
		if mode == "" || g.Mode == "write" {
			mode = g.Mode
		}
	}
	if s.store.SaveGrants(ctx, items) != nil {
		return
	}
	root := s.roots[first.Root]
	cfg := s.managementSettings()
	if cfg == nil || s.accountAdmin == nil || root == nil {
		return
	}
	if root.Revision != first.Revision || s.grantBase(first.Root) != first.Base {
		uncertain()
		return
	}
	account, err := s.accountIdentity(cfg, first.User)
	if err != nil {
		return
	}
	if account.ID != first.Principal {
		uncertain()
		return
	}
	release, err := s.rootSlot(ctx, first.Root)
	if err != nil {
		return
	}
	defer release()
	info, err := root.Stat(first.Name)
	if err != nil {
		return
	}
	if !info.Directory || info.Identity != first.Identity {
		uncertain()
		return
	}
	session, err := s.accountAdmin.Login(ctx)
	if err != nil {
		return
	}
	defer session.Close()
	if err = s.ensureNotDSMAdministrator(ctx, session, first.User); err != nil {
		return
	}
	absolute := path.Join(first.Base, first.Name)
	acl, err := readNASACL(ctx, session, absolute, info)
	if err != nil || !acl.Writable {
		return
	}
	subject, others := grantRules(acl, first.User)
	old := grantSignature(subject)
	initial := subject
	if marker != nil {
		initial = nil // Decode into fresh maps so old permission bits cannot survive a downgrade.
		if old != marker.Before && old != marker.After || json.Unmarshal(marker.Baseline, &initial) != nil {
			uncertain()
			return
		}
	}
	next, ok := desiredRules(initial, first.User, mode)
	if !ok {
		uncertain()
		return
	}
	planned := grantSignature(next)
	baseline, _ := json.Marshal(initial)
	// Commit both acceptable readbacks before doing I/O. A lost response
	// can be distinguished from manual intervention on the next pass.
	for i := range items {
		g := &items[i]
		g.Before = old
		g.After = planned
		g.Baseline = baseline
	}
	if s.store.SaveGrants(ctx, items) != nil {
		return
	}
	if planned != old {
		latest, e := root.Stat(first.Name)
		if e != nil {
			return
		}
		if latest.Identity != info.Identity {
			uncertain()
			return
		}
		check, e := readNASACL(ctx, session, absolute, latest)
		if e != nil {
			return
		}
		if !check.Writable || check.Revision != acl.Revision {
			uncertain()
			return
		}
		rules := append(slices.Clone(others), next...)
		segments := strings.Split(strings.TrimPrefix(first.Base, "/"), "/")
		if len(segments) < 2 || segments[1] == "" {
			uncertain()
			return
		}
		fields := map[string]any{"file_path": absolute, "files": absolute, "dirPaths": "/" + segments[1], "change_acl": true, "rules": rules, "inherited": *acl.Inherited, "acl_recur": false}
		if err = session.Call(ctx, "SYNO.Core.ACL", "set", fields, nil); err != nil {
			return
		}
		after, e := root.Stat(first.Name)
		if e != nil {
			return
		}
		if after.Identity != first.Identity {
			uncertain()
			return
		}
		got, e := readNASACL(ctx, session, absolute, after)
		if e != nil {
			return
		}
		confirmed, rest := grantRules(got, first.User)
		if *got.Inherited != *acl.Inherited || grantSignature(confirmed) != planned || grantSignature(rest) != grantSignature(others) {
			uncertain()
			return
		}
	}
	for i := range items {
		g := &items[i]
		g.Before = planned
		g.Verified = now
		switch {
		case g.Revoke:
			g.State = "revoked"
		case g.Expires <= now:
			g.State = "expired"
		default:
			g.State = "active"
		}
	}
	_ = s.saveTemporary(ctx, items)
}
