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

type changeNotice struct {
	key, raw string
	record   accountOpeningRecord
	notice   *accountNotice
}

func changeKey(actor, key string) string {
	return "account_change/" + config.KeyHash(actor+"\x00"+key)
}

func (c *changeNotice) reply(w http.ResponseWriter, r *http.Request) {
	v := c.record.view()
	if v.State != "completed" || v.Account == nil {
		fail(w, r, "operation_result_uncertain")
		return
	}
	if c.record.Operation == "notice" {
		send(w, 200, map[string]any{"notification_id": v.ID, "mail": v.Mail, "mail_stamp": v.MailStamp})
		return
	}
	send(w, http.StatusOK, struct {
		nasAccount
		NoticeID string `json:"notification_id"`
		Mail     string `json:"mail"`
		Stamp    int64  `json:"mail_stamp,omitempty"`
	}{*v.Account, v.ID, v.Mail, v.MailStamp})
}

// Called under the same per-account lock as the DSM mutation. A durable
// reservation closes the crash window before the first external write.
// A replay of an interrupted mutation must never silently reset a password.
func (s *Server) beginChangeNotice(w http.ResponseWriter, r *http.Request, auth requestAuth, account nasAccount, op string, n *accountNotice, publicFields any, password string) (*changeNotice, bool) {
	if n == nil {
		return nil, true
	}
	key := accountKey(r)
	if key == "" {
		fail(w, r, "invalid_request")
		return nil, false
	}
	if code := s.validateNotice(n, false, "", password); code != "" {
		fail(w, r, code)
		return nil, false
	}
	b, _ := json.Marshal([]any{op, account.Name, account.ID, publicFields, password != ""})
	digest := config.KeyHash(string(b))
	c := &changeNotice{key: changeKey(auth.principal.ID, key), notice: n}
	record, raw, err := s.readAccountOpening(r.Context(), c.key)
	if err == nil {
		if record.RequestHash != digest || record.NoticeDigest != n.digest() {
			fail(w, r, "idempotency_conflict")
			return nil, false
		}
		c.record, c.raw = record, raw
		c.reply(w, r)
		return nil, false
	}
	if !errors.Is(err, store.ErrNotFound) {
		fail(w, r, "storage_failure")
		return nil, false
	}
	c.record = accountOpeningRecord{accountOpening: accountOpening{
		ID: store.ID(), Username: account.Name, State: "needs_verification", Mail: "not_sent", At: time.Now().UnixMilli(),
	}, Actor: auth.principal.ID, Operation: op, RequestHash: digest, NoticeDigest: n.digest()}
	c.raw, err = s.saveAccountOpening(c.key, "", c.record)
	if err != nil {
		welcomeMailRetryFailure(w, r, err)
		return nil, false
	}
	return c, true
}

func (s *Server) finishChangeNotice(w http.ResponseWriter, r *http.Request, c *changeNotice, ctx context.Context, session *nas.AdminSession, cfg *config.AccountManagement, account nasAccount, expected *string) {
	if c == nil {
		send(w, http.StatusOK, account)
		return
	}
	c.record.State = "completed"
	c.record.Account = &account
	if *c.notice.Send {
		c.record.Mail = "failed"
		address := ""
		if expected != nil {
			address = *expected
		}
		if email, err := s.accountMailbox(ctx, session, cfg, account, address, account.State == "disabled"); err == nil && (expected == nil || address == email) {
			c.record.MailRecipient = email
			s.deliverChangeNotice(w, r, c, ctx)
			return
		}
	}
	s.commitChangeNotice(w, r, c)
}

func (s *Server) deliverChangeNotice(w http.ResponseWriter, r *http.Request, c *changeNotice, ctx context.Context) {
	if s.noticeMail(c.notice, false) == nil {
		fail(w, r, "capability_unavailable")
		return
	}
	if err := s.transmitChange(ctx, c); err != nil {
		welcomeMailRetryFailure(w, r, err)
		return
	}
	c.reply(w, r)
}

// Reserve before SMTP, and never treat an interrupted delivery as unsent.
func (s *Server) transmitChange(ctx context.Context, c *changeNotice) error {
	mail := s.noticeMail(c.notice, false)
	if mail == nil {
		return nas.ErrUnavailable
	}
	a := c.record.Account
	c.record.Mail = "sending"
	c.record.MailAttemptMS = max(time.Now().UnixMilli(), c.record.MailAttemptMS+1)
	raw, err := s.saveAccountOpening(c.key, c.raw, c.record)
	if err != nil {
		return err
	}
	c.raw = raw
	c.record.Mail, _ = nas.MailResult(s.sendWelcome(ctx, *mail, c.record.MailRecipient, a.Name, "", a.Groups))
	_, err = s.saveAccountOpening(c.key, c.raw, c.record)
	return err
}

func (s *Server) commitChangeNotice(w http.ResponseWriter, r *http.Request, c *changeNotice) {
	if _, err := s.saveAccountOpening(c.key, c.raw, c.record); err != nil {
		welcomeMailRetryFailure(w, r, err)
		return
	}
	c.reply(w, r)
}

func (s *Server) retryChangeNotice(w http.ResponseWriter, r *http.Request) {
	op := r.PathValue("operation")
	permission := map[string]string{"group": "groups", "profile": "profile", "state": "state", "notice": "mail_send"}[op]
	if permission == "" {
		fail(w, r, "not_found")
		return
	}
	auth, cfg, ok := s.accountAccess(w, r, permission)
	if !ok {
		return
	}
	var input struct {
		welcomeMailRetry
		ID string `json:"account_id"`
	}
	if !decode(w, r, &input) {
		return
	}
	key, name := accountKey(r), r.PathValue("name")
	if key == "" || !input.Confirm || input.MailStamp <= 0 || input.Notification == nil || input.ID == "" || !s.accountUserAllowed(cfg, name) {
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
	c := &changeNotice{key: changeKey(auth.principal.ID, key), notice: input.Notification}
	c.record, c.raw, err = s.readAccountOpening(ctx, c.key)
	if err != nil {
		welcomeMailRetryFailure(w, r, err)
		return
	}
	v := c.record.view()
	if c.record.Operation != op || v.Username != name || v.Account == nil || v.Account.ID != input.ID || v.MailStamp != input.MailStamp || !c.notice.validRetry(c.record.NoticeDigest) {
		fail(w, r, "precondition_failed")
		return
	}
	session, err := s.accountAdmin.Login(ctx)
	if err != nil {
		accountFailure(w, r, err)
		return
	}
	defer session.Close()
	if _, err := s.accountMailbox(ctx, session, cfg, *v.Account, c.record.MailRecipient, v.Account.State == "disabled"); err != nil {
		welcomeMailRetryFailure(w, r, err)
		return
	}
	s.deliverChangeNotice(w, r, c, ctx)
}
