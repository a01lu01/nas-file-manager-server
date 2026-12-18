package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/a01lu01/nas-file-manager-server/internal/config"
	"github.com/a01lu01/nas-file-manager-server/internal/nas"
	"github.com/a01lu01/nas-file-manager-server/internal/store"
)

type nasAccount struct {
	ID     string   `json:"id"`
	Name   string   `json:"name"`
	Groups []string `json:"groups"`
	State  string   `json:"state,omitempty"`
}

func (s *Server) managementSettings() *config.AccountManagement {
	if s.config.Administration == nil {
		return nil
	}
	return s.config.Administration.Accounts
}

// applicationAccountOperations 返回某应用密钥拥有的账号管理权限（合并静态配置与 API 中心受管配置）。
func (s *Server) applicationAccountOperations(cfg *config.AccountManagement, principal config.Principal) []string {
	if cfg == nil {
		return nil
	}
	return mergeAccountOperations(cfg.Applications[principal.ID], principal.AccountOperations)
}

func (s *Server) hasAccountOperation(auth requestAuth, cfg *config.AccountManagement, operation string) bool {
	if s.settingsAllowed(auth) {
		return true
	}
	return cfg != nil && auth.usesApplicationKey() && slices.Contains(s.applicationAccountOperations(cfg, auth.principal), operation)
}

func (s *Server) accountAccess(w http.ResponseWriter, r *http.Request, operation string) (requestAuth, *config.AccountManagement, bool) {
	auth, ok := s.authenticate(w, r)
	if !ok {
		return auth, nil, false
	}
	cfg := s.managementSettings()
	if auth.principal.Kind == "worker" || !s.hasAccountOperation(auth, cfg, operation) {
		fail(w, r, "permission_denied")
		return auth, nil, false
	}
	if cfg == nil || s.accountAdmin == nil {
		fail(w, r, "capability_unavailable")
		return auth, nil, false
	}
	return auth, cfg, true
}

// resolveManagedGroups 根据 groups_source 返回当前可管理的群组列表（静态模式直接返回配置白名单，dsm 模式分页实时查询并过滤）。
func (s *Server) resolveManagedGroups(ctx context.Context, session *nas.AdminSession, cfg *config.AccountManagement) ([]string, error) {
	if cfg == nil {
		return []string{}, nil
	}
	if !cfg.UsesDSMGroups() {
		if len(cfg.Groups) == 0 {
			return []string{}, nil
		}
		return slices.Clone(cfg.Groups), nil
	}
	if session == nil {
		return nil, nas.ErrUnavailable
	}
	const (
		limit    = 100
		maxPages = 20
	)
	groups := []string{}
	seen := map[string]bool{}
	offset := 0
	for pageIndex := 0; pageIndex < maxPages; pageIndex++ {
		var page struct {
			Groups []struct {
				Name string `json:"name"`
			} `json:"groups"`
			Total int `json:"total"`
		}
		if err := session.Call(ctx, "SYNO.Core.Group", "list", map[string]any{
			"type":   "local",
			"offset": offset,
			"limit":  limit,
		}, &page); err != nil {
			return nil, err
		}
		if page.Groups == nil || len(page.Groups) > limit {
			return nil, nas.ErrUnavailable
		}
		if len(page.Groups) == 0 {
			break
		}
		for _, item := range page.Groups {
			key := strings.ToLower(item.Name)
			if seen[key] || !cfg.AllowsGroupName(item.Name) {
				continue
			}
			seen[key] = true
			groups = append(groups, item.Name)
		}
		offset += len(page.Groups)
		if (page.Total > 0 && offset >= page.Total) || (page.Total == 0 && len(page.Groups) < limit) {
			break
		}
	}
	slices.Sort(groups)
	return groups, nil
}

func (s *Server) listNASGroups(w http.ResponseWriter, r *http.Request) {
	_, cfg, ok := s.accountAccess(w, r, "read")
	if !ok {
		return
	}
	var (
		groups []string
		err    error
	)
	if cfg.UsesDSMGroups() {
		ctx, stop := context.WithTimeout(r.Context(), 15*time.Second)
		defer stop()
		session, loginErr := s.accountAdmin.Login(ctx)
		if loginErr != nil {
			accountFailure(w, r, loginErr)
			return
		}
		defer session.Close()
		groups, err = s.resolveManagedGroups(ctx, session, cfg)
		if err != nil {
			accountFailure(w, r, err)
			return
		}
	} else {
		groups, _ = s.resolveManagedGroups(r.Context(), nil, cfg)
	}
	send(w, http.StatusOK, map[string]any{
		"groups_source": cfg.EffectiveGroupsSource(),
		"groups":        groups,
	})
}

func (s *Server) accountCapabilities(w http.ResponseWriter, r *http.Request) {
	auth, cfg, ok := s.accountAccess(w, r, "read")
	if !ok {
		return
	}
	rights := s.applicationAccountOperations(cfg, auth.principal)
	if s.settingsAllowed(auth) {
		rights = slices.Clone(config.AccountOperations)
	}
	var aclRoots []map[string]string
	for _, root := range s.config.Roots {
		if s.aclAllowed(auth.principal, auth.name, root.ID) {
			aclRoots = append(aclRoots, map[string]string{"id": root.ID, "label": s.taskRootLabel(root.ID)})
		}
	}
	groups := cfg.Groups
	if cfg.UsesDSMGroups() {
		ctx, stop := context.WithTimeout(r.Context(), 15*time.Second)
		defer stop()
		session, err := s.accountAdmin.Login(ctx)
		if err != nil {
			accountFailure(w, r, err)
			return
		}
		defer session.Close()
		groups, err = s.resolveManagedGroups(ctx, session, cfg)
		if err != nil {
			accountFailure(w, r, err)
			return
		}
	}
	send(w, http.StatusOK, map[string]any{"acl_roots": aclRoots, "backend": "synology_dsm", "user_prefix": cfg.UsersPrefix,
		"operations": rights, "groups_source": cfg.EffectiveGroupsSource(), "groups": groups, "shares": cfg.Shares, "welcome_mail": cfg.WelcomeMail != nil,
		"welcome_mail_includes_password": cfg.WelcomeMail != nil && cfg.WelcomeMail.ShowPassword})
}

func accountFailure(w http.ResponseWriter, r *http.Request, err error) {
	code := "nas_management_unavailable"
	switch {
	case errors.Is(err, nas.ErrUnauthorized):
		code = "permission_denied"
	case errors.Is(err, nas.ErrManagementRejected):
		code = "nas_management_rejected"
	}
	fail(w, r, code)
}

// accountUserAllowed 执行第一层与第二层护栏校验：
// 第一层：内置永久禁止（admin / guest / root / 管理账号自身 / NFM 管理员 administration.users）；
// 第二层：配置项 protected_users 与可选 user_prefix 约束。
func (s *Server) accountUserAllowed(cfg *config.AccountManagement, name string) bool {
	if cfg == nil || !cfg.AllowsUser(name) {
		return false
	}
	if s.config.Administration != nil && slices.ContainsFunc(s.config.Administration.Users, func(admin string) bool {
		return strings.EqualFold(admin, name)
	}) {
		return false
	}
	return true
}

// dsmAdministratorSet 查询 DSM administrators 组成员并返回小写用户名集合。
func (s *Server) dsmAdministratorSet(ctx context.Context, session *nas.AdminSession) (map[string]bool, error) {
	var response struct {
		Users []struct {
			Name string `json:"name"`
		} `json:"users"`
	}
	if err := session.Call(ctx, "SYNO.Core.Group.Member", "list", map[string]any{
		"group":   "administrators",
		"type":    "local",
		"members": true,
	}, &response); err != nil {
		return nil, err
	}
	if response.Users == nil {
		return nil, nas.ErrUnavailable
	}
	admins := make(map[string]bool, len(response.Users))
	for _, member := range response.Users {
		admins[strings.ToLower(member.Name)] = true
	}
	return admins, nil
}

// ensureNotDSMAdministrator 执行第三层护栏：写操作前向 DSM 实时查询 administrators 组成员，凡属管理员组一律拒绝。
func (s *Server) ensureNotDSMAdministrator(ctx context.Context, session *nas.AdminSession, name string) error {
	admins, err := s.dsmAdministratorSet(ctx, session)
	if err != nil {
		return err
	}
	if admins[strings.ToLower(name)] {
		return nas.ErrUnauthorized
	}
	return nil
}

func (s *Server) accountIdentity(cfg *config.AccountManagement, name string) (nasAccount, error) {
	if !s.accountUserAllowed(cfg, name) {
		return nasAccount{}, nas.ErrUnauthorized
	}
	identity, err := nas.ReadIdentity(s.config.NAS.IdentityDirectory, name)
	if err != nil {
		return nasAccount{}, err
	}
	if slices.ContainsFunc(identity.Groups, func(group string) bool { return strings.EqualFold(group, "administrators") }) {
		return nasAccount{}, nas.ErrUnauthorized
	}
	groups := slices.Clone(identity.Groups)
	slices.Sort(groups)
	return nasAccount{ID: nas.Principal(identity, nil).ID, Name: identity.Name, Groups: groups}, nil
}

func (s *Server) getNASAccount(w http.ResponseWriter, r *http.Request) {
	_, cfg, ok := s.accountAccess(w, r, "read")
	if !ok {
		return
	}
	account, err := s.accountIdentity(cfg, r.PathValue("name"))
	if err != nil {
		if errors.Is(err, nas.ErrUnauthorized) {
			fail(w, r, "permission_denied")
			return
		}
		fail(w, r, "not_found")
		return
	}
	send(w, http.StatusOK, account)
}

func (s *Server) listNASAccounts(w http.ResponseWriter, r *http.Request) {
	_, cfg, ok := s.accountAccess(w, r, "read")
	if !ok {
		return
	}
	offset := 0
	query := r.URL.Query()
	if query.Get("offset") != "" {
		var err error
		offset, err = strconv.Atoi(query.Get("offset"))
		if err != nil || offset < 0 || offset > 100000 {
			fail(w, r, "invalid_request")
			return
		}
	}
	keyword := strings.ToLower(query.Get("q"))
	if len(keyword) > 128 || containsControl(keyword) {
		fail(w, r, "invalid_request")
		return
	}
	ctx, stop := context.WithTimeout(r.Context(), 15*time.Second)
	defer stop()
	session, err := s.accountAdmin.Login(ctx)
	if err != nil {
		accountFailure(w, r, err)
		return
	}
	defer session.Close()
	admins, err := s.dsmAdministratorSet(ctx, session)
	if err != nil {
		accountFailure(w, r, err)
		return
	}
	const (
		limit    = 50
		maxPages = 20
	)
	items := []nasAccount{}
	cursor := offset
	hasMore := false
	for pageIndex := 0; pageIndex < maxPages; pageIndex++ {
		var list struct {
			Users []struct {
				Name    string `json:"name"`
				Expired string `json:"expired"`
			} `json:"users"`
			Total int `json:"total"`
		}
		if err := session.Call(ctx, "SYNO.Core.User", "list", map[string]any{"type": "local", "offset": cursor, "limit": limit, "additional": []string{"expired"}}, &list); err != nil {
			accountFailure(w, r, err)
			return
		}
		if list.Users == nil || len(list.Users) > limit {
			accountFailure(w, r, nas.ErrUnavailable)
			return
		}
		if len(list.Users) == 0 {
			hasMore = false
			break
		}
		consumed := 0
		for _, row := range list.Users {
			consumed++
			if admins[strings.ToLower(row.Name)] {
				continue
			}
			if strings.Contains(strings.ToLower(row.Name), keyword) {
				if account, err := s.accountIdentity(cfg, row.Name); err == nil {
					account.State = displayNASAccountState(row.Expired)
					items = append(items, account)
					if len(items) >= limit {
						break
					}
				}
			}
		}
		cursor += consumed
		exhausted := (list.Total > 0 && cursor >= list.Total) || (list.Total == 0 && consumed == len(list.Users) && len(list.Users) < limit)
		if exhausted {
			hasMore = false
			break
		}
		hasMore = true
		if len(items) >= limit {
			break
		}
	}
	page := map[string]any{"items": items}
	if hasMore && cursor > offset {
		page["next_offset"] = cursor
	}
	send(w, http.StatusOK, page)
}

type accountOpening struct {
	ID       string      `json:"id"`
	State    string      `json:"state"`
	Username string      `json:"username"`
	Account  *nasAccount `json:"account,omitempty"`
	Mail     string      `json:"mail"`
	At       int64       `json:"created_ms"`
	Reason   string      `json:"error_code,omitempty"`
}

type accountOpeningRecord struct {
	accountOpening
	RequestHash string `json:"request_hash"`
}

func (s *Server) saveAccountOpening(key, previous string, record accountOpeningRecord) (string, error) {
	value, err := json.Marshal(record)
	if err != nil {
		return "", err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	ok, err := s.store.WriteMetadata(ctx, key, previous, string(value))
	if err == nil && !ok {
		err = store.ErrConflict
	}
	return string(value), err
}

func openingKey(principal, key string) string {
	return "account_opening/" + config.KeyHash(principal+"\x00"+key)
}

func accountKey(r *http.Request) string {
	key := r.Header.Get("Idempotency-Key")
	if len(key) < 8 || len(key) > 128 || containsControl(key) {
		return ""
	}
	return key
}

func (s *Server) getAccountOpening(w http.ResponseWriter, r *http.Request) {
	auth, _, ok := s.accountAccess(w, r, "create")
	if !ok {
		return
	}
	key := accountKey(r)
	if key == "" {
		fail(w, r, "invalid_request")
		return
	}
	raw, err := s.store.ReadMetadata(r.Context(), openingKey(auth.principal.ID, key))
	var record accountOpeningRecord
	if err != nil || raw == "" || json.Unmarshal([]byte(raw), &record) != nil {
		fail(w, r, "not_found")
		return
	}
	send(w, http.StatusOK, record.accountOpening)
}

type accountOpeningInput struct {
	Name        string   `json:"username"`
	Password    string   `json:"password"`
	Email       string   `json:"email,omitempty"`
	Description string   `json:"description,omitempty"`
	Groups      []string `json:"groups,omitempty"`
}

func validInitialPassword(value string) bool {
	return value != "" && len(value) <= 256 && !containsControl(value)
}

func allowedGroupsFromList(allowed []string, input []string) bool {
	if len(input) > len(allowed) {
		return false
	}
	seen := map[string]bool{}
	for _, group := range input {
		if seen[group] || !slices.Contains(allowed, group) {
			return false
		}
		seen[group] = true
	}
	return true
}

func allowedGroupsPrecheck(cfg *config.AccountManagement, input []string) bool {
	if !cfg.UsesDSMGroups() {
		return allowedGroupsFromList(cfg.Groups, input)
	}
	if len(input) > 64 {
		return false
	}
	seen := map[string]bool{}
	for _, group := range input {
		if seen[group] || !cfg.AllowsGroupName(group) {
			return false
		}
		seen[group] = true
	}
	return true
}

func (s *Server) createNASAccount(w http.ResponseWriter, r *http.Request) {
	auth, cfg, ok := s.accountAccess(w, r, "create")
	if !ok {
		return
	}
	var input accountOpeningInput
	if !decode(w, r, &input) {
		return
	}
	key := accountKey(r)
	if key == "" || !s.accountUserAllowed(cfg, input.Name) || !validInitialPassword(input.Password) ||
		input.Email != "" && !nas.WelcomeRecipient(input.Email) || len(input.Description) > 240 || containsControl(input.Description) ||
		!allowedGroupsPrecheck(cfg, input.Groups) {
		fail(w, r, "invalid_request")
		return
	}
	if len(input.Groups) > 0 && !s.hasAccountOperation(auth, cfg, "groups") {
		fail(w, r, "permission_denied")
		return
	}
	ctx, stop := context.WithTimeout(r.Context(), 35*time.Second)
	defer stop()
	unlock, err := s.accountLocks.acquire(ctx, strings.ToLower(input.Name))
	if err != nil {
		fail(w, r, "timeout")
		return
	}
	defer unlock()
	slices.Sort(input.Groups)
	fingerprintInput := input
	fingerprintInput.Password = ""
	fingerprint, _ := json.Marshal(fingerprintInput)
	fingerprintHash := config.KeyHash(string(fingerprint))
	recordKey := openingKey(auth.principal.ID, key)
	raw, err := s.store.ReadMetadata(ctx, recordKey)
	if err != nil {
		fail(w, r, "storage_failure")
		return
	}
	if raw != "" {
		var prior accountOpeningRecord
		if json.Unmarshal([]byte(raw), &prior) != nil || prior.RequestHash != fingerprintHash {
			fail(w, r, "idempotency_conflict")
			return
		}
		send(w, http.StatusOK, prior.accountOpening)
		return
	}
	if _, err := nas.ReadIdentity(s.config.NAS.IdentityDirectory, input.Name); err == nil {
		fail(w, r, "conflict")
		return
	} else if !errors.Is(err, nas.ErrUnauthorized) {
		accountFailure(w, r, err)
		return
	}
	session, err := s.accountAdmin.Login(ctx)
	if err != nil {
		accountFailure(w, r, err)
		return
	}
	defer session.Close()
	if cfg.UsesDSMGroups() && len(input.Groups) > 0 {
		managedGroups, err := s.resolveManagedGroups(ctx, session, cfg)
		if err != nil {
			accountFailure(w, r, err)
			return
		}
		if !allowedGroupsFromList(managedGroups, input.Groups) {
			fail(w, r, "invalid_request")
			return
		}
	}
	record := accountOpeningRecord{accountOpening: accountOpening{ID: store.ID(), Username: input.Name,
		State: "needs_verification", Mail: "not_sent", At: time.Now().UnixMilli()}, RequestHash: fingerprintHash}
	raw, err = s.saveAccountOpening(recordKey, "", record)
	if err != nil {
		fail(w, r, "storage_failure")
		return
	}
	err = session.Call(ctx, "SYNO.Core.User", "create", map[string]any{"name": input.Name, "password": input.Password,
		"email": input.Email, "description": input.Description, "notify": false}, nil)
	if err != nil {
		if errors.Is(err, nas.ErrManagementRejected) || errors.Is(err, nas.ErrUnauthorized) {
			record.State, record.Reason = "failed", "nas_management_rejected"
		}
		s.finishAccountOpening(w, r, recordKey, raw, record, http.StatusOK)
		return
	}
	account, err := s.accountIdentity(cfg, input.Name)
	if err != nil {
		s.finishAccountOpening(w, r, recordKey, raw, record, http.StatusOK)
		return
	}
	record.Account = &account
	for _, group := range input.Groups {
		if slices.Contains(account.Groups, group) {
			continue
		}
		next, err := s.changeAccountGroup(ctx, session, cfg, account, group, true)
		if err != nil {
			record.State, record.Reason = "partial", "nas_membership_unverified"
			s.finishAccountOpening(w, r, recordKey, raw, record, http.StatusCreated)
			return
		}
		account = next
	}
	record.State = "completed"
	if cfg.WelcomeMail != nil && input.Email != "" {
		record.Mail = "sending"
		raw, err = s.saveAccountOpening(recordKey, raw, record)
		if err != nil {
			fail(w, r, "storage_failure")
			return
		}
		if err := s.sendWelcome(ctx, *cfg.WelcomeMail, input.Email, account.Name, input.Password, account.Groups); err != nil {
			record.Mail = "needs_verification"
		} else {
			record.Mail = "sent"
		}
	}
	s.finishAccountOpening(w, r, recordKey, raw, record, http.StatusCreated)
}

func (s *Server) finishAccountOpening(w http.ResponseWriter, r *http.Request, key, raw string, record accountOpeningRecord, status int) {
	if _, err := s.saveAccountOpening(key, raw, record); err != nil {
		fail(w, r, "storage_failure")
		return
	}
	send(w, status, record.accountOpening)
}
