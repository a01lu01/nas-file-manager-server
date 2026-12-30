package server

import (
	"context"
	"github.com/a01lu01/nas-file-manager-server/internal/store"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// The acting application comes from authentication. Operator and business
// ticket are optional claims supplied by that application, never credentials.
func (s *Server) auditPermission(w http.ResponseWriter, r *http.Request, auth requestAuth, op, target, summary string) (*store.OAChange, bool) {
	ref := &store.OAChange{Operation: op, Target: target, Summary: summary}
	if !auth.usesApplicationKey() {
		return ref, true
	}
	for k, v := range map[string]*string{"X-NFM-Actor": &ref.Actor, "X-NFM-Ticket": &ref.Ticket} {
		*v = strings.TrimSpace(r.Header.Get(k))
		if len(*v) > 128 || containsControl(*v) || len(r.Header.Values(k)) > 1 {
			fail(w, r, "invalid_request")
			return nil, false
		}
	}
	trace := callTraceFromRequest(r)
	ref.Request, _ = r.Context().Value(requestIDKey{}).(string)
	if trace == nil || ref.Request == "" || s.store.BeginOAChange(r.Context(), auth.principal.ID, *ref) != nil {
		fail(w, r, "storage_failure")
		return nil, false
	}
	trace.permission = ref
	return ref, true
}
func (s *Server) finishPermission(t *appCallTrace, status int) {
	e := t.permission
	if e == nil {
		return
	}
	if e.Outcome == "" {
		switch {
		case status >= 200 && status < 300:
			e.Outcome = "completed"
		case status >= 500 || status == 0 || t.errorCode == "operation_result_uncertain":
			e.Outcome = "uncertain"
		default:
			e.Outcome = "failed"
		}
	}
	ctx, stop := context.WithTimeout(context.Background(), 2*time.Second)
	defer stop()
	// The durable intent remains uncertain on interrupted writes.
	_ = s.store.EndOAChange(ctx, *e)
}
func (s *Server) oaHistory(w http.ResponseWriter, r *http.Request) {
	auth, _, ok := s.accountAccess(w, r, "history_read")
	if !ok {
		return
	}
	if !auth.usesApplicationKey() {
		fail(w, r, "permission_denied")
		return
	}
	q := r.URL.Query()
	f := store.OAHistoryFilter{Actor: q.Get("actor"), Ticket: q.Get("ticket"), Target: q.Get("target")}
	for _, name := range []string{"actor", "ticket", "target"} {
		if len(q.Get(name)) > 256 || containsControl(q.Get(name)) {
			fail(w, r, "invalid_request")
			return
		}
	}
	for k, v := range map[string]*int64{"from_ms": &f.From, "until_ms": &f.Until, "before": &f.Before} {
		if q.Has(k) {
			n, err := strconv.ParseInt(q.Get(k), 10, 64)
			if err != nil || n < 0 {
				fail(w, r, "invalid_request")
				return
			}
			*v = n
		}
	}
	if f.Until > 0 && f.From > f.Until {
		fail(w, r, "invalid_request")
		return
	}
	items, err := s.store.OAHistory(r.Context(), auth.principal.ID, f)
	if err != nil {
		fail(w, r, "storage_failure")
		return
	}
	var next int64
	if len(items) > 100 {
		items = items[:100]
		next = items[99].Seq
	}
	send(w, 200, map[string]any{"application_id": auth.principal.ID, "scope": "nfm_application_changes", "items": items, "next_before": next})
}
