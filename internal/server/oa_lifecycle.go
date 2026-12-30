package server

import (
	"context"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/a01lu01/nas-file-manager-server/internal/config"
	"github.com/a01lu01/nas-file-manager-server/internal/nas"
)

type expirationView struct {
	ID       string `json:"account_id"`
	Status   string `json:"status"`
	Date     string `json:"date"`
	Basis    string `json:"time_basis"`
	Revision string `json:"revision"`
}

// DSM encodes immediate disable, an unlimited account and a calendar date
// in one field. Never turn an already disabled user back on by clearing it.
func expirationFor(id, value string, now time.Time) expirationView {
	v := expirationView{ID: id, Basis: "DSM_local_date", Status: "unavailable"}
	switch value {
	case "now":
		v.Status = "disabled"
	case "normal":
		v.Status = "unlimited"
	default:
		var date time.Time
		for _, layout := range []string{"2006/1/2", "2006-01-02"} {
			if d, err := time.Parse(layout, value); err == nil {
				date = d
				break
			}
		}
		if date.IsZero() {
			return v
		}
		v.Date = date.Format(time.DateOnly)
		v.Status = "scheduled"
		// Without a verified NAS time zone, an effective or ambiguous date
		// is read-only. Moving any such date could re-enable a suspended user.
		if v.Date <= now.UTC().Add(14*time.Hour).Format(time.DateOnly) {
			v.Status = "due_or_elapsed"
		}
	}
	v.Revision = config.KeyHash(id + "\x00" + v.Status + "\x00" + v.Date)
	return v
}

func (s *Server) oaExpiration(w http.ResponseWriter, r *http.Request) {
	auth, cfg, ok := s.accountAccess(w, r, "expiration_read")
	if !ok {
		return
	}
	var in struct {
		ID       string  `json:"account_id"`
		Revision string  `json:"revision"`
		Date     *string `json:"date"`
	}
	write := r.Method == "POST"
	if write {
		if !s.hasAccountOperation(auth, cfg, "expiration_write") {
			fail(w, r, "permission_denied")
			return
		}
		if !decode(w, r, &in) {
			return
		}
		if in.Date == nil || in.ID == "" || in.Revision == "" {
			fail(w, r, "invalid_request")
			return
		}
	}
	name := r.PathValue("name")
	ctx, stop := context.WithTimeout(r.Context(), 25*time.Second)
	defer stop()
	unlock, e := s.accountLocks.acquire(ctx, strings.ToLower(name))
	if e != nil {
		fail(w, r, "timeout")
		return
	}
	defer unlock()
	a, e := s.accountIdentity(cfg, name)
	if e != nil {
		fail(w, r, "not_found")
		return
	}
	login := s.accountAdmin.Login
	if write {
		login = s.accountAdmin.LoginForAccountCreation
	}
	sess, e := login(ctx)
	if e != nil {
		accountFailure(w, r, e)
		return
	}
	defer sess.Close()
	if e = s.ensureNotDSMAdministrator(ctx, sess, a.Name); e != nil {
		accountFailure(w, r, e)
		return
	}
	current, e := dsmAccountState(ctx, sess, a.Name)
	if e != nil {
		accountFailure(w, r, e)
		return
	}
	now := time.Now()
	v := expirationFor(a.ID, current, now)
	if !write {
		send(w, 200, v)
		return
	}
	if a.ID != in.ID || in.Revision != v.Revision || !slices.Contains([]string{"unlimited", "scheduled"}, v.Status) {
		fail(w, r, "precondition_failed")
		return
	}
	target := "normal"
	if *in.Date != "" {
		d, err := time.Parse(time.DateOnly, *in.Date)
		if err != nil || *in.Date > "2038-01-19" || expirationFor(a.ID, *in.Date, now).Status != "scheduled" {
			fail(w, r, "invalid_request")
			return
		}
		target = d.Format("2006/1/2")
	}
	if v.Date == *in.Date {
		send(w, 200, v)
		return
	}
	if _, ok := s.auditPermission(w, r, auth, "expiration", a.ID, v.Status+" "+v.Date+" -> "+target); !ok {
		return
	}
	if e = sess.Call(ctx, "SYNO.Core.User", "set", map[string]any{"name": a.Name, "expired": target}, nil); e != nil {
		s.nas.RevokeIdentity(a.ID)
		fail(w, r, "operation_result_uncertain")
		return
	}
	s.nas.RevokeIdentity(a.ID)
	saved, e := dsmAccountState(ctx, sess, a.Name)
	next := expirationFor(a.ID, saved, now)
	again, err := s.accountIdentity(cfg, name)
	if e != nil || err != nil || again.ID != a.ID || next.Revision != expirationFor(a.ID, target, now).Revision {
		fail(w, r, "operation_result_uncertain")
		return
	}
	send(w, 200, next)
}

type dsmConnection struct{ Who, Time, Descr, LogType string }

func latestSuccessfulLogin(items []dsmConnection, name string) string {
	latest := ""
	for _, item := range items {
		if !strings.EqualFold(item.Who, name) || strings.ContainsAny(item.Who, "[]") || !strings.HasPrefix(item.Descr, "User ["+item.Who+"] from [") {
			continue
		}
		// Match the success event, not a login attempt, logout or username substring.
		text := strings.TrimSuffix(strings.TrimSpace(item.Descr), ".")
		if !strings.HasSuffix(text, " logged in successfully") && !strings.HasSuffix(text, " signed in successfully") {
			continue
		}
		if d, e := time.Parse("2006/01/02 15:04:05", item.Time); e == nil && d.Format(time.DateTime) > latest {
			latest = d.Format(time.DateTime)
		}
	}
	return latest
}

func (s *Server) oaLastLogin(w http.ResponseWriter, r *http.Request) {
	_, cfg, ok := s.accountAccess(w, r, "login_read")
	if !ok {
		return
	}
	a, e := s.accountIdentity(cfg, r.PathValue("name"))
	if e != nil {
		fail(w, r, "not_found")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 12*time.Second)
	defer cancel()
	sess, e := s.accountAdmin.Login(ctx)
	if e != nil {
		accountFailure(w, r, e)
		return
	}
	defer sess.Close()
	if e = s.ensureNotDSMAdministrator(ctx, sess, a.Name); e != nil {
		accountFailure(w, r, e)
		return
	}
	view := map[string]any{"account_id": a.ID, "source": "DSM_connection_log", "time_basis": "DSM_local_time", "status": "unavailable"}
	var log struct{ Items []dsmConnection }
	// A retained window cannot prove that a user never signed in.
	if sess.Call(ctx, "SYNO.Core.SyslogClient.Log", "list", map[string]any{"target": "LOCAL", "logtype": "connection", "keyword": a.Name, "start": 0, "limit": 100, "sort": "time", "dir": "DESC"}, &log) == nil && log.Items != nil {
		view["status"] = "no_verified_event"
		if last := latestSuccessfulLogin(log.Items, a.Name); last != "" {
			view["status"] = "available"
			view["last_login_local"] = last
		}
	}
	if at, ch, err := s.store.LastLogin(ctx, a.ID); err == nil && at > 0 {
		view["nfm_login_ms"] = at
		view["nfm_channel"] = ch
	}
	send(w, 200, view)
}

type managedGroupInfo struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	GID         int64  `json:"gid"`
	Revision    string `json:"revision"`
}

func readManagedGroup(ctx context.Context, session *nas.AdminSession, name string) (managedGroupInfo, error) {
	var result struct{ Groups []managedGroupInfo }
	var checks struct {
		Groups []struct {
			Name  string
			Admin *bool `json:"is_admin"`
		}
	}
	if err := session.Call(ctx, "SYNO.Core.Group", "get", map[string]any{"name": name}, &result); err != nil {
		return managedGroupInfo{}, err
	}
	if len(result.Groups) != 1 || result.Groups[0].Name != name || result.Groups[0].GID <= 0 {
		return managedGroupInfo{}, nas.ErrUnavailable
	}
	if err := session.Call(ctx, "SYNO.Core.Group", "admin_check", map[string]any{"name": name}, &checks); err != nil {
		return managedGroupInfo{}, err
	}
	if len(checks.Groups) != 1 || checks.Groups[0].Name != name || checks.Groups[0].Admin == nil || *checks.Groups[0].Admin {
		return managedGroupInfo{}, nas.ErrUnauthorized
	}
	g := result.Groups[0]
	g.Revision = config.KeyHash(name + "\x00" + g.Description + "\x00" + strconv.FormatInt(g.GID, 10))
	return g, nil
}

func (s *Server) oaGroup(w http.ResponseWriter, r *http.Request) {
	auth, cfg, ok := s.accountAccess(w, r, "group_manage")
	if !ok {
		return
	}
	name := r.PathValue("name")
	create := name == ""
	write := r.Method == "POST"
	var in struct {
		Name        string  `json:"name,omitempty"`
		Description *string `json:"description"`
		Revision    string  `json:"revision,omitempty"`
	}
	if write {
		if !decode(w, r, &in) {
			return
		}
		if in.Description == nil || len(*in.Description) > 256 || containsControl(*in.Description) || create && in.Revision != "" || !create && (in.Revision == "" || in.Name != "") {
			fail(w, r, "invalid_request")
			return
		}
		if create {
			name = in.Name
		}
	}
	// Renaming a group could invalidate name-based mount or administration rules.
	// Update metadata only. A static installation must predeclare the new group.
	if !cfg.AllowsGroupName(name) || containsControl(name) || (!cfg.UsesDSMGroups() && !slices.Contains(cfg.Groups, name)) {
		fail(w, r, "permission_denied")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	unlock, e := s.accountLocks.acquire(ctx, "group:"+strings.ToLower(name))
	if e != nil {
		fail(w, r, "timeout")
		return
	}
	defer unlock()
	login := s.accountAdmin.Login
	if write {
		login = s.accountAdmin.LoginForAccountCreation
	}
	session, e := login(ctx)
	if e != nil {
		accountFailure(w, r, e)
		return
	}
	defer session.Close()
	prev := managedGroupInfo{}
	method := "create"
	status := 201
	if !create {
		prev, e = readManagedGroup(ctx, session, name)
		if e != nil {
			accountFailure(w, r, e)
			return
		}
		if !write {
			send(w, 200, prev)
			return
		}
		if in.Revision != prev.Revision {
			fail(w, r, "precondition_failed")
			return
		}
		if *in.Description == prev.Description {
			send(w, 200, prev)
			return
		}
		method = "set"
		status = 200
	} else {
		for _, rule := range s.config.NAS.Rules {
			if slices.ContainsFunc(rule.Groups, func(n string) bool { return strings.EqualFold(n, name) }) {
				fail(w, r, "permission_denied")
				return
			}
		}
	}
	if _, ok := s.auditPermission(w, r, auth, "group_"+method, name, method+" group metadata"); !ok {
		return
	}
	if e = session.Call(ctx, "SYNO.Core.Group", method, map[string]any{"name": name, "description": *in.Description}, nil); e != nil {
		accountFailure(w, r, e)
		return
	}
	saved, e := readManagedGroup(ctx, session, name)
	if e != nil || saved.Description != *in.Description || !create && saved.GID != prev.GID {
		fail(w, r, "operation_result_uncertain")
		return
	}
	send(w, status, saved)
}
