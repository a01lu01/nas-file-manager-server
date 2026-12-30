package server

import (
	"context"
	"encoding/json"
	"github.com/a01lu01/nas-file-manager-server/internal/config"
	"github.com/a01lu01/nas-file-manager-server/internal/files"

	"net/http"
	"path"
	"slices"
	"strings"
	"time"
)

const (
	oaAllow   = "allow"
	oaDeny    = "deny"
	oaUnknown = "unknown"
)

// These assessments never confer a grant. Unknown principals and ambiguous
// policy require a real NAS check, never a trial write with service credentials.
func matchesSubject(a nasAccount, kind, name string) (bool, bool) {
	switch kind {
	case "everyone":
		return true, true
	case "user":
		return strings.EqualFold(a.Name, name), true
	case "group":
		return slices.ContainsFunc(a.Groups, func(g string) bool { return strings.EqualFold(g, name) }), true
	}
	return false, false
}
func shareLevel(a nasAccount, entries []shareAccessEntry) string {
	level := oaUnknown
	ambiguous := false
	for _, e := range entries {
		hit, known := matchesSubject(a, e.Type, e.Name)
		if !known {
			ambiguous = true
		}
		if !hit {
			continue
		}
		switch e.Permission {
		case "na":
			return oaDeny
		case "rw":
			level = "rw"
		case "ro":
			if level == oaUnknown {
				level = "ro"
			}
		default:
			ambiguous = true
		}
	}
	if ambiguous {
		return oaUnknown
	}
	return level
}
func aclBit(a nasAccount, acl nasACL, bit string) string {
	allow, uncertain := false, false
	for _, e := range acl.Rules {
		if !e.Permission[bit] {
			continue
		}
		hit, known := matchesSubject(a, e.OwnerType, e.OwnerName)
		if !known {
			uncertain = true
			continue
		}
		if !hit {
			continue
		}
		if e.Level > 0 {
			if !(e.Inherit["all_descendants"] || e.Level == 1 && (acl.Directory && e.Inherit["child_folders"] || !acl.Directory && e.Inherit["child_files"])) {
				uncertain = true
				continue
			}
		} else if acl.Directory && !e.Inherit["this_folder"] {
			continue
		}
		if e.Type == "deny" {
			return oaDeny
		}
		allow = true
	}
	if uncertain || !allow {
		return oaUnknown
	}
	return oaAllow
}
func allAccess(states ...string) string {
	if slices.Contains(states, oaDeny) {
		return oaDeny
	}
	if slices.Contains(states, oaUnknown) {
		return oaUnknown
	}
	return oaAllow
}
func pathAssessment(a nasAccount, level, traverse string, self, parent nasACL, root bool) map[string]string {
	read, write := oaUnknown, oaUnknown
	switch level {
	case "rw":
		read, write = oaAllow, oaAllow
	case "ro":
		read, write = oaAllow, oaDeny
	case oaDeny:
		read, write = oaDeny, oaDeny
	}
	if a.State == "disabled" {
		read, write = oaDeny, oaDeny
	} else if a.State != "enabled" {
		read, write = oaUnknown, oaUnknown
	}
	read = allAccess(read, traverse, aclBit(a, self, "read_data"))
	write = allAccess(write, traverse)
	create := oaDeny
	if self.Directory {
		create = allAccess(write, aclBit(a, self, "write_data"))
	}
	del := aclBit(a, self, "delete")
	child := aclBit(a, parent, "delete_sub")
	if del == oaAllow || child == oaAllow {
		del = oaAllow
	} else if child != oaDeny || del != oaDeny {
		del = oaUnknown
	}
	del = allAccess(write, del)
	if root {
		del = oaDeny
	}
	bit := "write_data"
	if self.Directory {
		bit = "append_data"
	}
	return map[string]string{"read": read, "create": create, "write": allAccess(write, aclBit(a, self, "write_data")), "delete": del, "rename": allAccess(del, aclBit(a, parent, bit))}
}

func (s *Server) oaAccountAccess(w http.ResponseWriter, r *http.Request) {
	auth, cfg, ok := s.accountAccess(w, r, "access_read")
	if !ok {
		return
	}
	a, e := s.accountIdentity(cfg, r.PathValue("name"))
	if e != nil {
		fail(w, r, "permission_denied")
		return
	}
	id := r.URL.Query().Get("root")
	if id == "" && r.URL.Query().Has("path") {
		fail(w, r, "invalid_request")
		return
	}
	ctx, stop := context.WithTimeout(r.Context(), 20*time.Second)
	defer stop()
	sess, e := s.accountAdmin.Login(ctx)
	if e != nil {
		accountFailure(w, r, e)
		return
	}
	defer sess.Close()
	if e = s.ensureNotDSMAdministrator(ctx, sess, a.Name); e != nil {
		accountFailure(w, r, e)
		return
	}
	expiry, e := dsmAccountState(ctx, sess, a.Name)
	if e != nil {
		accountFailure(w, r, e)
		return
	}
	a.State = displayNASAccountState(expiry)
	bases := s.oaBases(cfg)
	ids := []string{}
	for key := range bases {
		if id == "" || id == key {
			ids = append(ids, key)
		}
	}
	slices.Sort(ids)
	rows := []map[string]any{}
	for _, key := range ids {
		_, ok := s.definition(key)
		if !ok || !permitted(auth.principal, key, "list") || !permitted(auth.principal, key, "read") {
			continue
		}
		base := bases[key]
		parts := strings.Split(strings.TrimPrefix(base, "/"), "/")
		if len(parts) < 2 || len(cfg.Shares) > 0 && !slices.Contains(cfg.Shares, parts[1]) {
			continue
		}
		share := parts[1]
		level := oaUnknown
		if raw, err := shareACL(ctx, sess, share); err == nil {
			if entries, _, err := aclRevision(raw); err == nil {
				level = shareLevel(a, entries)
			}
		}
		if a.State == "disabled" {
			level = oaDeny
		} else if a.State != "enabled" {
			level = oaUnknown
		}
		row := map[string]any{"root": key, "share": share, "access": level}
		if id != "" {
			name, ok := requestPath(w, r, true)
			if !ok {
				return
			}
			if (name != "." && !sharePathAllowed(name)) || strings.Contains(name, "_SYNOFM_") {
				fail(w, r, "permission_denied")
				return
			}
			root, release, err := s.openRoot(ctx, auth.principal, id)
			if err != nil {
				fail(w, r, files.Code(err))
				return
			}
			defer release()
			var parent, self nasACL
			traverse := oaAllow
			if len(parts) > 2 {
				traverse = oaUnknown
			}
			chain := []string{name}
			for p := name; p != "."; {
				p = path.Dir(p)
				chain = append(chain, p)
			}
			if len(chain) > 32 {
				fail(w, r, "invalid_request")
				return
			}
			for i := len(chain) - 1; i >= 0; i-- {
				info, err := root.Stat(chain[i])
				if err != nil {
					fail(w, r, files.Code(err))
					return
				}
				parent = self
				self, err = readNASACL(ctx, sess, path.Join(base, chain[i]), info)
				if err != nil {
					self = nasACL{Directory: info.Directory}
				}
				if i > 0 {
					traverse = allAccess(traverse, aclBit(a, self, "exe_file"))
				}
			}
			row["permissions"] = pathAssessment(a, level, traverse, self, parent, name == ".")
		}
		rows = append(rows, row)
	}
	if id != "" && len(rows) == 0 {
		fail(w, r, "permission_denied")
		return
	}
	send(w, 200, map[string]any{"account_id": a.ID, "state": a.State, "items": rows})
}

type groupDelta struct {
	ID       string   `json:"account_id"`
	Add      []string `json:"add"`
	Remove   []string `json:"remove"`
	Apply    bool     `json:"apply"`
	Revision string   `json:"revision"`
}
type groupPlan struct {
	Add      []string `json:"add"`
	Remove   []string `json:"remove"`
	Keep     []string `json:"keep"`
	Revision string   `json:"revision"`
}

func planGroups(a nasAccount, in groupDelta, allowed []string) (groupPlan, bool) {
	out := groupPlan{Add: []string{}, Remove: []string{}, Keep: []string{}}
	if a.ID != in.ID || len(in.Add)+len(in.Remove) == 0 || len(in.Add)+len(in.Remove) > 32 {
		return out, false
	}
	seen := map[string]bool{}
	for _, list := range [][]string{in.Add, in.Remove} {
		for _, g := range list {
			if seen[g] || !slices.Contains(allowed, g) {
				return out, false
			}
			seen[g] = true
		}
		slices.Sort(list)
	}
	for _, g := range a.Groups {
		if slices.Contains(in.Remove, g) {
			out.Remove = append(out.Remove, g)
		} else {
			out.Keep = append(out.Keep, g)
		}
	}
	for _, g := range in.Add {
		if !slices.Contains(a.Groups, g) {
			out.Add = append(out.Add, g)
		}
	}
	raw, _ := json.Marshal([]any{a.ID, a.Groups, in.Add, in.Remove})
	out.Revision = config.KeyHash(string(raw))
	return out, true
}
func (s *Server) oaGroups(w http.ResponseWriter, r *http.Request) {
	auth, cfg, ok := s.accountAccess(w, r, "groups")
	if !ok {
		return
	}
	var in groupDelta
	if !decode(w, r, &in) {
		return
	}
	ctx, stop := context.WithTimeout(r.Context(), 45*time.Second)
	defer stop()
	name := r.PathValue("name")
	unlock, e := s.accountLocks.acquire(ctx, strings.ToLower(name))
	if e != nil {
		fail(w, r, "timeout")
		return
	}
	defer unlock()
	a, e := s.accountIdentity(cfg, name)
	if e != nil || a.ID != in.ID {
		fail(w, r, "precondition_failed")
		return
	}
	sess, e := s.accountAdmin.LoginForAccountCreation(ctx)
	if e != nil {
		accountFailure(w, r, e)
		return
	}
	defer sess.Close()
	if e = s.ensureNotDSMAdministrator(ctx, sess, a.Name); e != nil {
		accountFailure(w, r, e)
		return
	}
	managed, e := s.resolveManagedGroups(ctx, sess, cfg)
	if e != nil {
		accountFailure(w, r, e)
		return
	}
	plan, ok := planGroups(a, in, managed)
	if !ok {
		fail(w, r, "invalid_request")
		return
	}
	if !in.Apply {
		send(w, 200, map[string]any{"state": "preview", "plan": plan})
		return
	}
	if in.Revision != plan.Revision {
		fail(w, r, "precondition_failed")
		return
	}
	audit, ok := s.auditPermission(w, r, auth, "memberships", a.ID, "add="+strings.Join(plan.Add, ",")+" remove="+strings.Join(plan.Remove, ","))
	if !ok {
		return
	}
	done := []string{}
	defer func() {
		if len(done) > 0 {
			if len(done) < len(plan.Add)+len(plan.Remove) {
				audit.Outcome = "partial"
				audit.Summary += " confirmed=" + strings.Join(done, ",")
			}
			s.accountEvent(auth, "account.groups", a.ID)
		}
	}()
	// Remove before adding. Never grant a new group if revocation failed.
	for _, g := range append(slices.Clone(plan.Remove), plan.Add...) {
		now, err := s.accountIdentity(cfg, name)
		if err != nil || now.ID != a.ID || !slices.Equal(a.Groups, now.Groups) || s.ensureNotDSMAdministrator(ctx, sess, name) != nil {
			fail(w, r, "precondition_failed")
			return
		}
		next, err := s.changeAccountGroup(ctx, sess, cfg, now, g, slices.Contains(plan.Add, g))
		if err != nil {
			audit.Outcome = "partial"
			left, _ := planGroups(a, in, managed)
			send(w, 200, map[string]any{"state": "partial", "confirmed": done, "failed": g, "plan": left, "refresh_required": true})
			return
		}
		a = next
		done = append(done, g)
	}
	send(w, 200, map[string]any{"state": "completed", "confirmed": done, "account": a})
}

func (s *Server) oaBases(cfg *config.AccountManagement) map[string]string {
	out := map[string]string{}
	if cfg == nil {
		return out
	}
	for k, v := range cfg.ACLRoots {
		out[k] = v
	}
	for _, m := range s.applicationMounts {
		if !m.available {
			continue
		}
		if base := cfg.ACLRoots[m.aclRoot]; base != "" {
			out[m.id] = path.Join(base, m.aclDirectory)
		} else if len(cfg.ACLRoots) == 0 && m.verifiedBase != "" {
			out[m.id] = m.verifiedBase
		}
	}
	return out
}
