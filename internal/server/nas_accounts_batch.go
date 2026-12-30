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
	"github.com/a01lu01/nas-file-manager-server/internal/store"
)

const maxAccountBatchItems = 50

type accountBatchShareInput struct {
	Share      string `json:"share"`
	Permission string `json:"permission"`
}

// Only the process issuing the first create can access this input. A retry
// must resupply its message, and may never include a password in the mail.
type accountBatchSecret struct {
	password string
	notice   *accountNotice
	retry    bool
}

type accountBatchEntryInput struct {
	Notification *accountNotice           `json:"notification,omitempty"`
	Username     string                   `json:"username"`
	Password     string                   `json:"password"`
	Email        string                   `json:"email,omitempty"`
	Description  string                   `json:"description,omitempty"`
	Groups       []string                 `json:"groups,omitempty"`
	Shares       []accountBatchShareInput `json:"shares,omitempty"`
}

type accountBatchRequest struct {
	Items []accountBatchEntryInput `json:"items"`
}

type accountBatchPreviewItem struct {
	Index    int      `json:"index"`
	Username string   `json:"username"`
	Status   string   `json:"status"`
	Issues   []string `json:"issues,omitempty"`
}

func (s *Server) accountBatchAccess(w http.ResponseWriter, r *http.Request, allowReadOnly bool) (requestAuth, *config.AccountManagement, bool) {
	auth, ok := s.authenticate(w, r)
	if !ok {
		return auth, nil, false
	}
	cfg := s.managementSettings()
	allowed := s.hasAccountOperation(auth, cfg, "create") || (allowReadOnly && s.hasAccountOperation(auth, cfg, "read"))
	if auth.principal.Kind == "worker" || !allowed {
		fail(w, r, "permission_denied")
		return auth, nil, false
	}
	if cfg == nil || s.accountAdmin == nil {
		fail(w, r, "capability_unavailable")
		return auth, nil, false
	}
	return auth, cfg, true
}

func allowedBatchShares(cfg *config.AccountManagement, shares []accountBatchShareInput) bool {
	if len(shares) > len(cfg.Shares) {
		return false
	}
	seen := map[string]bool{}
	for _, item := range shares {
		key := strings.ToLower(item.Share)
		if seen[key] || !slices.Contains(cfg.Shares, item.Share) || !slices.Contains([]string{"ro", "rw", "na"}, item.Permission) {
			return false
		}
		seen[key] = true
	}
	return true
}

func (s *Server) isProtectedAccountName(cfg *config.AccountManagement, name string) bool {
	if strings.EqualFold(name, cfg.Username) ||
		strings.EqualFold(name, "admin") ||
		strings.EqualFold(name, "guest") ||
		strings.EqualFold(name, "root") {
		return true
	}
	for _, protected := range cfg.ProtectedUsers {
		if strings.EqualFold(name, protected) {
			return true
		}
	}
	if s.config.Administration != nil {
		for _, admin := range s.config.Administration.Users {
			if strings.EqualFold(name, admin) {
				return true
			}
		}
	}
	return false
}

func (s *Server) resolveBatchGroups(ctx context.Context, cfg *config.AccountManagement, items []accountBatchEntryInput) ([]string, error) {
	if !cfg.UsesDSMGroups() {
		return cfg.Groups, nil
	}
	needGroups := false
	for _, item := range items {
		if len(item.Groups) > 0 {
			needGroups = true
			break
		}
	}
	if !needGroups {
		return []string{}, nil
	}
	queryCtx, stop := context.WithTimeout(ctx, 15*time.Second)
	defer stop()
	session, err := s.accountAdmin.Login(queryCtx)
	if err != nil {
		return nil, err
	}
	defer session.Close()
	return s.resolveManagedGroups(queryCtx, session, cfg)
}

func (s *Server) previewAccountBatchItems(cfg *config.AccountManagement, items []accountBatchEntryInput, managedGroups []string) ([]accountBatchPreviewItem, int, int) {
	seenNames := map[string]bool{}
	results := make([]accountBatchPreviewItem, 0, len(items))
	readyCount, blockedCount := 0, 0
	for index, item := range items {
		issues := []string{}
		name := strings.TrimSpace(item.Username)
		if name != item.Username || name == "" {
			issues = append(issues, "invalid_username")
		} else if s.isProtectedAccountName(cfg, name) {
			issues = append(issues, "protected_user")
		} else if !s.accountUserAllowed(cfg, name) {
			issues = append(issues, "invalid_username")
		}
		lower := strings.ToLower(name)
		if lower != "" {
			if seenNames[lower] {
				issues = append(issues, "duplicate_in_batch")
			}
			seenNames[lower] = true
		}
		if name != "" && !slices.Contains(issues, "invalid_username") && !slices.Contains(issues, "protected_user") {
			if _, err := nas.ReadIdentity(s.config.NAS.IdentityDirectory, name); err == nil {
				issues = append(issues, "already_exists")
			}
		}
		if !validInitialPassword(item.Password) {
			issues = append(issues, "invalid_password")
		}
		if code := s.validateNotice(item.Notification, true, item.Email, item.Password); code != "" {
			issues = append(issues, "invalid_notification")
		}
		if item.Email != "" && !nas.WelcomeRecipient(item.Email) {
			issues = append(issues, "invalid_email")
		}
		if len(item.Description) > 240 || containsControl(item.Description) {
			issues = append(issues, "invalid_description")
		}
		if !allowedGroupsFromList(managedGroups, item.Groups) {
			issues = append(issues, "invalid_group")
		}
		if !allowedBatchShares(cfg, item.Shares) {
			issues = append(issues, "invalid_share")
		}
		status := "ready"
		if len(issues) > 0 {
			status = "blocked"
			blockedCount++
		} else {
			readyCount++
		}
		results = append(results, accountBatchPreviewItem{
			Index:    index,
			Username: item.Username,
			Status:   status,
			Issues:   issues,
		})
	}
	return results, readyCount, blockedCount
}

func (s *Server) previewNASAccountBatch(w http.ResponseWriter, r *http.Request) {
	auth, cfg, ok := s.accountBatchAccess(w, r, false)
	if !ok {
		return
	}
	var input accountBatchRequest
	if !decodeLimit(w, r, &input, 2<<20) {
		return
	}
	if len(input.Items) == 0 || len(input.Items) > maxAccountBatchItems {
		fail(w, r, "invalid_request")
		return
	}
	if !s.checkBatchItemOperationPermissions(w, r, auth, cfg, input.Items) {
		return
	}
	managedGroups, err := s.resolveBatchGroups(r.Context(), cfg, input.Items)
	if err != nil {
		accountFailure(w, r, err)
		return
	}
	results, readyCount, blockedCount := s.previewAccountBatchItems(cfg, input.Items, managedGroups)
	send(w, http.StatusOK, map[string]any{
		"valid":   blockedCount == 0,
		"total":   len(results),
		"ready":   readyCount,
		"blocked": blockedCount,
		"items":   results,
	})
}

func (s *Server) checkBatchItemOperationPermissions(w http.ResponseWriter, r *http.Request, auth requestAuth, cfg *config.AccountManagement, items []accountBatchEntryInput) bool {
	needGroups := false
	needShares := false
	for _, item := range items {
		if len(item.Groups) > 0 {
			needGroups = true
		}
		if len(item.Shares) > 0 {
			needShares = true
		}
	}
	if needGroups && !s.hasAccountOperation(auth, cfg, "groups") {
		fail(w, r, "permission_denied")
		return false
	}
	if needShares && !s.hasAccountOperation(auth, cfg, "permissions") {
		fail(w, r, "permission_denied")
		return false
	}
	return true
}

func (s *Server) createNASAccountBatch(w http.ResponseWriter, r *http.Request) {
	auth, cfg, ok := s.accountBatchAccess(w, r, false)
	if !ok {
		return
	}
	key := accountKey(r)
	if key == "" {
		fail(w, r, "invalid_request")
		return
	}
	var input accountBatchRequest
	if !decodeLimit(w, r, &input, 2<<20) {
		return
	}
	if len(input.Items) == 0 || len(input.Items) > maxAccountBatchItems {
		fail(w, r, "invalid_request")
		return
	}
	if !s.checkBatchItemOperationPermissions(w, r, auth, cfg, input.Items) {
		return
	}

	storeInputs := make([]store.AccountBatchItemInput, 0, len(input.Items))
	for _, item := range input.Items {
		groups := slices.Clone(item.Groups)
		slices.Sort(groups)
		shares := make([]store.AccountBatchShare, 0, len(item.Shares))
		for _, sh := range item.Shares {
			shares = append(shares, store.AccountBatchShare{Share: sh.Share, Permission: sh.Permission})
		}
		slices.SortFunc(shares, func(a, b store.AccountBatchShare) int {
			return strings.Compare(strings.ToLower(a.Share), strings.ToLower(b.Share))
		})
		storeInputs = append(storeInputs, store.AccountBatchItemInput{
			NoticeDigest:    item.Notification.digest(),
			IncludePassword: item.Notification != nil && item.Notification.IncludePassword,
			Username:        item.Username,
			Email:           item.Email,
			Description:     item.Description,
			Groups:          groups,
			Shares:          shares,
		})
	}
	// 指纹故意不包含明文密码，确保任何持久化数据或日志中不留密码痕迹。
	fingerprintBody, _ := json.Marshal(storeInputs)
	fingerprint := config.KeyHash(string(fingerprintBody))

	// 先检查是否幂等重放，避免因已创建账号导致预检报 already_exists 而破坏幂等返回。
	existingBatch, found, err := s.store.FindAccountBatchByKey(r.Context(), auth.principal.ID, key, fingerprint)
	if err != nil {
		if errors.Is(err, store.ErrConflict) {
			fail(w, r, "idempotency_conflict")
			return
		}
		fail(w, r, "storage_failure")
		return
	}
	if found {
		send(w, http.StatusOK, existingBatch)
		return
	}

	// 新建批次前执行全量预检（dsm 模式下单次拉取实时群组），拦截时不写入幽灵记录。
	managedGroups, err := s.resolveBatchGroups(r.Context(), cfg, input.Items)
	if err != nil {
		accountFailure(w, r, err)
		return
	}
	_, _, blocked := s.previewAccountBatchItems(cfg, input.Items, managedGroups)
	if blocked > 0 {
		fail(w, r, "invalid_request")
		return
	}

	// Serialize the commit with the in-memory handoff. An already awake worker
	// can claim new rows before wakeAccountBatches is called.
	s.batchSecretsMu.Lock()
	batch, created, err := s.store.CreateAccountBatch(r.Context(), auth.principal.ID, key, fingerprint, storeInputs)
	if created && err == nil {
		for i, item := range batch.Items {
			source := input.Items[i]
			s.batchSecrets[item.ID] = accountBatchSecret{password: source.Password, notice: source.Notification}
		}
	}
	s.batchSecretsMu.Unlock()
	if err != nil {
		switch {
		case errors.Is(err, store.ErrConflict):
			fail(w, r, "idempotency_conflict")
		default:
			fail(w, r, "storage_failure")
		}
		return
	}
	if created {
		s.wakeAccountBatches()
		send(w, http.StatusAccepted, batch)
		return
	}
	send(w, http.StatusOK, batch)
}

func (s *Server) listNASAccountBatches(w http.ResponseWriter, r *http.Request) {
	auth, _, ok := s.accountBatchAccess(w, r, true)
	if !ok {
		return
	}
	batches, err := s.store.ListAccountBatches(r.Context(), auth.principal.ID, 50)
	if err != nil {
		fail(w, r, "storage_failure")
		return
	}
	send(w, http.StatusOK, map[string]any{"items": batches})
}

func (s *Server) getNASAccountBatch(w http.ResponseWriter, r *http.Request) {
	auth, _, ok := s.accountBatchAccess(w, r, true)
	if !ok {
		return
	}
	batch, err := s.store.GetAccountBatch(r.Context(), r.PathValue("id"), auth.principal.ID)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			fail(w, r, "not_found")
			return
		}
		fail(w, r, "storage_failure")
		return
	}
	for i := range batch.Items {
		item := &batch.Items[i]
		item.MailStep = welcomeMailState(item.MailStep, item.UpdatedMS)
	}
	send(w, http.StatusOK, batch)
}

func (s *Server) cancelNASAccountBatch(w http.ResponseWriter, r *http.Request) {
	auth, _, ok := s.accountBatchAccess(w, r, false)
	if !ok {
		return
	}
	batch, err := s.store.CancelAccountBatch(r.Context(), r.PathValue("id"), auth.principal.ID)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			fail(w, r, "not_found")
			return
		}
		fail(w, r, "storage_failure")
		return
	}
	s.batchSecretsMu.Lock()
	for _, item := range batch.Items {
		if item.State == "stopped" || item.State == "completed" {
			delete(s.batchSecrets, item.ID)
		}
	}
	s.batchSecretsMu.Unlock()
	send(w, http.StatusOK, batch)
}

func (s *Server) retryNASAccountBatchItem(w http.ResponseWriter, r *http.Request) {
	auth, _, ok := s.accountBatchAccess(w, r, false)
	if !ok {
		return
	}
	var input struct {
		Notification *accountNotice `json:"notification,omitempty"`
		Password     string         `json:"password,omitempty"`
	}
	if r.Body != nil && r.ContentLength != 0 {
		if !decode(w, r, &input) {
			return
		}
		if input.Password != "" && !validInitialPassword(input.Password) {
			fail(w, r, "invalid_request")
			return
		}
	}
	previous, err := s.store.GetAccountBatchItem(r.Context(), r.PathValue("id"), r.PathValue("item"), auth.principal.ID)
	if err != nil {
		welcomeMailRetryFailure(w, r, err)
		return
	}
	if previous.State != "failed" && previous.State != "stopped" {
		fail(w, r, "conflict")
		return
	}
	if input.Notification.digest() != previous.NoticeDigest || input.Notification != nil && input.Notification.IncludePassword {
		fail(w, r, "precondition_failed")
		return
	}
	if code := s.validateNotice(input.Notification, true, previous.Email, input.Password); code != "" {
		fail(w, r, code)
		return
	}
	s.batchSecretsMu.Lock()
	batch, item, err := s.store.RetryAccountBatchItem(r.Context(), r.PathValue("id"), r.PathValue("item"), auth.principal.ID)
	if err == nil {
		s.batchSecrets[item.ID] = accountBatchSecret{password: input.Password, notice: input.Notification, retry: true}
	}
	s.batchSecretsMu.Unlock()
	if err != nil {
		switch {
		case errors.Is(err, store.ErrNotFound):
			fail(w, r, "not_found")
		case errors.Is(err, store.ErrConflict):
			fail(w, r, "conflict")
		default:
			fail(w, r, "storage_failure")
		}
		return
	}
	s.wakeAccountBatches()
	send(w, http.StatusAccepted, batch)
}

func (s *Server) wakeAccountBatches() {
	if s.batchWake == nil {
		return
	}
	select {
	case s.batchWake <- struct{}{}:
	default:
	}
}

func (s *Server) startAccountBatchWorker() {
	if s.managementSettings() == nil || s.accountAdmin == nil {
		return
	}
	s.batchWake = make(chan struct{}, 1)
	s.batchSecrets = map[string]accountBatchSecret{}
	s.jobWorkers.Go(s.runAccountBatchWorker)
}

func (s *Server) runAccountBatchWorker() {
	for {
		for {
			if s.jobContext.Err() != nil {
				return
			}
			_, item, err := s.store.ClaimNextAccountBatchItem(s.jobContext)
			if err != nil {
				break
			}
			s.executeAccountBatchItem(s.jobContext, item)
		}
		select {
		case <-s.jobContext.Done():
			return
		case <-s.batchWake:
		}
	}
}

func (s *Server) executeAccountBatchItem(parent context.Context, item store.AccountBatchItem) {
	s.batchSecretsMu.Lock()
	secret := s.batchSecrets[item.ID]
	delete(s.batchSecrets, item.ID)
	s.batchSecretsMu.Unlock()
	password := secret.password
	if item.NoticeDigest != secret.notice.digest() {
		item.State, item.ErrorCode = "failed", "notification_unavailable"
		_ = s.store.UpdateAccountBatchItem(context.Background(), item)
		return
	}
	cfg := s.managementSettings()
	if cfg == nil || s.accountAdmin == nil {
		item.State, item.ErrorCode = "failed", "capability_unavailable"
		_ = s.store.UpdateAccountBatchItem(context.Background(), item)
		return
	}
	ctx, cancel := context.WithTimeout(parent, 45*time.Second)
	defer cancel()

	unlock, err := s.accountLocks.acquire(ctx, strings.ToLower(item.Username))
	if err != nil {
		item.State, item.ErrorCode = "failed", "timeout"
		_ = s.store.UpdateAccountBatchItem(context.Background(), item)
		return
	}
	defer unlock()

	if !s.accountUserAllowed(cfg, item.Username) {
		item.AccountStep = "failed"
		item.State, item.ErrorCode = "failed", "permission_denied"
		_ = s.store.UpdateAccountBatchItem(context.Background(), item)
		return
	}

	session, err := s.accountAdmin.LoginForAccountCreation(ctx)
	if err != nil {
		item.State, item.ErrorCode = "failed", "nas_management_unavailable"
		_ = s.store.UpdateAccountBatchItem(context.Background(), item)
		return
	}
	defer session.Close()

	var account nasAccount
	// 步骤 1：创建账号并回读确认（已完成则直接回读，绝不重复创建）
	if item.AccountStep != "completed" {
		if password == "" {
			item.AccountStep = "failed"
			item.State, item.ErrorCode = "failed", "password_unavailable"
			_ = s.store.UpdateAccountBatchItem(context.Background(), item)
			return
		}
		if _, err := nas.ReadIdentity(s.config.NAS.IdentityDirectory, item.Username); err == nil {
			item.AccountStep = "failed"
			item.State, item.ErrorCode = "failed", "conflict"
			_ = s.store.UpdateAccountBatchItem(context.Background(), item)
			return
		}
		err = session.CreateLocalAccount(ctx, item.Username, password, item.Email, item.Description)
		if err != nil {
			item.AccountStep = "failed"
			if errors.Is(err, nas.ErrManagementRejected) || errors.Is(err, nas.ErrUnauthorized) {
				item.ErrorCode = "nas_management_rejected"
			} else {
				item.ErrorCode = "nas_management_unavailable"
			}
			item.State = "failed"
			_ = s.store.UpdateAccountBatchItem(context.Background(), item)
			return
		}
		account, err = s.accountIdentity(cfg, item.Username)
		if err != nil {
			item.AccountStep = "failed"
			item.State, item.ErrorCode = "failed", "operation_result_uncertain"
			_ = s.store.UpdateAccountBatchItem(context.Background(), item)
			return
		}
		item.AccountID = account.ID
		item.AccountStep = "completed"
		_ = s.store.UpdateAccountBatchItem(context.Background(), item)
	} else {
		account, err = s.accountIdentity(cfg, item.Username)
		if err != nil || item.AccountID != account.ID {
			item.State, item.ErrorCode = "failed", "not_found"
			_ = s.store.UpdateAccountBatchItem(context.Background(), item)
			return
		}
	}

	// 步骤 2：加入群组并逐个回读确认
	if len(item.Groups) == 0 {
		item.GroupsStep = "skipped"
	} else if item.GroupsStep != "completed" {
		if err := s.ensureNotDSMAdministrator(ctx, session, account.Name); err != nil {
			item.GroupsStep = "failed"
			item.State, item.ErrorCode = "failed", "permission_denied"
			_ = s.store.UpdateAccountBatchItem(context.Background(), item)
			return
		}
		for _, group := range item.Groups {
			if slices.Contains(account.Groups, group) {
				continue
			}
			next, err := s.changeAccountGroup(ctx, session, cfg, account, group, true)
			if err != nil {
				item.GroupsStep = "failed"
				item.State, item.ErrorCode = "failed", "nas_membership_unverified"
				_ = s.store.UpdateAccountBatchItem(context.Background(), item)
				return
			}
			account = next
		}
		item.GroupsStep = "completed"
		_ = s.store.UpdateAccountBatchItem(context.Background(), item)
	}

	// 步骤 3：授予共享目录权限并逐个回读确认
	if len(item.Shares) == 0 {
		item.SharesStep = "skipped"
	} else if item.SharesStep != "completed" {
		if err := s.ensureNotDSMAdministrator(ctx, session, account.Name); err != nil {
			item.SharesStep = "failed"
			item.State, item.ErrorCode = "failed", "permission_denied"
			_ = s.store.UpdateAccountBatchItem(context.Background(), item)
			return
		}
		for _, grant := range item.Shares {
			if err := s.applyBatchSharePermission(ctx, session, account.Name, grant.Share, grant.Permission); err != nil {
				item.SharesStep = "failed"
				item.State, item.ErrorCode = "failed", "nas_share_permission_failed"
				_ = s.store.UpdateAccountBatchItem(context.Background(), item)
				return
			}
		}
		item.SharesStep = "completed"
		_ = s.store.UpdateAccountBatchItem(context.Background(), item)
	}

	item.State = "completed"
	item.ErrorCode = ""
	mail := s.noticeMail(secret.notice, !secret.retry)
	sendMail := mail != nil && item.Email != "" && item.MailStep == "not_sent"
	if sendMail {
		item.MailStep = "sending"
	}
	saveCtx, stop := context.WithTimeout(context.Background(), 5*time.Second)
	err = s.store.UpdateAccountBatchItem(saveCtx, item)
	stop()
	if err != nil || !sendMail {
		return
	}
	if !mail.ShowPassword {
		password = ""
	}
	state := s.deliverOpening(ctx, session, cfg, account, item.Email, password, mail, secret.notice)
	_, _ = s.store.FinishAccountBatchMail(item, state)
}

func (s *Server) applyBatchSharePermission(ctx context.Context, session *nas.AdminSession, username, share, permission string) error {
	unlock, err := s.accountLocks.acquire(ctx, "share:"+strings.ToLower(share))
	if err != nil {
		return err
	}
	defer unlock()

	raw, err := shareACL(ctx, session, share)
	if err != nil {
		return err
	}
	entry := shareAccessEntry{Name: username, Type: "user", Permission: permission}
	next, changed, err := upsertShareACL(raw, entry)
	if err != nil {
		return err
	}
	if !changed {
		return nil
	}
	if err := session.Call(ctx, "SYNO.Core.Share.Permission", "set", map[string]any{"share": share, "permissions": next}, nil); err != nil {
		return err
	}
	s.nas.RevokeManagedPermission("user", username)
	current, err := shareACL(ctx, session, share)
	if err != nil {
		return nas.ErrUnavailable
	}
	_, expected, err := aclRevision(next)
	if err != nil {
		return err
	}
	_, actual, err := aclRevision(current)
	if err != nil || actual != expected {
		return nas.ErrUnavailable
	}
	return nil
}
