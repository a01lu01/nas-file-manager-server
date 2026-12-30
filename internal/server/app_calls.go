package server

import (
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/a01lu01/nas-file-manager-server/internal/store"
)

const (
	appCallLogCapacity   = 2000
	defaultAppCallsLimit = 50
	maxAppCallsLimit     = 200
)

type appCallRecord struct {
	RequestID       string `json:"request_id"`
	TimestampMS     int64  `json:"timestamp_ms"`
	ApplicationID   string `json:"application_id,omitempty"`
	AuthKind        string `json:"auth_kind,omitempty"`
	Method          string `json:"method"`
	Path            string `json:"path"`
	Operation       string `json:"operation"`
	RootID          string `json:"root_id,omitempty"`
	Stage           string `json:"stage,omitempty"`
	Status          int    `json:"status"`
	Outcome         string `json:"outcome"`
	DurationMS      int64  `json:"duration_ms"`
	ErrorCode       string `json:"error_code,omitempty"`
	ErrorField      string `json:"error_field,omitempty"`
	PermissionCause string `json:"permission_cause,omitempty"`
	Hint            string `json:"hint,omitempty"`
}

type appCallFilter struct {
	ApplicationID string
	RequestID     string
	Operation     string
	Outcome       string
	FromMS        int64
	ThroughMS     int64
	Limit         int
}

type appCallLog struct {
	mu       sync.RWMutex
	capacity int
	records  []appCallRecord
	head     int
	count    int
}

func newAppCallLog(capacity int) *appCallLog {
	if capacity <= 0 {
		capacity = appCallLogCapacity
	}
	return &appCallLog{
		capacity: capacity,
		records:  make([]appCallRecord, capacity),
	}
}

func (l *appCallLog) append(rec appCallRecord) {
	if l == nil {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.records[l.head] = rec
	l.head = (l.head + 1) % l.capacity
	if l.count < l.capacity {
		l.count++
	}
}

func (l *appCallLog) query(filter appCallFilter) []appCallRecord {
	if l == nil {
		return []appCallRecord{}
	}
	limit := filter.Limit
	if limit <= 0 {
		limit = defaultAppCallsLimit
	}
	if limit > maxAppCallsLimit {
		limit = maxAppCallsLimit
	}
	l.mu.RLock()
	defer l.mu.RUnlock()
	out := make([]appCallRecord, 0, min(limit, l.count))
	for i := 0; i < l.count; i++ {
		idx := (l.head - 1 - i + l.capacity) % l.capacity
		rec := l.records[idx]
		if !matchesAppCallFilter(rec, filter) {
			continue
		}
		out = append(out, rec)
		if len(out) >= limit {
			break
		}
	}
	return out
}

func matchesAppCallFilter(rec appCallRecord, filter appCallFilter) bool {
	if filter.ApplicationID != "" && rec.ApplicationID != filter.ApplicationID {
		return false
	}
	if filter.RequestID != "" && !strings.EqualFold(rec.RequestID, filter.RequestID) {
		return false
	}
	if filter.Operation != "" && rec.Operation != filter.Operation {
		return false
	}
	if filter.Outcome != "" && filter.Outcome != "all" && rec.Outcome != filter.Outcome {
		return false
	}
	if filter.FromMS > 0 && rec.TimestampMS < filter.FromMS {
		return false
	}
	if filter.ThroughMS > 0 && rec.TimestampMS > filter.ThroughMS {
		return false
	}
	return true
}

type appCallTraceKey struct{}

type appCallTrace struct {
	permission      *store.OAChange
	mu              sync.Mutex
	applicationID   string
	authKind        string
	operation       string
	rootID          string
	stage           string
	errorCode       string
	errorField      string
	permissionCause string
	hint            string
	shouldRecord    bool
}

func callTraceFromRequest(r *http.Request) *appCallTrace {
	if r == nil {
		return nil
	}
	trace, _ := r.Context().Value(appCallTraceKey{}).(*appCallTrace)
	return trace
}

func setCallAuth(r *http.Request, authKind, applicationID string, record bool) {
	trace := callTraceFromRequest(r)
	if trace == nil {
		return
	}
	trace.mu.Lock()
	defer trace.mu.Unlock()
	if authKind != "" {
		trace.authKind = authKind
	}
	if applicationID != "" {
		trace.applicationID = applicationID
	}
	if record {
		trace.shouldRecord = true
	}
}

func setCallOperation(r *http.Request, operation string) {
	trace := callTraceFromRequest(r)
	if trace == nil || operation == "" {
		return
	}
	trace.mu.Lock()
	defer trace.mu.Unlock()
	trace.operation = operation
}

func setCallRoot(r *http.Request, rootID string) {
	trace := callTraceFromRequest(r)
	if trace == nil || rootID == "" {
		return
	}
	trace.mu.Lock()
	defer trace.mu.Unlock()
	trace.rootID = rootID
}

func setCallStage(r *http.Request, stage string) {
	trace := callTraceFromRequest(r)
	if trace == nil || stage == "" {
		return
	}
	trace.mu.Lock()
	defer trace.mu.Unlock()
	trace.stage = stage
}

func setCallError(r *http.Request, code, field string) {
	trace := callTraceFromRequest(r)
	if trace == nil {
		return
	}
	trace.mu.Lock()
	defer trace.mu.Unlock()
	if code != "" {
		trace.errorCode = code
	}
	if field != "" {
		trace.errorField = field
	}
}

func setCallPermissionDeny(r *http.Request, cause, hint string) {
	trace := callTraceFromRequest(r)
	if trace == nil {
		return
	}
	trace.mu.Lock()
	defer trace.mu.Unlock()
	if cause != "" {
		trace.permissionCause = cause
	}
	if hint != "" {
		trace.hint = hint
	}
}

func (s *Server) recordAppCall(r *http.Request, trace *appCallTrace, requestID string, started time.Time, status int) {
	if s == nil || s.callLog == nil || trace == nil || r == nil {
		return
	}
	if status == 0 {
		status = http.StatusOK
	}
	cleanPath, inferredOp := sanitizeCallPath(r.Method, r.URL.Path)

	trace.mu.Lock()
	shouldRecord := trace.shouldRecord
	authKind := trace.authKind
	applicationID := trace.applicationID
	operation := trace.operation
	rootID := trace.rootID
	stage := trace.stage
	errorCode := trace.errorCode
	errorField := trace.errorField
	permissionCause := trace.permissionCause
	hint := trace.hint
	trace.mu.Unlock()

	if !shouldRecord {
		return
	}
	if operation == "" {
		operation = inferredOp
	}
	outcome := "ok"
	if status >= 400 {
		outcome = "error"
		if status == http.StatusForbidden && errorCode == "permission_denied" && permissionCause == "" {
			permissionCause = "unknown"
			hint = "check_stage_and_acl"
		}
		if status == http.StatusUnauthorized && stage == "" {
			stage = "auth"
		}
	}
	if applicationID == "" && authKind == "anonymous" {
		applicationID = "unknown"
	}

	elapsedMS := time.Since(started).Milliseconds()
	if elapsedMS < 0 {
		elapsedMS = 0
	}

	s.callLog.append(appCallRecord{
		RequestID:       requestID,
		TimestampMS:     started.UnixMilli(),
		ApplicationID:   applicationID,
		AuthKind:        authKind,
		Method:          r.Method,
		Path:            cleanPath,
		Operation:       operation,
		RootID:          rootID,
		Stage:           stage,
		Status:          status,
		Outcome:         outcome,
		DurationMS:      elapsedMS,
		ErrorCode:       errorCode,
		ErrorField:      errorField,
		PermissionCause: permissionCause,
		Hint:            hint,
	})
}

func sanitizeCallPath(method, rawPath string) (string, string) {
	path := rawPath
	if idx := strings.Index(path, "/api/v1/"); idx >= 0 {
		path = path[idx:]
	}
	if path == "/api/v1/nas/status" {
		return path, "nas_status"
	}
	trimmed := strings.TrimPrefix(path, "/api/v1/")
	parts := strings.Split(strings.Trim(trimmed, "/"), "/")
	if len(parts) == 0 || parts[0] == "" {
		return "/api/v1", "app_api"
	}
	resource := parts[0]
	switch resource {
	case "oa":
		if len(parts) >= 2 {
			switch parts[1] {
			case "uploads":
				if len(parts) == 2 {
					return "/api/v1/oa/uploads", "oa_intake"
				}
				if len(parts) == 4 && parts[3] == "cancel" {
					return "/api/v1/oa/uploads/{batch}/cancel", "oa_intake"
				}
				return "/api/v1/oa/uploads/{batch}", "oa_intake"
			case "files":
				if len(parts) == 2 {
					return "/api/v1/oa/files", "oa_reference"
				}
				if len(parts) == 4 && parts[3] == "content" {
					return "/api/v1/oa/files/{file}/content", "oa_reference"
				}
				return "/api/v1/oa/files/{file}", "oa_reference"
			case "attachments":
				const base = "/api/v1/oa/attachments/{attachment}/versions"
				if len(parts) == 6 && (parts[5] == "content" || parts[5] == "restore") {
					return base + "/{number}/" + parts[5], "oa_attachment"
				}
				return base, "oa_attachment"
			}
		}
		return "/api/v1/oa/{id}", "app_api"
	case "transfer-tickets":
		if len(parts) == 2 && parts[1] == "batch" && method == http.MethodPost {
			return "/api/v1/transfer-tickets/batch", "transfer_issue"
		}
		if len(parts) > 1 {
			return "/api/v1/transfer-tickets/{ticket}", "transfer_revoke"
		}
		return "/api/v1/transfer-tickets", "transfer_issue"
	case "direct":
		return "/api/v1/direct/{ticket}", "direct_transfer"
	case "webhook-deliveries":
		return "/api/v1/webhook-deliveries", "webhook_history"
	case "nas":
		switch {
		case len(parts) >= 2 && parts[1] == "temporary-grants":
			if len(parts) == 2 {
				return "/api/v1/nas/temporary-grants", "temporary_grant"
			}
			return "/api/v1/nas/temporary-grants/{grant}", "temporary_grant"
		case len(parts) >= 2 && parts[1] == "notice-batches":
			return "/api/v1/nas/notice-batches", "account_notifications"
		case len(parts) == 3 && parts[1] == "groups":
			return "/api/v1/nas/groups/{name}", "group_manage"
		case len(parts) == 2 && (parts[1] == "account-lookup" || parts[1] == "account-availability" || parts[1] == "mail-records" || parts[1] == "permission-history"):
			return "/api/v1/nas/" + parts[1], "account_query"
		case len(parts) == 5 && parts[1] == "accounts" && parts[4] == "retry-mail":
			return "/api/v1/nas/accounts/{name}/{operation}/retry-mail", "account_notice_retry"
		case len(parts) == 4 && parts[1] == "accounts" && (parts[3] == "profile" || parts[3] == "group" || parts[3] == "state" || parts[3] == "access" || parts[3] == "groups" || parts[3] == "notice" || parts[3] == "expiration" || parts[3] == "last-login"):
			return "/api/v1/nas/accounts/{name}/" + parts[3], "account_" + parts[3]
		case len(parts) == 2 && parts[1] == "accounts" && method == http.MethodPost:
			return "/api/v1/nas/accounts", "account_create"
		case len(parts) == 2 && parts[1] == "account-batches" && method == http.MethodPost:
			return "/api/v1/nas/account-batches", "account_batch_create"
		case len(parts) == 3 && parts[1] == "account-openings" && parts[2] == "retry-mail":
			return "/api/v1/nas/account-openings/retry-mail", "account_notice_retry"
		case len(parts) == 6 && parts[1] == "account-batches" && parts[3] == "items" && parts[5] == "retry-mail":
			return "/api/v1/nas/account-batches/{id}/items/{item}/retry-mail", "account_notice_retry"
		}
		return "/api/v1/nas/{id}", "app_api"
	case "roots":
		return "/api/v1/roots", "roots_list"
	case "capabilities":
		return "/api/v1/capabilities", "capabilities"
	case "files":
		if len(parts) >= 3 && parts[1] == "training" {
			const base = "/api/v1/files/training/{id}"
			if len(parts) == 4 && (parts[3] == "cover" || parts[3] == "play" || parts[3] == "progress" || parts[3] == "records") {
				return base + "/" + parts[3], "training_" + parts[3]
			}
			return base, "training_info"
		}
		if len(parts) == 2 && (parts[1] == "search" || parts[1] == "archive") {
			return "/api/v1/files/" + parts[1], "files_" + parts[1]
		}
		if len(parts) == 2 && parts[1] == "resolve" {
			return "/api/v1/files/resolve", "files_resolve"
		}
		if len(parts) >= 2 && parts[1] == "stat" {
			return "/api/v1/files/stat", "files_stat"
		}
		if len(parts) >= 2 && parts[1] == "content" {
			return "/api/v1/files/content", "files_read"
		}
		return "/api/v1/files", "files_list"
	case "directories":
		return "/api/v1/directories", "directory_create"
	case "uploads":
		switch len(parts) {
		case 1:
			if method == http.MethodPost {
				return "/api/v1/uploads", "upload_register"
			}
			return "/api/v1/uploads", "upload_list"
		case 2:
			if method == http.MethodDelete {
				return "/api/v1/uploads/{id}", "upload_cancel"
			}
			return "/api/v1/uploads/{id}", "upload_status"
		default:
			if parts[2] == "content" {
				return "/api/v1/uploads/{id}/content", "upload_chunk"
			}
			if parts[2] == "complete" {
				return "/api/v1/uploads/{id}/complete", "upload_complete"
			}
			return "/api/v1/uploads/{id}", "upload_other"
		}
	case "jobs":
		if len(parts) >= 2 {
			switch parts[1] {
			case "delete":
				return "/api/v1/jobs/delete", "job_delete"
			case "copy":
				return "/api/v1/jobs/copy", "job_copy"
			case "move":
				return "/api/v1/jobs/move", "job_move"
			default:
				return "/api/v1/jobs/{id}", "job_status"
			}
		}
		return "/api/v1/jobs", "jobs_other"
	case "shares":
		if len(parts) == 1 {
			if method == http.MethodPost {
				return "/api/v1/shares", "share_create"
			}
			return "/api/v1/shares", "share_list"
		}
		if len(parts) == 2 {
			if method == http.MethodDelete {
				return "/api/v1/shares/{id}", "share_delete"
			}
			return "/api/v1/shares/{token}", "share_read"
		}
		return "/api/v1/shares/{token}", "share_read"
	default:
		if len(parts) > 2 {
			return "/api/v1/" + resource + "/{id}", "app_api"
		}
		return "/api/v1/" + strings.Join(parts, "/"), "app_api"
	}
}

func (s *Server) classifyRootDeny(auth requestAuth, rootID, permission string) (string, string) {
	if auth.principal.Kind == "worker" {
		return "application_grant", "check_app_grant"
	}
	definition, exists := s.definition(rootID)
	if !exists {
		if rootID != "" && slices.ContainsFunc(s.applicationMounts, func(m applicationMount) bool {
			return m.id == rootID && !m.available
		}) {
			return "mount_unavailable", "check_mount_sync"
		}
		return "application_grant", "check_app_grant"
	}
	if !permitted(auth.principal, rootID, permission) {
		return "application_grant", "check_app_grant"
	}
	if definition.ReadOnly && isWritePermission(permission) {
		return "read_only_root", "check_read_only_root"
	}
	if !s.active(auth, rootID, permission) {
		return "application_grant", "check_app_grant"
	}
	return "unknown", "check_stage_and_acl"
}

func isWritePermission(permission string) bool {
	switch permission {
	case "upload", "mkdir", "delete", "write", "move", "copy":
		return true
	default:
		return false
	}
}

func shouldRecordAnonymousAPICall(r *http.Request) bool {
	if r == nil || r.Header.Get("Cookie") != "" {
		return false
	}
	p := r.URL.Path
	if idx := strings.Index(p, "/api/v1/"); idx >= 0 {
		p = p[idx:]
	} else {
		return false
	}
	if strings.HasPrefix(p, "/api/v1/admin/") || strings.HasPrefix(p, "/api/v1/auth/") || strings.HasPrefix(p, "/api/v1/media") {
		return false
	}
	return p == "/api/v1/nas/status" ||
		strings.HasPrefix(p, "/api/v1/uploads") ||
		strings.HasPrefix(p, "/api/v1/files") ||
		strings.HasPrefix(p, "/api/v1/directories") ||
		strings.HasPrefix(p, "/api/v1/roots") ||
		strings.HasPrefix(p, "/api/v1/jobs") ||
		strings.HasPrefix(p, "/api/v1/capabilities") ||
		strings.HasPrefix(p, "/api/v1/shares")
}

func (s *Server) listApplicationCalls(w http.ResponseWriter, r *http.Request) {
	if !s.settingsAccess(w, r) {
		return
	}
	q := r.URL.Query()
	filter := appCallFilter{
		ApplicationID: strings.TrimSpace(q.Get("application_id")),
		RequestID:     strings.TrimSpace(q.Get("request_id")),
		Operation:     strings.TrimSpace(q.Get("operation")),
		Outcome:       strings.TrimSpace(q.Get("outcome")),
		Limit:         defaultAppCallsLimit,
	}
	switch filter.Outcome {
	case "", "all", "ok", "error":
	default:
		failField(w, r, "invalid_request", "outcome", "must be all, ok, or error")
		return
	}
	if raw := strings.TrimSpace(q.Get("limit")); raw != "" {
		limit, err := strconv.Atoi(raw)
		if err != nil || limit < 1 || limit > maxAppCallsLimit {
			failField(w, r, "invalid_request", "limit", "must be between 1 and 200")
			return
		}
		filter.Limit = limit
	}
	if raw := strings.TrimSpace(q.Get("from_ms")); raw != "" {
		ms, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || ms < 0 {
			failField(w, r, "invalid_request", "from_ms", "must be a non-negative integer")
			return
		}
		filter.FromMS = ms
	}
	if raw := strings.TrimSpace(q.Get("through_ms")); raw != "" {
		ms, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || ms < 0 {
			failField(w, r, "invalid_request", "through_ms", "must be a non-negative integer")
			return
		}
		filter.ThroughMS = ms
	}
	if filter.FromMS > 0 && filter.ThroughMS > 0 && filter.FromMS > filter.ThroughMS {
		failField(w, r, "invalid_request", "through_ms", "must be greater than or equal to from_ms")
		return
	}

	records := s.callLog.query(filter)
	send(w, http.StatusOK, map[string]any{
		"calls":       records,
		"capacity":    appCallLogCapacity,
		"returned":    len(records),
		"total_count": s.callLog.countSnapshot(),
	})
}

func (l *appCallLog) countSnapshot() int {
	if l == nil {
		return 0
	}
	l.mu.RLock()
	defer l.mu.RUnlock()
	return l.count
}
