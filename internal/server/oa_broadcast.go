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

const maxRecipients = 100
const deliveryPage = 5

type broadcastInput struct {
	IDs      []string       `json:"account_ids"`
	Groups   []string       `json:"groups"`
	Notice   *accountNotice `json:"notification"`
	Revision string         `json:"revision"`
	Confirm  bool           `json:"confirm"`
	Offset   int            `json:"offset"`
}
type batchRecipient struct {
	ID, Name, MailboxHash string
	Explicit              bool
}
type batchRoster struct {
	InputDigest string
	Recipients  []batchRecipient
	Skipped     int
	Revision    string
}
type notificationResult struct {
	ID    string `json:"account_id"`
	Name  string `json:"username"`
	Key   string `json:"business_key,omitempty"`
	Mail  string `json:"mail"`
	Stamp int64  `json:"mail_stamp,omitempty"`
}

func activeForMail(value string) bool {
	switch expirationFor("", value, time.Now()).Status {
	case "unlimited", "scheduled":
		return true
	}
	return false
}
func containsGroup(a nasAccount, groups []string) bool {
	return slices.ContainsFunc(groups, func(g string) bool { return slices.Contains(a.Groups, g) })
}

// Departments arrive from OA as employee IDs. DSM group membership is resolved
// locally and the actual mailbox is re-checked immediately before each delivery.
func (s *Server) broadcastRoster(ctx context.Context, session *nas.AdminSession, cfg *config.AccountManagement, owner string, in broadcastInput) (batchRoster, error) {
	var out batchRoster
	idx, e := s.identityIndex()
	if e != nil {
		return out, e
	}
	recipients := map[string]bool{}
	for _, id := range in.IDs {
		if idx[id] == "" {
			return out, store.ErrNotFound
		}
		recipients[idx[id]] = true
	}
	for _, group := range in.Groups {
		var page struct {
			Users []struct{ Name string }
			Total int
		}
		if err := session.Call(ctx, "SYNO.Core.Group.Member", "list", map[string]any{"group": group, "type": "local", "members": true, "limit": maxRecipients + 1, "offset": 0}, &page); err != nil {
			return out, err
		}
		if page.Users == nil || page.Total > len(page.Users) || len(page.Users) > maxRecipients {
			return out, store.ErrQueueFull
		}
		for _, u := range page.Users {
			if !recipients[u.Name] {
				recipients[u.Name] = false
			}
		}
	}
	if len(recipients) > maxRecipients {
		return out, store.ErrQueueFull
	}
	admins, e := s.dsmAdministratorSet(ctx, session)
	if e != nil {
		return out, e
	}
	for name, explicit := range recipients {
		a, err := s.accountIdentity(cfg, name)
		if err != nil || admins[strings.ToLower(name)] || (!explicit && !containsGroup(a, in.Groups)) {
			out.Skipped++
			continue
		}
		var res struct {
			Users []struct{ Name, Expired, Email string }
		}
		if err := session.Call(ctx, "SYNO.Core.User", "get", map[string]any{"name": a.Name, "type": "local", "additional": []string{"email", "expired"}}, &res); err != nil {
			return out, err
		}
		if len(res.Users) != 1 || res.Users[0].Name != name || !nas.WelcomeRecipient(res.Users[0].Email) || !activeForMail(res.Users[0].Expired) {
			out.Skipped++
			continue
		}
		out.Recipients = append(out.Recipients, batchRecipient{a.ID, a.Name, config.KeyHash(res.Users[0].Email), explicit})
	}
	slices.SortFunc(out.Recipients, func(a, b batchRecipient) int { return strings.Compare(a.ID, b.ID) })
	fields, _ := json.Marshal([]any{owner, in.IDs, in.Groups, in.Notice.digest(), out.Recipients, out.Skipped})
	out.Revision = config.KeyHash(string(fields))
	return out, nil
}

func (s *Server) broadcastOne(ctx context.Context, session *nas.AdminSession, cfg *config.AccountManagement, auth requestAuth, in broadcastInput, r batchRecipient, key string) notificationResult {
	owner := auth.principal.ID
	v := notificationResult{ID: r.ID, Name: r.Name, Mail: "skipped", Key: config.KeyHash(key + "\x00" + r.ID)}
	unlock, e := s.accountLocks.acquire(ctx, strings.ToLower(r.Name))
	if e != nil {
		v.Mail = "not_sent"
		return v
	}
	defer unlock()
	k := changeKey(owner, v.Key)
	fingerprint := config.KeyHash(in.Revision + "\x00" + r.ID)
	record, _, e := s.readAccountOpening(ctx, k)
	if e == nil {
		if record.RequestHash != fingerprint {
			v.Mail = "conflict"
			return v
		}
		old := record.view()
		v.Mail = old.Mail
		v.Stamp = old.MailStamp
		return v
	}
	if !errors.Is(e, store.ErrNotFound) {
		v.Mail = "not_sent"
		return v
	}
	a, err := s.accountIdentity(cfg, r.Name)
	if err != nil || a.ID != r.ID || !r.Explicit && !containsGroup(a, in.Groups) {
		return v
	}
	address, err := s.accountMailbox(ctx, session, cfg, a, "", false)
	if err != nil || config.KeyHash(address) != r.MailboxHash {
		return v
	}
	if ctx.Err() != nil {
		v.Mail = "not_sent"
		return v
	}
	c := &changeNotice{key: k, notice: in.Notice, record: accountOpeningRecord{accountOpening: accountOpening{ID: store.ID(), Username: r.Name, State: "completed", Account: &a, At: time.Now().UnixMilli()}, Actor: owner, Operation: "notice", RequestHash: fingerprint, NoticeDigest: in.Notice.digest(), MailRecipient: address}}
	if err := s.transmitChange(ctx, c); err != nil {
		v.Mail = "needs_verification"
		return v
	}
	final := c.record.view()
	v.Mail = final.Mail
	v.Stamp = final.MailStamp
	return v
}

func (s *Server) oaBroadcast(w http.ResponseWriter, r *http.Request) {
	auth, cfg, ok := s.accountAccess(w, r, "batch_notify")
	if !ok {
		return
	}
	if !auth.usesApplicationKey() || !s.hasAccountOperation(auth, cfg, "mail_send") || !s.hasAccountOperation(auth, cfg, "read") {
		fail(w, r, "permission_denied")
		return
	}
	var in broadcastInput
	if !decode(w, r, &in) {
		return
	}
	preview := strings.HasSuffix(r.URL.Path, "/preview")
	if len(in.IDs) > maxRecipients || len(in.Groups) > 16 || len(in.IDs)+len(in.Groups) == 0 || in.Notice == nil || in.Notice.Send == nil || !*in.Notice.Send || in.Offset < 0 || in.Offset >= maxRecipients ||
		preview && (in.Confirm || in.Offset != 0 || in.Revision != "") || !preview && (!in.Confirm || !validVideoToken(in.Revision, 64) || accountKey(r) == "") {
		fail(w, r, "invalid_request")
		return
	}
	if code := s.validateNotice(in.Notice, false, "", ""); code != "" {
		fail(w, r, code)
		return
	}
	slices.Sort(in.Groups)
	in.Groups = slices.Compact(in.Groups)
	slices.Sort(in.IDs)
	in.IDs = slices.Compact(in.IDs)
	ctx, cancel := context.WithTimeout(r.Context(), 70*time.Second)
	defer cancel()
	sess, e := s.accountAdmin.Login(ctx)
	if e != nil {
		accountFailure(w, r, e)
		return
	}
	defer sess.Close()
	if len(in.Groups) > 0 {
		allowed, err := s.resolveManagedGroups(ctx, sess, cfg)
		if err != nil {
			accountFailure(w, r, err)
			return
		}
		for _, g := range in.Groups {
			if !slices.Contains(allowed, g) {
				fail(w, r, "permission_denied")
				return
			}
		}
	}
	owner := auth.principal.ID
	// Freeze the confirmed selection. A later page only rechecks its own
	// recipients, avoiding a full DSM directory lookup for every five letters.
	key := accountKey(r)
	meta := "oa_broadcast/" + config.KeyHash(owner+"\x00"+key)
	input, _ := json.Marshal([]any{owner, in.IDs, in.Groups, in.Notice.digest()})
	digest := config.KeyHash(string(input))
	var roster batchRoster
	if !preview && in.Offset > 0 {
		saved, err := s.store.ReadMetadata(ctx, meta)
		if err != nil {
			fail(w, r, "storage_failure")
			return
		}
		if saved == "" || json.Unmarshal([]byte(saved), &roster) != nil || roster.InputDigest != digest || roster.Revision != in.Revision {
			fail(w, r, "precondition_failed")
			return
		}
	} else {
		roster, e = s.broadcastRoster(ctx, sess, cfg, owner, in)
		roster.InputDigest = digest
	}
	if errors.Is(e, store.ErrQueueFull) || errors.Is(e, store.ErrNotFound) {
		fail(w, r, "invalid_request")
		return
	}
	if e != nil {
		accountFailure(w, r, e)
		return
	}
	count := len(roster.Recipients)
	out := map[string]any{"revision": roster.Revision, "eligible": count, "skipped": roster.Skipped}
	results := []notificationResult{}
	if preview {
		for _, a := range roster.Recipients {
			results = append(results, notificationResult{ID: a.ID, Name: a.Name, Mail: "preview"})
		}
	} else {
		if count == 0 || in.Offset >= count || roster.Revision != in.Revision {
			fail(w, r, "precondition_failed")
			return
		}
		data, _ := json.Marshal(roster)
		created, err := s.store.WriteMetadata(ctx, meta, "", string(data))
		if err != nil {
			fail(w, r, "storage_failure")
			return
		}
		if !created {
			saved, err := s.store.ReadMetadata(ctx, meta)
			if err != nil || saved != string(data) {
				fail(w, r, "idempotency_conflict")
				return
			}
		}
		end := min(count, in.Offset+deliveryPage)
		for i, a := range roster.Recipients[in.Offset:end] {
			if ctx.Err() != nil {
				end = in.Offset + i
				break
			}
			current, ok := s.auth.Load().principals[owner]
			if !ok || !current.Enabled || current.KeySHA256 != auth.principal.KeySHA256 {
				fail(w, r, "permission_denied")
				return
			}
			auth.principal = current
			if !s.hasAccountOperation(auth, cfg, "mail_send") || !s.hasAccountOperation(auth, cfg, "batch_notify") || !s.hasAccountOperation(auth, cfg, "read") {
				fail(w, r, "permission_denied")
				return
			}
			results = append(results, s.broadcastOne(ctx, sess, cfg, auth, in, a, key))
		}
		if end < count {
			out["next_offset"] = end
		}
	}
	out["items"] = results
	send(w, 200, out)
}
