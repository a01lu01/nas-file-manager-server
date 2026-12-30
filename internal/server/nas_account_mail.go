package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/a01lu01/nas-file-manager-server/internal/config"
	"github.com/a01lu01/nas-file-manager-server/internal/nas"
	"github.com/a01lu01/nas-file-manager-server/internal/store"
)

// Leave room for the entire bounded request, including its final storage write.
const welcomeMailResultTimeout = 2 * time.Minute

type welcomeMailRetry struct {
	Notification *accountNotice `json:"notification,omitempty"`
	Confirm      bool           `json:"confirm"`
	MailStamp    int64          `json:"mail_stamp"`
}

func welcomeMailState(state string, stamp int64) string {
	if state == "sending" && stamp <= time.Now().Add(-welcomeMailResultTimeout).UnixMilli() {
		return "needs_verification"
	}
	return state
}

func canRetryWelcomeMail(state string) bool {
	return state == "failed" || state == "needs_verification"
}

func (record accountOpeningRecord) view() accountOpening {
	view := record.accountOpening
	view.Mail = welcomeMailState(view.Mail, record.MailAttemptMS)
	if view.State == "completed" && canRetryWelcomeMail(view.Mail) && record.MailRecipient != "" {
		view.MailStamp = record.MailAttemptMS
	}
	return view
}

func (s *Server) readAccountOpening(ctx context.Context, key string) (accountOpeningRecord, string, error) {
	raw, err := s.store.ReadMetadata(ctx, key)
	var record accountOpeningRecord
	if err != nil {
		return record, "", err
	}
	if raw == "" {
		return record, "", store.ErrNotFound
	}
	err = json.Unmarshal([]byte(raw), &record)
	return record, raw, err
}

// A retry uses the current account identity and the original destination. It
// does not update DSM and will not send to a changed or unverified address.
func (s *Server) welcomeMailAccount(ctx context.Context, cfg *config.AccountManagement, name, id, recipient string) (nasAccount, error) {
	account, err := s.accountIdentity(cfg, name)
	if err != nil || account.ID != id || !nas.WelcomeRecipient(recipient) {
		return nasAccount{}, store.ErrConflict
	}
	session, err := s.accountAdmin.Login(ctx)
	if err != nil {
		return nasAccount{}, err
	}
	defer session.Close()
	if _, err := s.accountMailbox(ctx, session, cfg, account, recipient, false); err != nil {
		return nasAccount{}, err
	}
	return account, nil
}

func (s *Server) retryAccountOpeningMail(w http.ResponseWriter, r *http.Request) {
	auth, cfg, ok := s.accountAccess(w, r, "create")
	if !ok {
		return
	}
	var input welcomeMailRetry
	if !decode(w, r, &input) {
		return
	}
	key := accountKey(r)
	if key == "" || !input.Confirm || input.MailStamp <= 0 {
		fail(w, r, "invalid_request")
		return
	}
	mail := s.config.WelcomeMailSettings()
	if mail == nil {
		fail(w, r, "capability_unavailable")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 35*time.Second)
	defer cancel()
	recordKey := openingKey(auth.principal.ID, key)
	record, _, err := s.readAccountOpening(ctx, recordKey)
	if err != nil {
		welcomeMailRetryFailure(w, r, err)
		return
	}
	unlock, err := s.accountLocks.acquire(ctx, strings.ToLower(record.Username))
	if err != nil {
		fail(w, r, "timeout")
		return
	}
	defer unlock()
	record, raw, err := s.readAccountOpening(ctx, recordKey)
	if err != nil {
		welcomeMailRetryFailure(w, r, err)
		return
	}
	if record.view().MailStamp != input.MailStamp || record.Account == nil {
		fail(w, r, "precondition_failed")
		return
	}
	if !input.Notification.validRetry(record.NoticeDigest) {
		fail(w, r, "precondition_failed")
		return
	}
	mail = s.noticeMail(input.Notification, false)
	account, err := s.welcomeMailAccount(ctx, cfg, record.Username, record.Account.ID, record.MailRecipient)
	if err != nil {
		welcomeMailRetryFailure(w, r, err)
		return
	}
	record.Mail, record.MailAttemptMS = "sending", max(time.Now().UnixMilli(), record.MailAttemptMS+1)
	raw, err = s.saveAccountOpening(recordKey, raw, record)
	if err != nil {
		fail(w, r, "storage_failure")
		return
	}
	mail.ShowPassword = false
	record.Mail, _ = nas.MailResult(s.sendWelcome(ctx, *mail, record.MailRecipient, account.Name, "", account.Groups))
	s.finishAccountOpening(w, r, recordKey, raw, record, http.StatusOK)
}

func (s *Server) retryAccountBatchMail(w http.ResponseWriter, r *http.Request) {
	auth, cfg, ok := s.accountBatchAccess(w, r, false)
	if !ok {
		return
	}
	var input welcomeMailRetry
	if !decode(w, r, &input) {
		return
	}
	if !input.Confirm || input.MailStamp <= 0 {
		fail(w, r, "invalid_request")
		return
	}
	mail := s.config.WelcomeMailSettings()
	if mail == nil {
		fail(w, r, "capability_unavailable")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 35*time.Second)
	defer cancel()
	item, err := s.store.GetAccountBatchItem(ctx, r.PathValue("id"), r.PathValue("item"), auth.principal.ID)
	if err != nil {
		welcomeMailRetryFailure(w, r, err)
		return
	}
	unlock, err := s.accountLocks.acquire(ctx, strings.ToLower(item.Username))
	if err != nil {
		fail(w, r, "timeout")
		return
	}
	defer unlock()
	if item.State != "completed" || item.UpdatedMS != input.MailStamp || !canRetryWelcomeMail(welcomeMailState(item.MailStep, item.UpdatedMS)) {
		fail(w, r, "precondition_failed")
		return
	}
	if !input.Notification.validRetry(item.NoticeDigest) {
		fail(w, r, "precondition_failed")
		return
	}
	mail = s.noticeMail(input.Notification, false)
	account, err := s.welcomeMailAccount(ctx, cfg, item.Username, item.AccountID, item.Email)
	if err != nil {
		welcomeMailRetryFailure(w, r, err)
		return
	}
	if err := s.store.StartAccountBatchMailRetry(ctx, item); err != nil {
		welcomeMailRetryFailure(w, r, err)
		return
	}
	mail.ShowPassword = false
	state, _ := nas.MailResult(s.sendWelcome(ctx, *mail, item.Email, account.Name, "", account.Groups))
	item, err = s.store.FinishAccountBatchMail(item, state)
	if err != nil {
		welcomeMailRetryFailure(w, r, err)
		return
	}
	send(w, http.StatusOK, item)
}

func welcomeMailRetryFailure(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, store.ErrConflict):
		fail(w, r, "precondition_failed")
	case errors.Is(err, store.ErrNotFound):
		fail(w, r, "not_found")
	case errors.Is(err, nas.ErrUnauthorized), errors.Is(err, nas.ErrUnavailable), errors.Is(err, nas.ErrManagementRejected):
		accountFailure(w, r, err)
	default:
		fail(w, r, "storage_failure")
	}
}
