package server

import (
	"context"
	"net/http"
	"strings"
	"time"

	"github.com/a01lu01/nas-file-manager-server/internal/nas"
)

func dsmAccountState(ctx context.Context, session *nas.AdminSession, name string) (string, error) {
	var result struct {
		Users []struct {
			Name    string `json:"name"`
			Expired string `json:"expired"`
		} `json:"users"`
	}
	err := session.Call(ctx, "SYNO.Core.User", "get", map[string]any{"name": name, "additional": []string{"expired"}}, &result)
	if err != nil {
		return "", err
	}
	if len(result.Users) != 1 || !strings.EqualFold(result.Users[0].Name, name) || result.Users[0].Expired == "" {
		return "", nas.ErrUnavailable
	}
	return result.Users[0].Expired, nil
}

func displayNASAccountState(expiry string) string {
	switch expiry {
	case "normal":
		return "enabled"
	case "now":
		return "disabled"
	case "":
		return ""
	default:
		return "scheduled"
	}
}

func (s *Server) setNASAccountState(w http.ResponseWriter, r *http.Request) {
	auth, cfg, ok := s.accountAccess(w, r, "state")
	if !ok {
		return
	}
	var input struct {
		Notification *accountNotice `json:"notification,omitempty"`
		ID           string         `json:"account_id"`
		Enabled      *bool          `json:"enabled"`
	}
	if !decode(w, r, &input) {
		return
	}
	name := r.PathValue("name")
	if input.Enabled == nil || !s.accountUserAllowed(cfg, name) {
		fail(w, r, "invalid_request")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 35*time.Second)
	defer cancel()
	unlock, err := s.accountLocks.acquire(ctx, strings.ToLower(name))
	if err != nil {
		fail(w, r, "timeout")
		return
	}
	defer unlock()
	account, err := s.accountIdentity(cfg, name)
	if err != nil || account.ID != input.ID {
		fail(w, r, "precondition_failed")
		return
	}
	session, err := s.accountAdmin.LoginForAccountCreation(ctx)
	if err != nil {
		accountFailure(w, r, err)
		return
	}
	defer session.Close()
	if err := s.ensureNotDSMAdministrator(ctx, session, account.Name); err != nil {
		accountFailure(w, r, err)
		return
	}
	current, err := dsmAccountState(ctx, session, account.Name)
	if err != nil {
		accountFailure(w, r, err)
		return
	}
	expiry := "now"
	if *input.Enabled {
		expiry = "normal"
	}
	change, proceed := s.beginChangeNotice(w, r, auth, account, "state", input.Notification, expiry, "")
	if !proceed {
		return
	}
	if current != expiry {
		if err := session.Call(ctx, "SYNO.Core.User", "set", map[string]any{"name": account.Name, "expired": expiry}, nil); err != nil {
			s.nas.RevokeIdentity(account.ID)
			fail(w, r, "operation_result_uncertain")
			return
		}
		s.nas.RevokeIdentity(account.ID)
		confirmed, err := dsmAccountState(ctx, session, account.Name)
		if err != nil || confirmed != expiry {
			fail(w, r, "operation_result_uncertain")
			return
		}
	}
	account.State = displayNASAccountState(expiry)
	if current != expiry {
		s.accountEvent(auth, "account."+account.State, account.ID)
	}
	s.finishChangeNotice(w, r, change, ctx, session, cfg, account, nil)
}
