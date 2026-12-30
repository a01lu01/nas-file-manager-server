package server

import (
	"bufio"
	"context"
	"github.com/a01lu01/nas-file-manager-server/internal/nas"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

type dsmProfile struct {
	Name        string  `json:"name"`
	Expired     string  `json:"expired"`
	Email       *string `json:"email"`
	Description *string `json:"description"`
}

func (p dsmProfile) apply(a *nasAccount) {
	a.ProfileStatus = "unavailable"
	if !strings.EqualFold(p.Name, a.Name) {
		return
	}
	a.State = displayNASAccountState(p.Expired)
	a.Description = p.Description
	if p.Email == nil {
		return
	}
	a.Email = p.Email
	present := strings.TrimSpace(*p.Email) != ""
	a.HasEmail = &present
	a.ProfileStatus = "available"
}
func loadProfile(ctx context.Context, sess *nas.AdminSession, a *nasAccount) {
	a.ProfileStatus = "unavailable"
	var out struct {
		Users []dsmProfile `json:"users"`
	}
	if sess.Call(ctx, "SYNO.Core.User", "get", map[string]any{"name": a.Name, "type": "local", "additional": []string{"expired", "email", "description"}}, &out) == nil && len(out.Users) == 1 {
		out.Users[0].apply(a)
	}
}

// Never use a submitted email address as an identity. Resolve stable IDs
// against one bounded snapshot of passwd and revalidate each selected row.
func (s *Server) identityIndex() (map[string]string, error) {
	f, e := os.Open(filepath.Join(s.config.NAS.IdentityDirectory, "passwd"))
	if e != nil {
		return nil, e
	}
	defer f.Close()
	if st, e := f.Stat(); e != nil || st.Size() > 4<<20 {
		return nil, nas.ErrUnavailable
	}
	out := map[string]string{}
	sc := bufio.NewScanner(io.LimitReader(f, 4<<20))
	for sc.Scan() {
		p := strings.Split(sc.Text(), ":")
		if len(p) == 7 {
			id := nas.Principal(nas.Identity{Name: p[0], UID: p[2]}, nil).ID
			out[id] = p[0]
		}
	}
	return out, sc.Err()
}
func (s *Server) accountAvailability(w http.ResponseWriter, r *http.Request) {
	_, cfg, ok := s.accountAccess(w, r, "create")
	if !ok {
		return
	}
	var in struct {
		Name string `json:"name"`
	}
	if !decode(w, r, &in) {
		return
	}
	reason := "available"
	if !s.accountUserAllowed(cfg, in.Name) {
		reason = "invalid_or_protected"
	} else {
		index, e := s.identityIndex()
		if e != nil {
			accountFailure(w, r, e)
			return
		}
		for _, name := range index {
			if strings.EqualFold(name, in.Name) {
				reason = "occupied"
				break
			}
		}
	}
	send(w, 200, map[string]any{"available": reason == "available", "reason": reason})
}
func (s *Server) lookupAccounts(w http.ResponseWriter, r *http.Request) {
	auth, cfg, ok := s.accountAccess(w, r, "read")
	if !ok {
		return
	}
	var in struct {
		Email string   `json:"email,omitempty"`
		IDs   []string `json:"account_ids,omitempty"`
	}
	if !decode(w, r, &in) {
		return
	}
	if in.Email != "" && len(in.IDs) == 0 && nas.WelcomeRecipient(in.Email) {
		s.listAccountPage(w, r, in.Email)
		return
	}
	if in.Email != "" || len(in.IDs) == 0 || len(in.IDs) > 50 {
		fail(w, r, "invalid_request")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	sess, e := s.accountAdmin.Login(ctx)
	if e != nil {
		accountFailure(w, r, e)
		return
	}
	defer sess.Close()
	admins, e := s.dsmAdministratorSet(ctx, sess)
	if e != nil {
		accountFailure(w, r, e)
		return
	}
	names, e := s.identityIndex()
	if e != nil {
		accountFailure(w, r, e)
		return
	}
	rows := make([]map[string]any, 0, len(in.IDs))
	for _, id := range in.IDs {
		if len(id) > 96 || id == "" || containsControl(id) {
			fail(w, r, "invalid_request")
			return
		}
		row := map[string]any{"account_id": id, "error_code": "not_found"}
		name := names[id]
		if name != "" && !admins[strings.ToLower(name)] {
			if a, e := s.accountIdentity(cfg, name); e == nil && a.ID == id {
				a.ProfileStatus = "restricted"
				if s.hasAccountOperation(auth, cfg, "profile_read") {
					loadProfile(ctx, sess, &a)
				} else if expiry, e := dsmAccountState(ctx, sess, name); e == nil {
					a.State = displayNASAccountState(expiry)
				}
				delete(row, "error_code")
				if a.State == "" {
					row["error_code"] = "nas_management_unavailable"
				}
				row["account"] = a
			}
		}
		rows = append(rows, row)
	}
	send(w, 200, map[string]any{"items": rows})
}
