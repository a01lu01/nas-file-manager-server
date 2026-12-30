package server

import (
	"context"
	"errors"
	"github.com/a01lu01/nas-file-manager-server/internal/store"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"
)

func (s *Server) oaNotify(w http.ResponseWriter, r *http.Request) {
	auth, cfg, ok := s.accountAccess(w, r, "mail_send")
	if !ok {
		return
	}
	var in struct {
		ID           string         `json:"account_id"`
		Notification *accountNotice `json:"notification"`
	}
	if !decode(w, r, &in) {
		return
	}
	n := in.Notification
	if n == nil || n.Send == nil || !*n.Send || n.IncludePassword || accountKey(r) == "" {
		fail(w, r, "invalid_request")
		return
	}
	if code := s.validateNotice(n, false, "", ""); code != "" {
		fail(w, r, code)
		return
	}
	ctx, stop := context.WithTimeout(r.Context(), 35*time.Second)
	defer stop()
	name := r.PathValue("name")
	release, e := s.accountLocks.acquire(ctx, strings.ToLower(name))
	if e != nil {
		fail(w, r, "timeout")
		return
	}
	defer release()
	a, e := s.accountIdentity(cfg, name)
	if e != nil || a.ID != in.ID {
		fail(w, r, "precondition_failed")
		return
	}
	sess, e := s.accountAdmin.Login(ctx)
	if e != nil {
		accountFailure(w, r, e)
		return
	}
	defer sess.Close()
	email, e := s.accountMailbox(ctx, sess, cfg, a, "", false)
	if errors.Is(e, store.ErrConflict) {
		failField(w, r, "precondition_failed", "account_id", "mailbox_unavailable_or_disabled")
		return
	}
	if e != nil {
		accountFailure(w, r, e)
		return
	}
	c, proceed := s.beginChangeNotice(w, r, auth, a, "notice", n, in, "")
	if !proceed {
		return
	}
	c.record.Account = &a
	c.record.State = "completed"
	c.record.MailRecipient = email
	s.deliverChangeNotice(w, r, c, ctx)
}
func (s *Server) oaMailRecords(w http.ResponseWriter, r *http.Request) {
	auth, _, ok := s.accountAccess(w, r, "mail_read")
	if !ok {
		return
	}
	q := r.URL.Query()
	f := store.DeliveryFilter{Owner: auth.principal.ID, Name: q.Get("username"), AccountID: q.Get("account_id"), Mail: q.Get("mail"), Business: accountKey(r), Stale: time.Now().Add(-welcomeMailResultTimeout).UnixMilli()}
	if !slices.Contains([]string{"", "not_sent", "sending", "sent", "failed", "needs_verification"}, f.Mail) || r.Header.Get("Idempotency-Key") != "" && f.Business == "" {
		fail(w, r, "invalid_request")
		return
	}
	f.OpeningKey = openingKey(f.Owner, f.Business)
	f.ChangeKey = changeKey(f.Owner, f.Business)
	var offset int64
	for k, v := range map[string]*int64{"from_ms": &f.From, "until_ms": &f.Until, "offset": &offset} {
		if q.Has(k) {
			val, e := strconv.ParseInt(q.Get(k), 10, 64)
			if e != nil || val < 0 {
				fail(w, r, "invalid_request")
				return
			}
			*v = val
		}
	}
	if offset > 1000000 || f.Until > 0 && f.From >= f.Until {
		fail(w, r, "invalid_request")
		return
	}
	f.Offset = int(offset)
	rows, e := s.store.Deliveries(r.Context(), f)
	if e != nil {
		fail(w, r, "storage_failure")
		return
	}
	page := map[string]any{}
	if len(rows) > 50 {
		rows = rows[:50]
		page["next_offset"] = offset + 50
	}
	page["items"] = rows
	send(w, 200, page)
}
