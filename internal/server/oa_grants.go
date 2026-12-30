package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/a01lu01/nas-file-manager-server/internal/config"
	"github.com/a01lu01/nas-file-manager-server/internal/store"
)

type grantRequest struct {
	User      string `json:"account"`
	Root      string `json:"root_id"`
	Directory string `json:"directory"`
	Mode      string `json:"mode"`
	Expires   int64  `json:"expires_ms"`
}

func grantView(v store.TemporaryGrant) map[string]any {
	state := v.State
	if state == "active" && time.Now().UnixMilli() >= v.Expires {
		state = "revoking"
	}
	return map[string]any{"grant_id": v.ID, "root_id": v.Root, "directory": v.Name, "account": v.User, "mode": v.Mode, "expires_ms": v.Expires, "state": state, "verified_ms": v.Verified, "actor": v.Actor, "ticket": v.Ticket}
}
func (s *Server) grantAuthority(a requestAuth, root, mode string) bool {
	cfg := s.managementSettings()
	return a.usesApplicationKey() && s.hasAccountOperation(a, cfg, "temporary_grants") && s.active(a, root, "list") && s.active(a, root, "read") && (mode == "read" || s.active(a, root, "upload"))
}

// Only administrator-mapped DSM paths can be written. Never trust a label,
// an implicit volume listing or a filesystem path supplied by the application.
func (s *Server) grantBase(root string) string {
	cfg := s.managementSettings()
	if cfg == nil {
		return ""
	}
	base := s.oaBases(cfg)[root]
	if len(cfg.ACLRoots) != 0 {
		return base
	}
	// Dynamic roots need both a catalogue-verified location and a DSM
	// share explicitly included in account management.
	parts := strings.Split(strings.TrimPrefix(base, "/"), "/")
	if len(parts) < 2 || !slices.Contains(cfg.Shares, parts[1]) {
		return ""
	}
	return base
}

func (s *Server) tempGrant(w http.ResponseWriter, r *http.Request) {
	a, cfg, ok := s.accountAccess(w, r, "temporary_grants")
	if !ok {
		return
	}
	if !a.usesApplicationKey() {
		fail(w, r, "permission_denied")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	owner := a.principal.ID
	id := r.PathValue("grant")
	if r.Method == http.MethodGet {
		v, err := s.store.TemporaryGrant(ctx, owner, id, "")
		if err != nil {
			fail(w, r, "not_found")
			return
		}
		if !s.grantAuthority(a, v.Root, "read") {
			fail(w, r, "permission_denied")
			return
		}
		setCallRoot(r, v.Root)
		send(w, 200, grantView(v))
		return
	}
	s.temporaryGrantIO.Lock()
	defer s.temporaryGrantIO.Unlock()
	var v store.TemporaryGrant
	var audit *store.OAChange
	if r.Method == http.MethodPost {
		var in grantRequest
		if !decode(w, r, &in) {
			return
		}
		setCallRoot(r, in.Root)
		key := r.Header.Get("Idempotency-Key")
		if len(key) < 8 || len(key) > 128 || containsControl(key) || !safeWatchDirectory(in.Directory) || in.Directory == "" || in.Directory == "." || !sharePathAllowed(in.Directory) || s.invalidMountPath(in.Root, in.Directory) || strings.Contains(in.Directory, "_SYNOFM_") || in.Mode != "read" && in.Mode != "write" {
			fail(w, r, "invalid_request")
			return
		}
		root := s.roots[in.Root]
		base := s.grantBase(in.Root)
		if !s.grantAuthority(a, in.Root, in.Mode) || root == nil || root.Remote || root.Config.ReadOnly && in.Mode == "write" || base == "" {
			fail(w, r, "permission_denied")
			return
		}
		raw, _ := json.Marshal(in)
		key = config.KeyHash(key)
		intent := config.KeyHash(string(raw) + "\x00" + r.Header.Get("X-NFM-Actor") + "\x00" + r.Header.Get("X-NFM-Ticket"))
		prev, err := s.store.TemporaryGrant(ctx, owner, "", key)
		if err == nil {
			if prev.Intent != intent {
				fail(w, r, "idempotency_conflict")
				return
			}
			send(w, 200, grantView(prev))
			return
		}
		if !errors.Is(err, store.ErrNotFound) {
			fail(w, r, "storage_failure")
			return
		}
		now := time.Now().UnixMilli()
		if in.Expires <= now || in.Expires > now+90*dayMS || strings.TrimSpace(r.Header.Get("X-NFM-Actor")) == "" || strings.TrimSpace(r.Header.Get("X-NFM-Ticket")) == "" {
			fail(w, r, "invalid_request")
			return
		}
		account, e := s.accountIdentity(cfg, in.User)
		if e != nil {
			fail(w, r, "permission_denied")
			return
		}
		info, e := root.Stat(in.Directory)
		if e != nil || !info.Directory || info.Identity == "" {
			fail(w, r, "invalid_path")
			return
		}
		audit, ok = s.auditPermission(w, r, a, "temporary_grant", account.Name, in.Root+" "+in.Mode)
		if !ok {
			return
		}
		scope := config.KeyHash(info.Identity + "\x00" + strings.ToLower(account.Name))
		v = store.TemporaryGrant{ID: store.ID(), Owner: owner, Key: key, Intent: intent, User: account.Name, Principal: account.ID, Root: in.Root, Revision: root.Revision, Name: in.Directory, Identity: info.Identity, Base: base, Scope: scope, Mode: in.Mode, State: "pending", Created: now, Expires: in.Expires, Actor: audit.Actor, Ticket: audit.Ticket}
		prior, e := s.store.OpenGrants(ctx, scope)
		if e != nil {
			fail(w, r, "storage_failure")
			return
		}
		for _, g := range prior {
			if g.State != "active" || g.Root != v.Root || g.Name != v.Name || g.Principal != v.Principal || g.Revision != v.Revision || g.Base != v.Base {
				fail(w, r, "conflict")
				return
			}
		}
		if len(prior) >= 100 {
			fail(w, r, "queue_full")
			return
		}
	} else {
		existing, e := s.store.TemporaryGrant(ctx, owner, id, "")
		if e != nil {
			fail(w, r, "not_found")
			return
		}
		v = existing
		setCallRoot(r, v.Root)
		audit, ok = s.auditPermission(w, r, a, "temporary_revoke", v.User, v.Root)
		if !ok {
			return
		}
		if v.State == "revoked" || v.State == "expired" || v.State == "needs_verification" {
			send(w, 200, grantView(v))
			return
		}
		v.Revoke = true
		v.State = "revoking"
	}
	if s.saveTemporary(ctx, []store.TemporaryGrant{v}) != nil {
		fail(w, r, "storage_failure")
		return
	}
	s.reconcileGrantScope(ctx, v.Scope, time.Now().UnixMilli())
	current, e := s.store.TemporaryGrant(ctx, owner, v.ID, "")
	if e != nil {
		fail(w, r, "operation_result_uncertain")
		return
	}
	audit.Outcome = current.State
	send(w, 200, grantView(current))
}
func (s *Server) saveTemporary(ctx context.Context, rows []store.TemporaryGrant) error {
	if e := s.store.SaveGrants(ctx, rows); e != nil {
		return e
	}
	for _, g := range rows {
		if g.State == "active" {
			s.liveGrants.Store(g.ID, g)
		} else {
			s.liveGrants.Delete(g.ID)
		}
	}
	return nil
}

// A grant constrains a particular transaction. It never enlarges an API key.
func (s *Server) grantDeadline(a requestAuth, id, root, name string, write bool) int64 {
	if id == "" {
		return 0
	}
	value, ok := s.liveGrants.Load(id)
	if !ok {
		return -1
	}
	g := value.(store.TemporaryGrant)
	current, ok := s.credential(g.Owner)
	if !ok || current.ID != a.principal.ID || !slices.Contains(s.applicationAccountOperations(s.managementSettings(), current), "temporary_grants") || g.Root != root || s.roots[root] == nil || s.roots[root].Revision != g.Revision || !strings.HasPrefix(name, g.Name+"/") || write && g.Mode != "write" || g.Expires <= time.Now().UnixMilli() {
		return -1
	}
	return g.Expires
}

func (s *Server) runGrantRecovery() {
	tick := time.NewTicker(30 * time.Second)
	defer tick.Stop()
	for round := 0; ; round++ {
		ctx := s.jobContext
		keys, _ := s.store.PendingGrantScopes(ctx, time.Now().UnixMilli(), round%20 == 0)
		for _, key := range keys {
			if ctx.Err() != nil {
				return
			}
			s.temporaryGrantIO.Lock()
			task, done := context.WithTimeout(ctx, 20*time.Second)
			s.reconcileGrantScope(task, key, time.Now().UnixMilli())
			done()
			s.temporaryGrantIO.Unlock()
		}
		select {
		case <-tick.C:
		case <-ctx.Done():
			return
		}
	}
}
