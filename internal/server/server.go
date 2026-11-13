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
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/a01lu01/nas-file-manager-server/internal/config"
	"github.com/a01lu01/nas-file-manager-server/internal/files"
	"github.com/a01lu01/nas-file-manager-server/internal/store"
)

const Version = "0.1.0-dev"

var BuildRevision = "development"

type credentials struct{ principals map[string]config.Principal }
type requestAuth struct {
	principal config.Principal
	hash      [32]byte
}

type Server struct {
	config      config.Config
	configPath  string
	roots       map[string]*files.Root
	store       *store.Store
	auth        atomic.Pointer[credentials]
	mux         *http.ServeMux
	jobContext  context.Context
	stopJobs    context.CancelFunc
	jobWorkers  sync.WaitGroup
	jobWake     chan struct{}
	activeMutex sync.Mutex
	activeJobs  map[string]context.CancelFunc
	rootSlots   map[string]chan struct{}
	uploadLocks lockSet
}

func New(c config.Config, configPath string) (*Server, error) {
	if err := c.Validate(); err != nil {
		return nil, err
	}
	c = c.Snapshot()
	s := &Server{config: c, configPath: configPath, roots: map[string]*files.Root{}, mux: http.NewServeMux()}
	for _, root := range c.Roots {
		r, err := files.Open(root)
		if err != nil {
			s.Close()
			return nil, errors.New("root_unavailable")
		}
		s.roots[root.ID] = r
	}
	db, err := store.Open(c.DataDirectory)
	if err != nil {
		s.Close()
		return nil, errors.New("database_unavailable")
	}
	s.store = db
	s.setCredentials(c.Principals)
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
	s.mux.HandleFunc("GET /api/v1/uploads/{id}", s.getUpload)
	s.mux.HandleFunc("PUT /api/v1/uploads/{id}/content", s.writeUpload)
	s.mux.HandleFunc("POST /api/v1/uploads/{id}/complete", s.completeUpload)
	s.mux.HandleFunc("POST /api/v1/uploads/{id}/cancel", s.cancelUpload)
	s.mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) { fail(w, r, "not_found") })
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
	if s.stopJobs != nil {
		s.stopJobs()
		s.jobWorkers.Wait()
	}
	for _, root := range s.roots {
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
	s.mux.ServeHTTP(w, r)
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
	case "conflict", "source_changed", "idempotency_conflict", "restart_required", "active_transfer", "offset_mismatch", "upload_incomplete", "upload_result_uncertain":
		status = http.StatusConflict
	case "unsupported_file_type", "capability_unavailable":
		status = http.StatusUnprocessableEntity
	case "precondition_failed":
		status = http.StatusPreconditionFailed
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
	if !strings.HasPrefix(value, "Bearer ") || len(value) > 256 {
		fail(w, r, "unauthorized")
		return requestAuth{}, false
	}
	token := strings.TrimPrefix(value, "Bearer ")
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
	return requestAuth{principal: principal, hash: actual}, true
}

func (s *Server) active(auth requestAuth, rootID, permission string) bool {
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

func (s *Server) authorizedRoot(w http.ResponseWriter, r *http.Request, permission string) (*files.Root, requestAuth, bool) {
	auth, ok := s.authenticate(w, r)
	if !ok {
		return nil, requestAuth{}, false
	}
	id := r.URL.Query().Get("root")
	root := s.roots[id]
	if auth.principal.Kind == "worker" || root == nil || !permitted(auth.principal, id, permission) {
		fail(w, r, "permission_denied")
		return nil, requestAuth{}, false
	}
	return root, auth, true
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
			root := s.roots[grant.RootID]
			if root == nil {
				continue
			}
			if permitted(auth.principal, grant.RootID, "list") {
				capabilities = append(capabilities, "files.list")
			}
			if permitted(auth.principal, grant.RootID, "read") {
				capabilities = append(capabilities, "files.stat", "files.range")
			}
			if root.Config.ReadOnly {
				continue
			}
			if permitted(auth.principal, grant.RootID, "upload") {
				capabilities = append(capabilities, "uploads.http")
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
		"identity_model": "explicit_service_delegation", "nas_user_authentication": false,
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
				roots = append(roots, map[string]any{"id": root.ID, "label": root.Label, "backend": root.Backend,
					"read_only": root.ReadOnly, "permissions": grant.Permissions, "revision": s.roots[root.ID].Revision})
			}
		}
	}
	send(w, http.StatusOK, map[string]any{"roots": roots})
}

func (s *Server) listFiles(w http.ResponseWriter, r *http.Request) {
	root, _, ok := s.authorizedRoot(w, r, "list")
	if !ok {
		return
	}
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
	ctx, cancel := files.Deadline(r.Context())
	defer cancel()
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
	root, _, ok := s.authorizedRoot(w, r, "read")
	if !ok {
		return
	}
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
	root, auth, ok := s.authorizedRoot(w, r, "read")
	if !ok {
		return
	}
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
