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
	"github.com/a01lu01/nas-file-manager-server/internal/nas"
)

func (s *Server) changeAccountGroup(ctx context.Context, session *nas.AdminSession, cfg *config.AccountManagement, account nasAccount, group string, add bool) (nasAccount, error) {
	if slices.Contains(account.Groups, group) == add {
		return account, nil
	}
	addMembers, removeMembers := []string{}, []string{account.Name}
	if add {
		addMembers, removeMembers = []string{account.Name}, []string{}
	}
	if err := session.Call(ctx, "SYNO.Core.Group.Member", "change", map[string]any{
		"group":         group,
		"add_member":    addMembers,
		"remove_member": removeMembers,
	}, nil); err != nil {
		return account, err
	}
	s.nas.RevokeIdentity(account.ID)
	next, err := s.accountIdentity(cfg, account.Name)
	if err != nil || next.ID != account.ID || slices.Contains(next.Groups, group) != add {
		return account, nas.ErrUnavailable
	}
	return next, nil
}

func (s *Server) setNASAccountGroup(w http.ResponseWriter, r *http.Request) {
	auth, cfg, ok := s.accountAccess(w, r, "groups")
	if !ok {
		return
	}
	var input struct {
		Notification *accountNotice `json:"notification,omitempty"`
		Group        string         `json:"group"`
		Member       *bool          `json:"member"`
		ID           string         `json:"account_id"`
	}
	if !decode(w, r, &input) {
		return
	}
	name := r.PathValue("name")
	groupValid := slices.Contains(cfg.Groups, input.Group)
	if cfg.UsesDSMGroups() {
		groupValid = cfg.AllowsGroupName(input.Group)
	}
	if input.Member == nil || !groupValid || !s.accountUserAllowed(cfg, name) {
		fail(w, r, "invalid_request")
		return
	}
	ctx, stop := context.WithTimeout(r.Context(), 35*time.Second)
	defer stop()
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
	if cfg.UsesDSMGroups() {
		managedGroups, groupErr := s.resolveManagedGroups(ctx, session, cfg)
		if groupErr != nil {
			accountFailure(w, r, groupErr)
			return
		}
		if !slices.Contains(managedGroups, input.Group) {
			fail(w, r, "invalid_request")
			return
		}
	}
	if err = s.ensureNotDSMAdministrator(ctx, session, account.Name); err != nil {
		accountFailure(w, r, err)
		return
	}
	change, proceed := s.beginChangeNotice(w, r, auth, account, "group", input.Notification, input, "")
	if !proceed {
		return
	}
	action := "remove "
	if *input.Member {
		action = "add "
	}
	if _, ok := s.auditPermission(w, r, auth, "membership", account.ID, action+input.Group); !ok {
		return
	}
	changed := slices.Contains(account.Groups, input.Group) != *input.Member
	account, err = s.changeAccountGroup(ctx, session, cfg, account, input.Group, *input.Member)
	if err != nil {
		accountFailure(w, r, err)
		return
	}
	if changed {
		s.accountEvent(auth, "account.groups", account.ID)
	}
	s.finishChangeNotice(w, r, change, ctx, session, cfg, account, nil)
}

func (s *Server) setNASAccountProfile(w http.ResponseWriter, r *http.Request) {
	auth, cfg, ok := s.accountAccess(w, r, "profile")
	if !ok {
		return
	}
	var input struct {
		Notification *accountNotice `json:"notification,omitempty"`
		ID           string         `json:"account_id"`
		Email        *string        `json:"email,omitempty"`
		Description  *string        `json:"description,omitempty"`
		Password     string         `json:"password,omitempty"`
	}
	if !decode(w, r, &input) {
		return
	}
	fields := map[string]any{}
	if input.Email != nil {
		if *input.Email != "" && !nas.WelcomeRecipient(*input.Email) {
			fail(w, r, "invalid_request")
			return
		}
		fields["email"] = *input.Email
	}
	if input.Description != nil {
		if len(*input.Description) > 240 || containsControl(*input.Description) {
			fail(w, r, "invalid_request")
			return
		}
		fields["description"] = *input.Description
	}
	if input.Password != "" {
		if !validInitialPassword(input.Password) || !s.hasAccountOperation(auth, cfg, "credentials") {
			fail(w, r, "permission_denied")
			return
		}
		fields["password"] = input.Password
	}
	name := r.PathValue("name")
	if len(fields) == 0 || !s.accountUserAllowed(cfg, name) {
		fail(w, r, "invalid_request")
		return
	}
	ctx, stop := context.WithTimeout(r.Context(), 35*time.Second)
	defer stop()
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
	fields["name"] = account.Name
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
	change, proceed := s.beginChangeNotice(w, r, auth, account, "profile", input.Notification, []any{input.Email, input.Description}, input.Password)
	if !proceed {
		return
	}
	err = session.Call(ctx, "SYNO.Core.User", "set", fields, nil)
	if err != nil {
		accountFailure(w, r, err)
		return
	}
	s.nas.RevokeIdentity(account.ID)
	// Only report writes read back from DSM. Initial/reset passwords are write-only.
	if input.Password != "" {
		if _, _, err := s.nas.VerifyViewer(ctx, account.Name, input.Password); err != nil {
			fail(w, r, "operation_result_uncertain")
			return
		}
	}
	if input.Email != nil || input.Description != nil {
		var got struct {
			Users []struct {
				Name        string `json:"name"`
				Email       string `json:"email"`
				Description string `json:"description"`
			} `json:"users"`
		}
		if err := session.Call(ctx, "SYNO.Core.User", "get", map[string]any{"name": account.Name}, &got); err != nil ||
			len(got.Users) != 1 || got.Users[0].Name != account.Name ||
			input.Email != nil && got.Users[0].Email != *input.Email ||
			input.Description != nil && got.Users[0].Description != *input.Description {
			fail(w, r, "operation_result_uncertain")
			return
		}
	}
	if input.Email != nil {
		s.accountEvent(auth, "account.email", account.ID)
	}
	s.finishChangeNotice(w, r, change, ctx, session, cfg, account, input.Email)
}

type shareAccessEntry struct {
	Name       string `json:"name"`
	Type       string `json:"type"`
	Permission string `json:"permission"`
}

func shareACL(ctx context.Context, session *nas.AdminSession, share string) ([]json.RawMessage, error) {
	var response struct {
		Permissions []json.RawMessage `json:"permissions"`
	}
	if err := session.Call(ctx, "SYNO.Core.Share.Permission", "get", map[string]any{"share": share}, &response); err != nil {
		return nil, err
	}
	if response.Permissions == nil || len(response.Permissions) > 1000 {
		return nil, nas.ErrUnavailable
	}
	return response.Permissions, nil
}

func (s *Server) configuredACLSubject(cfg *config.AccountManagement, managedGroups []string, in shareAccessEntry) bool {
	return in.Type == "user" && s.accountUserAllowed(cfg, in.Name) ||
		in.Type == "group" && slices.Contains(managedGroups, in.Name)
}

func (s *Server) precheckACLSubject(cfg *config.AccountManagement, in shareAccessEntry) bool {
	if in.Type == "user" {
		return s.accountUserAllowed(cfg, in.Name)
	}
	if in.Type == "group" {
		if cfg.UsesDSMGroups() {
			return cfg.AllowsGroupName(in.Name)
		}
		return slices.Contains(cfg.Groups, in.Name)
	}
	return false
}

func (s *Server) nasSharePermissions(w http.ResponseWriter, r *http.Request) {
	auth, cfg, ok := s.accountAccess(w, r, "permissions")
	if !ok {
		return
	}
	share := r.PathValue("share")
	if !slices.Contains(cfg.Shares, share) {
		fail(w, r, "not_found")
		return
	}
	ctx, stop := context.WithTimeout(r.Context(), 24*time.Second)
	defer stop()
	unlock, err := s.accountLocks.acquire(ctx, "share:"+strings.ToLower(share))
	if err != nil {
		fail(w, r, "timeout")
		return
	}
	defer unlock()
	var input struct {
		Revision string           `json:"revision"`
		Entry    shareAccessEntry `json:"entry"`
	}
	if r.Method == http.MethodPost {
		if !decode(w, r, &input) {
			return
		}
		if !s.precheckACLSubject(cfg, input.Entry) || !slices.Contains([]string{"ro", "rw", "na"}, input.Entry.Permission) ||
			!validVideoToken(input.Revision, 64) {
			fail(w, r, "invalid_request")
			return
		}
		if input.Entry.Type == "user" {
			if _, err := s.accountIdentity(cfg, input.Entry.Name); err != nil {
				fail(w, r, "not_found")
				return
			}
		}
	}
	session, err := s.accountAdmin.Login(ctx)
	if err != nil {
		accountFailure(w, r, err)
		return
	}
	defer session.Close()
	managedGroups, err := s.resolveManagedGroups(ctx, session, cfg)
	if err != nil {
		accountFailure(w, r, err)
		return
	}
	if r.Method == http.MethodPost && input.Entry.Type == "group" && !slices.Contains(managedGroups, input.Entry.Name) {
		fail(w, r, "invalid_request")
		return
	}
	if r.Method == http.MethodPost && input.Entry.Type == "user" {
		if err := s.ensureNotDSMAdministrator(ctx, session, input.Entry.Name); err != nil {
			accountFailure(w, r, err)
			return
		}
	}
	raw, err := shareACL(ctx, session, share)
	if err != nil {
		accountFailure(w, r, err)
		return
	}
	entries, revision, err := aclRevision(raw)
	if err != nil {
		accountFailure(w, r, err)
		return
	}
	if r.Method == http.MethodPost {
		if input.Revision != revision {
			fail(w, r, "precondition_failed")
			return
		}
		if _, ok := s.auditPermission(w, r, auth, "share", share, input.Entry.Type+" "+input.Entry.Name+" "+input.Entry.Permission); !ok {
			return
		}
		next, changed, err := changeShareACL(raw, input.Entry)
		if err != nil {
			accountFailure(w, r, err)
			return
		}
		if changed {
			if err := session.Call(ctx, "SYNO.Core.Share.Permission", "set", map[string]any{"share": share, "permissions": next}, nil); err != nil {
				accountFailure(w, r, err)
				return
			}
			s.nas.RevokeManagedPermission(input.Entry.Type, input.Entry.Name)
			current, err := shareACL(ctx, session, share)
			if err != nil {
				fail(w, r, "operation_result_uncertain")
				return
			}
			_, expected, _ := aclRevision(next)
			entries, revision, err = aclRevision(current)
			if err != nil || revision != expected {
				fail(w, r, "operation_result_uncertain")
				return
			}
		}
	}
	visible := []shareAccessEntry{}
	for _, item := range entries {
		if s.configuredACLSubject(cfg, managedGroups, item) {
			visible = append(visible, item)
		}
	}
	send(w, http.StatusOK, map[string]any{"share": share, "entries": visible, "revision": revision, "scope": "shared_folder"})
}

func aclRevision(raw []json.RawMessage) ([]shareAccessEntry, string, error) {
	entries := make([]shareAccessEntry, 0, len(raw))
	canonical := make([]string, 0, len(raw))
	seen := map[string]bool{}
	for _, value := range raw {
		var item shareAccessEntry
		var original map[string]json.RawMessage
		if json.Unmarshal(value, &item) != nil || item.Name == "" || item.Type == "" || item.Permission == "" ||
			json.Unmarshal(value, &original) != nil {
			return nil, "", nas.ErrUnavailable
		}
		id := item.Type + ":" + strings.ToLower(item.Name)
		if seen[id] {
			return nil, "", nas.ErrUnavailable
		}
		seen[id] = true
		body, err := json.Marshal(original)
		if err != nil {
			return nil, "", err
		}
		entries = append(entries, item)
		canonical = append(canonical, string(body))
	}
	slices.Sort(canonical)
	return entries, config.KeyHash(strings.Join(canonical, "\n")), nil
}

func changeShareACL(raw []json.RawMessage, change shareAccessEntry) ([]json.RawMessage, bool, error) {
	next := slices.Clone(raw)
	for i, value := range raw {
		var item shareAccessEntry
		if json.Unmarshal(value, &item) != nil {
			return nil, false, nas.ErrUnavailable
		}
		if item.Type != change.Type || !strings.EqualFold(item.Name, change.Name) {
			continue
		}
		if item.Permission == change.Permission {
			return next, false, nil
		}
		var fields map[string]json.RawMessage
		if json.Unmarshal(value, &fields) != nil {
			return nil, false, nas.ErrUnavailable
		}
		fields["permission"], _ = json.Marshal(change.Permission)
		next[i], _ = json.Marshal(fields)
		return next, true, nil
	}
	// Only existing backend rows can be modified in the first adapter.
	return nil, false, errors.Join(nas.ErrManagementRejected, errors.New("permission_subject_missing"))
}

// upsertShareACL 在既有共享权限列表中更新或追加目标主体条目，保留其余主体的不透明字段。
func upsertShareACL(raw []json.RawMessage, change shareAccessEntry) ([]json.RawMessage, bool, error) {
	next, changed, err := changeShareACL(raw, change)
	if err == nil {
		return next, changed, nil
	}
	if !errors.Is(err, nas.ErrManagementRejected) {
		return nil, false, err
	}
	encoded, err := json.Marshal(change)
	if err != nil {
		return nil, false, err
	}
	return append(slices.Clone(raw), encoded), true, nil
}
