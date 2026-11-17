package server

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"net/url"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/a01lu01/nas-file-manager-server/internal/config"
	"github.com/a01lu01/nas-file-manager-server/internal/files"
	"github.com/a01lu01/nas-file-manager-server/internal/monitor"
	"github.com/a01lu01/nas-file-manager-server/internal/nas"
	"github.com/a01lu01/nas-file-manager-server/internal/store"
	"github.com/a01lu01/nas-file-manager-server/internal/webui"
)

const Version = "0.1.0-dev"

var BuildRevision = "development"

type credentials struct{ principals map[string]config.Principal }
type requestAuth struct {
	principal config.Principal
	hash      [32]byte
	token     string
	name      string
	uid       uint32
	clientID  string
}

type Server struct {
	config         config.Config
	configPath     string
	roots          map[string]*files.Root
	delegates      map[string]*files.Root
	store          *store.Store
	nas            *nas.Manager
	monitor        *monitor.Controller
	auth           atomic.Pointer[credentials]
	mux            *http.ServeMux
	handler        http.Handler
	jobContext     context.Context
	stopJobs       context.CancelFunc
	jobWorkers     sync.WaitGroup
	jobWake        chan struct{}
	activeMutex    sync.Mutex
	activeJobs     map[string]context.CancelFunc
	rootSlots      map[string]chan struct{}
	uploadLocks    lockSet
	inspectionSlot chan struct{}
}

func New(c config.Config, configPath string) (*Server, error) {
	if err := c.Validate(); err != nil {
		return nil, err
	}
	c = c.Snapshot()
	s := &Server{config: c, configPath: configPath, roots: map[string]*files.Root{}, delegates: map[string]*files.Root{}, mux: http.NewServeMux(), inspectionSlot: make(chan struct{}, 1)}
	for _, root := range c.Roots {
		if root.Backend == "nas_smb" {
			continue
		}
		r, err := files.Open(root)
		if err != nil {
			s.Close()
			return nil, errors.New("root_unavailable")
		}
		s.roots[root.ID] = r
	}
	for _, delegation := range c.UploadDelegations {
		root, err := files.Open(config.Root{ID: delegation.RootID, Backend: "delegated_local", Path: delegation.Path})
		if err != nil {
			s.Close()
			return nil, errors.New("upload_delegation_unavailable")
		}
		s.delegates[delegation.RootID] = root
	}
	policy := store.UploadEventPolicy{}
	if c.UploadEvents != nil {
		policy = store.UploadEventPolicy{RootIDs: c.UploadEvents.RootIDs, MaxRecords: c.UploadEvents.MaxRecords, RetentionDays: c.UploadEvents.RetentionDays}
	}
	db, err := store.OpenWithUploadEvents(c.DataDirectory, policy)
	if err != nil {
		s.Close()
		return nil, errors.New("database_unavailable")
	}
	s.store = db
	s.setCredentials(c.Principals)
	if c.NAS != nil {
		s.nas = nas.New(*c.NAS)
	}
	s.monitor, err = monitor.New(c.FileMonitoring, db)
	if err != nil {
		s.Close()
		return nil, errors.New("monitor_unavailable")
	}
	s.mux.HandleFunc("POST /api/v1/session", s.login)
	s.mux.HandleFunc("GET /api/v1/session", s.session)
	s.mux.HandleFunc("POST /api/v1/session/logout", s.logout)
	s.mux.HandleFunc("GET /api/v1/service", s.serviceInfo)
	s.mux.HandleFunc("POST /api/v1/client-sessions", s.createClientSession)
	s.mux.HandleFunc("POST /api/v1/client-sessions/revoke", s.revokeClientSession)
	s.mux.HandleFunc("POST /api/v1/directories", s.createDirectory)
	s.mux.HandleFunc("GET /healthz", s.health)
	s.mux.HandleFunc("GET /readyz", s.ready)
	s.mux.HandleFunc("GET /api/v1/capabilities", s.capabilities)
	s.mux.HandleFunc("GET /api/v1/openapi.json", s.specification)
	s.mux.HandleFunc("GET /api/v1/roots", s.listRoots)
	s.mux.HandleFunc("GET /api/v1/files", s.listFiles)
	s.mux.HandleFunc("GET /api/v1/files/stat", s.statFile)
	s.mux.HandleFunc("GET /api/v1/files/content", s.readFile)
	s.mux.HandleFunc("POST /api/v1/admin/reload", s.reload)
	s.mux.HandleFunc("POST /api/v1/file-deletions", s.submitDeletion)
	s.mux.HandleFunc("POST /api/v1/file-copies", s.submitCopy)
	s.mux.HandleFunc("GET /api/v1/jobs", s.listJobs)
	s.mux.HandleFunc("GET /api/v1/jobs/{id}", s.getJob)
	s.mux.HandleFunc("POST /api/v1/jobs/{id}/cancel", s.cancelJob)
	s.mux.HandleFunc("POST /api/v1/uploads", s.registerUpload)
	s.mux.HandleFunc("GET /api/v1/uploads", s.listUploads)
	s.mux.HandleFunc("GET /api/v1/upload-events", s.listUploadEvents)
	s.mux.HandleFunc("GET /api/v1/file-monitoring", s.monitoringStatus)
	s.mux.HandleFunc("GET /api/v1/file-monitoring/candidates", s.monitoringCandidates)
	s.mux.HandleFunc("POST /api/v1/file-monitoring/resume", s.resumeMonitoring)
	s.mux.HandleFunc("GET /api/v1/file-monitoring/changes", s.monitoringChanges)
	s.mux.HandleFunc("POST /api/v1/file-monitoring/candidates/{id}/inspect", s.inspectCandidate)
	s.mux.HandleFunc("POST /api/v1/videos", s.registerVideo)
	s.mux.HandleFunc("GET /api/v1/videos", s.listVideos)
	s.mux.HandleFunc("GET /api/v1/videos/{id}", s.getVideo)
	s.mux.HandleFunc("POST /api/v1/videos/{id}/verify", s.verifyVideo)
	s.mux.HandleFunc("POST /api/v1/videos/{id}/relocate", s.relocateVideo)
	s.mux.HandleFunc("GET /api/v1/uploads/{id}", s.getUpload)
	s.mux.HandleFunc("PUT /api/v1/uploads/{id}/content", s.writeUpload)
	s.mux.HandleFunc("POST /api/v1/uploads/{id}/complete", s.completeUpload)
	s.mux.HandleFunc("POST /api/v1/uploads/{id}/cancel", s.cancelUpload)
	s.mux.HandleFunc("POST /api/v1/protocol-uploads", s.registerProtocolUpload)
	s.mux.HandleFunc("GET /api/v1/protocol-uploads", s.listProtocolUploads)
	s.mux.HandleFunc("GET /api/v1/protocol-uploads/{id}", s.getProtocolUpload)
	s.mux.HandleFunc("POST /api/v1/protocol-uploads/{id}/complete", s.completeProtocolUpload)
	s.mux.HandleFunc("POST /api/v1/protocol-uploads/{id}/cancel", s.cancelProtocolUpload)
	s.mux.HandleFunc("/api/", func(w http.ResponseWriter, r *http.Request) { fail(w, r, "not_found") })
	s.mux.Handle("/", webui.Handler())
	s.handler = s.mux
	if c.PublicURL != "" {
		public, _ := url.Parse(c.PublicURL)
		base := strings.TrimSuffix(public.Path, "/")
		if base != "" {
			prefixed := http.NewServeMux()
			prefixed.Handle(base+"/", http.StripPrefix(base, s.mux))
			prefixed.HandleFunc("GET /healthz", s.health)
			prefixed.HandleFunc("GET /readyz", s.ready)
			s.handler = prefixed
		}
	}
	s.startJobs()
	return s, nil
}

func (s *Server) setCredentials(principals []config.Principal) {
	state := &credentials{principals: map[string]config.Principal{}}
	for _, principal := range principals {
		state.principals[principal.ID] = principal
	}
	s.auth.Store(state)
}

func (s *Server) Close() error {
	if s.monitor != nil {
		s.monitor.Close()
	}
	if s.stopJobs != nil {
		s.stopJobs()
		s.jobWorkers.Wait()
	}
	if s.nas != nil {
		s.nas.Close()
	}
	for _, root := range s.roots {
		root.Close()
	}
	for _, root := range s.delegates {
		root.Close()
	}
	if s.store != nil {
		return s.store.Close()
	}
	return nil
}

type requestIDKey struct{}

type responseState struct {
	http.ResponseWriter
	started bool
}

func (w *responseState) WriteHeader(status int) {
	w.started = true
	w.ResponseWriter.WriteHeader(status)
}
func (w *responseState) Write(body []byte) (int, error) {
	if !w.started {
		w.WriteHeader(http.StatusOK)
	}
	return w.ResponseWriter.Write(body)
}
func (w *responseState) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	state := &responseState{ResponseWriter: w}
	w = state
	id := store.ID()
	w.Header().Set("X-Request-ID", id)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("Cache-Control", "no-store")
	r = r.WithContext(context.WithValue(r.Context(), requestIDKey{}, id))
	if r.Method == http.MethodPost || r.Method == http.MethodPut || r.Method == http.MethodPatch || r.Method == http.MethodDelete {
		ctx, cancel := files.Deadline(r.Context())
		defer cancel()
		r = r.WithContext(ctx)
		deadline, _ := ctx.Deadline()
		controller := http.NewResponseController(w)
		controller.SetReadDeadline(deadline)
		defer controller.SetReadDeadline(time.Time{})
	}
	defer func() {
		if recover() != nil {
			if state.started {
				panic(http.ErrAbortHandler)
			}
			fail(w, r, "internal_error")
		}
	}()
	s.handler.ServeHTTP(w, r)
}

func send(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(value)
}

func fail(w http.ResponseWriter, r *http.Request, code string) {
	status := http.StatusServiceUnavailable
	switch code {
	case "unauthorized":
		status = http.StatusUnauthorized
	case "permission_denied":
		status = http.StatusForbidden
	case "not_found", "job_record_unavailable":
		status = http.StatusNotFound
	case "invalid_request", "invalid_path", "request_interrupted":
		status = http.StatusBadRequest
	case "conflict", "source_changed", "idempotency_conflict", "restart_required", "active_transfer", "offset_mismatch", "upload_incomplete", "upload_result_uncertain", "candidate_not_ready", "video_mapping_changed", "video_source_mismatch", "video_inspection_required", "video_location_unavailable":
		status = http.StatusConflict
	case "unsupported_file_type", "capability_unavailable", "video_format_required":
		status = http.StatusUnprocessableEntity
	case "precondition_failed":
		status = http.StatusPreconditionFailed
	case "event_cursor_expired":
		status = http.StatusGone
	case "too_large":
		status = http.StatusRequestEntityTooLarge
	case "queue_full":
		status = http.StatusTooManyRequests
	case "timeout":
		status = http.StatusGatewayTimeout
	case "cancelled":
		status = 499
	case "internal_error":
		status = http.StatusInternalServerError
	}
	send(w, status, map[string]any{"error": map[string]string{"code": code}, "request_id": r.Context().Value(requestIDKey{})})
}

func decode(w http.ResponseWriter, r *http.Request, target any) bool {
	r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
	d := json.NewDecoder(r.Body)
	d.DisallowUnknownFields()
	if err := d.Decode(target); err != nil {
		fail(w, r, "invalid_request")
		return false
	}
	if err := d.Decode(new(any)); err != io.EOF {
		fail(w, r, "invalid_request")
		return false
	}
	return true
}

func (s *Server) authenticate(w http.ResponseWriter, r *http.Request) (requestAuth, bool) {
	value := r.Header.Get("Authorization")
	if value == "" && s.nas != nil {
		cookie, err := r.Cookie(sessionCookie)
		if err == nil {
			session, ok := s.nas.Lookup(cookie.Value)
			if ok && session.ClientID == "" {
				if !s.sameOrigin(r) || r.Method != http.MethodGet && r.Method != http.MethodHead && r.Header.Get("X-NFM-Request") != "1" {
					fail(w, r, "permission_denied")
					return requestAuth{}, false
				}
				return requestAuth{principal: session.Principal, token: cookie.Value, name: session.Name, uid: session.UID}, true
			}
		}
	}
	if !strings.HasPrefix(value, "Bearer ") || len(value) > 256 {
		fail(w, r, "unauthorized")
		return requestAuth{}, false
	}
	token := strings.TrimPrefix(value, "Bearer ")
	if strings.HasPrefix(token, "nfm-session.") {
		if s.nas != nil {
			value := strings.TrimPrefix(token, "nfm-session.")
			session, ok := s.nas.Lookup(value)
			if ok && session.ClientID != "" && session.ClientID == r.Header.Get("X-NFM-Client") {
				return requestAuth{principal: session.Principal, token: value, name: session.Name, uid: session.UID, clientID: session.ClientID}, true
			}
		}
		fail(w, r, "unauthorized")
		return requestAuth{}, false
	}
	parts := strings.Split(token, ".")
	if len(parts) != 3 || parts[0] != "nfm" || !config.ValidID(parts[1]) || len(parts[2]) < 32 {
		fail(w, r, "unauthorized")
		return requestAuth{}, false
	}
	principal, ok := s.auth.Load().principals[parts[1]]
	expected, _ := hex.DecodeString(principal.KeySHA256)
	if len(expected) != 32 {
		expected = make([]byte, 32)
	}
	actual := sha256.Sum256([]byte(token))
	match := subtle.ConstantTimeCompare(actual[:], expected)
	if !ok || !principal.Enabled || match != 1 {
		fail(w, r, "unauthorized")
		return requestAuth{}, false
	}
	return requestAuth{principal: principal, hash: actual, name: principal.ID}, true
}

func (s *Server) active(auth requestAuth, rootID, permission string) bool {
	if auth.token != "" {
		session, ok := s.nas.Lookup(auth.token)
		return ok && session.ClientID == auth.clientID && permitted(session.Principal, rootID, permission)
	}
	principal, ok := s.auth.Load().principals[auth.principal.ID]
	if !ok || !principal.Enabled || principal.Kind == "worker" || !permitted(principal, rootID, permission) {
		return false
	}
	expected, _ := hex.DecodeString(principal.KeySHA256)
	return len(expected) == 32 && subtle.ConstantTimeCompare(auth.hash[:], expected) == 1
}

func permitted(principal config.Principal, rootID, permission string) bool {
	if !principal.Enabled {
		return false
	}
	for _, grant := range principal.Grants {
		if grant.RootID == rootID {
			for _, p := range grant.Permissions {
				if p == permission {
					return true
				}
			}
		}
	}
	return false
}

func (s *Server) authorizedRoot(w http.ResponseWriter, r *http.Request, permission string) (*files.Root, requestAuth, func(), bool) {
	auth, ok := s.authenticate(w, r)
	if !ok {
		return nil, requestAuth{}, nil, false
	}
	id := r.URL.Query().Get("root")
	if auth.principal.Kind == "worker" || !permitted(auth.principal, id, permission) {
		fail(w, r, "permission_denied")
		return nil, requestAuth{}, nil, false
	}
	root, release, err := s.openRoot(r.Context(), auth.principal, id)
	if err != nil {
		fail(w, r, files.Code(err))
		return nil, requestAuth{}, nil, false
	}
	return root, auth, release, true
}

func requestPath(w http.ResponseWriter, r *http.Request, allowRoot bool) (string, bool) {
	name, err := files.Path(r.URL.Query().Get("path"), allowRoot)
	if err != nil {
		fail(w, r, "invalid_path")
		return "", false
	}
	return name, true
}

func (s *Server) health(w http.ResponseWriter, r *http.Request) {
	send(w, http.StatusOK, map[string]any{"status": "ok", "version": Version, "api_version": 1, "revision": BuildRevision})
}

func (s *Server) ready(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
	defer cancel()
	if err := s.store.Ping(ctx); err != nil {
		fail(w, r, "storage_failure")
		return
	}
	s.health(w, r)
}

func (s *Server) capabilities(w http.ResponseWriter, r *http.Request) {
	auth, ok := s.authenticate(w, r)
	if !ok {
		return
	}
	capabilities := []string{}
	if auth.principal.Kind != "worker" {
		for _, grant := range auth.principal.Grants {
			root, exists := s.definition(grant.RootID)
			if !exists {
				continue
			}
			if permitted(auth.principal, grant.RootID, "list") {
				capabilities = append(capabilities, "files.list")
			}
			if permitted(auth.principal, grant.RootID, "read") {
				capabilities = append(capabilities, "files.stat", "files.range")
				if _, enabled := s.monitor.Status(grant.RootID); enabled {
					capabilities = append(capabilities, "files.monitoring", "files.header_inspection")
					if permitted(auth.principal, grant.RootID, "list") {
						capabilities = append(capabilities, "files.monitoring_changes", "videos.catalog")
					}
				}
				if s.store.UploadEventsEnabled(grant.RootID) {
					capabilities = append(capabilities, "events.uploads")
				}
			}
			if root.ReadOnly {
				continue
			}
			if permitted(auth.principal, grant.RootID, "upload") {
				capabilities = append(capabilities, "uploads.http")
				if auth.token != "" && s.delegates[grant.RootID] != nil {
					if permitted(auth.principal, grant.RootID, "upload_finalize") {
						capabilities = append(capabilities, "uploads.smb_finalize", "uploads.webdav_finalize")
					}
					if permitted(auth.principal, grant.RootID, "upload_cleanup") {
						capabilities = append(capabilities, "uploads.protocol_cleanup")
					}
				}
			}
			if permitted(auth.principal, grant.RootID, "jobs") {
				if permitted(auth.principal, grant.RootID, "delete") {
					capabilities = append(capabilities, "jobs.delete")
				}
				if permitted(auth.principal, grant.RootID, "copy") {
					capabilities = append(capabilities, "jobs.copy")
				}
			}
		}
	}
	if auth.principal.Kind == "administrator" {
		capabilities = append(capabilities, "credentials.reload")
	}
	slices.Sort(capabilities)
	capabilities = slices.Compact(capabilities)
	send(w, http.StatusOK, map[string]any{"api_version": 1, "version": Version, "instance_id": s.store.InstanceID,
		"identity_model": map[bool]string{true: "nas_user_smb", false: "explicit_service_delegation"}[auth.token != ""], "nas_user_authentication": s.nas != nil,
		"capabilities": capabilities})
}

func (s *Server) listRoots(w http.ResponseWriter, r *http.Request) {
	auth, ok := s.authenticate(w, r)
	if !ok {
		return
	}
	roots := []map[string]any{}
	for _, root := range s.config.Roots {
		for _, grant := range auth.principal.Grants {
			if grant.RootID == root.ID {
				_, monitored := s.monitor.Status(root.ID)
				roots = append(roots, map[string]any{"monitoring": monitored, "id": root.ID, "label": root.Label, "backend": root.Backend,
					"read_only": root.ReadOnly, "permissions": grant.Permissions, "revision": rootRevision(s.roots[root.ID])})
			}
		}
	}
	send(w, http.StatusOK, map[string]any{"roots": roots})
}

func (s *Server) listFiles(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := files.Deadline(r.Context())
	defer cancel()
	r = r.WithContext(ctx)
	root, _, release, ok := s.authorizedRoot(w, r, "list")
	if !ok {
		return
	}
	defer release()
	name, ok := requestPath(w, r, true)
	if !ok {
		return
	}
	limit := 100
	if value := r.URL.Query().Get("limit"); value != "" {
		var err error
		limit, err = strconv.Atoi(value)
		if err != nil || limit < 1 || limit > 200 {
			fail(w, r, "invalid_request")
			return
		}
	}
	items, more, err := root.List(ctx, name, r.URL.Query().Get("after"), limit)
	if err != nil {
		fail(w, r, files.Code(err))
		return
	}
	next := ""
	if more && len(items) > 0 {
		next = items[len(items)-1].Name
	}
	send(w, http.StatusOK, map[string]any{"items": items, "next_after": next, "more": more, "ordering": "filename_codepoint"})
}

func (s *Server) statFile(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := files.Deadline(r.Context())
	defer cancel()
	r = r.WithContext(ctx)
	root, _, release, ok := s.authorizedRoot(w, r, "read")
	if !ok {
		return
	}
	defer release()
	name, ok := requestPath(w, r, true)
	if !ok {
		return
	}
	info, err := root.Stat(name)
	if err != nil {
		fail(w, r, files.Code(err))
		return
	}
	send(w, http.StatusOK, info)
}

type authorizedFile struct {
	io.ReadSeeker
	valid func() bool
}

func (f authorizedFile) Read(p []byte) (int, error) {
	if !f.valid() {
		return 0, context.Canceled
	}
	return f.ReadSeeker.Read(p)
}

func (s *Server) readFile(w http.ResponseWriter, r *http.Request) {
	root, auth, release, ok := s.authorizedRoot(w, r, "read")
	if !ok {
		return
	}
	defer release()
	name, ok := requestPath(w, r, false)
	if !ok {
		return
	}
	f, info, err := root.OpenRegular(name)
	if err != nil {
		fail(w, r, files.Code(err))
		return
	}
	defer f.Close()
	if expected := r.URL.Query().Get("version"); expected != "" && expected != info.Version {
		fail(w, r, "precondition_failed")
		return
	}
	w.Header().Set("ETag", `"`+info.Version+`"`)
	w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": info.Name}))
	http.ServeContent(w, r, info.Name, time.UnixMilli(info.ModifiedMS), authorizedFile{f, func() bool { return r.Context().Err() == nil && s.active(auth, root.Config.ID, "read") }})
}

func (s *Server) reload(w http.ResponseWriter, r *http.Request) {
	auth, ok := s.authenticate(w, r)
	if !ok {
		return
	}
	if auth.principal.Kind != "administrator" {
		fail(w, r, "permission_denied")
		return
	}
	c, err := config.Load(s.configPath)
	if err != nil {
		fail(w, r, "invalid_request")
		return
	}
	current := s.config
	current.Principals = nil
	comparison := c
	comparison.Principals = nil
	if !reflect.DeepEqual(current, comparison) {
		fail(w, r, "restart_required")
		return
	}
	s.setCredentials(c.Principals)
	send(w, http.StatusOK, map[string]any{"reloaded": true})
}

func rootRevision(root *files.Root) string {
	if root == nil {
		return ""
	}
	return root.Revision
}
