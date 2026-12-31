package main

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"io"
	"io/fs"
	"net"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"
)

type mediaConsole struct {
	work     *workArea
	home     string
	assets   fs.FS
	encoders []string
	samples  *sampler
	// Local access uses a private Unix socket behind an authenticated SSH
	// forward. HTTPS uses either the service owner's PAM login or a dedicated key.
	linux    *consoleLinuxLogin
	origin   string
	secret   [32]byte
	mu       sync.Mutex
	sessions map[[32]byte]time.Time
	updates  sync.Mutex
}

func newConsole(w *workArea, home string, assets fs.FS) *mediaConsole {
	normalized := ""
	if home != "" {
		normalized = strings.TrimRight(home, "/") + "/"
	}
	return &mediaConsole{work: w, samples: &w.samples, home: normalized, assets: assets, sessions: make(map[[32]byte]time.Time)}
}

func (c *mediaConsole) homeURL() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.home
}

func (c *mediaConsole) setHome(home string) {
	c.mu.Lock()
	if home == "" {
		c.home = ""
	} else {
		c.home = strings.TrimRight(home, "/") + "/"
	}
	c.mu.Unlock()
}

func (c *mediaConsole) effectivePairing() (bool, string, string) {
	paired, source, serverURL := c.work.pairingState()
	if source == "" {
		if home := c.homeURL(); home != "" {
			return true, "env", strings.TrimRight(home, "/")
		}
		return false, "none", ""
	}
	return paired, source, serverURL
}
func respond(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
func deny(w http.ResponseWriter, status int, code string) {
	respond(w, status, map[string]string{"error": code})
}
func (c *mediaConsole) trustedOrigin(r *http.Request) bool {
	host := r.Host
	origin := c.origin
	if origin == "" {
		hostname, _, err := net.SplitHostPort(host)
		if err != nil || (hostname != "localhost" && hostname != "127.0.0.1" && hostname != "::1") {
			return false
		}
		origin = "http://" + host
	} else if r.TLS == nil || origin != "https://"+host {
		return false
	}
	if r.Method != "GET" && r.Method != "HEAD" && r.Header.Get("Origin") != origin {
		return false
	}
	if header := r.Header.Get("Origin"); header != "" && header != origin {
		return false
	}
	return true
}
func (c *mediaConsole) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	h := w.Header()
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Content-Security-Policy", "default-src 'none'; script-src 'self'; style-src 'self'; img-src 'self'; connect-src 'self'; base-uri 'none'; frame-ancestors 'none'; form-action 'none'")
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("Cache-Control", "no-store")
	if !c.trustedOrigin(r) {
		deny(w, 403, "forbidden")
		return
	}
	if !strings.HasPrefix(r.URL.Path, "/api/") {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			deny(w, 405, "invalid")
			return
		}
		if r.URL.Path != "/" && r.URL.Path != "/icon.png" && (!strings.HasPrefix(r.URL.Path, "/assets/") || !fs.ValidPath(strings.TrimPrefix(r.URL.Path, "/")) || strings.HasSuffix(r.URL.Path, "/")) {
			http.NotFound(w, r)
			return
		}
		http.FileServerFS(c.assets).ServeHTTP(w, r)
		return
	}
	if r.Header.Get("X-NFM-Console") != "1" || (r.Header.Get("Sec-Fetch-Site") != "" && r.Header.Get("Sec-Fetch-Site") != "same-origin") {
		deny(w, 403, "forbidden")
		return
	}
	route := r.Method + " " + r.URL.Path
	if route == "GET /api/info" {
		paired, source, serverURL := c.effectivePairing()
		respond(w, 200, map[string]any{
			"version":       version,
			"build":         buildNumber,
			"ssh":           c.origin == "",
			"linux":         c.linux != nil,
			"paired":        paired,
			"pairingSource": source,
			"serverURL":     serverURL,
		})
		return
	}
	auth, bearer := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if !bearer {
		auth = ""
	}
	token := sha256.Sum256([]byte(auth))
	if route == "POST /api/session" {
		if c.linux != nil {
			if !c.linux.authenticate(w, r) {
				return
			}
		} else if c.origin != "" && (len(auth) < 32 || subtle.ConstantTimeCompare(c.secret[:], token[:]) != 1) {
			deny(w, 401, "invalid_key")
			return
		}
		c.login(w)
		return
	}
	if !hexToken(auth, 64) || !c.session(token, route == "DELETE /api/session") {
		deny(w, 401, "session_expired")
		return
	}
	switch route {
	case "DELETE /api/session":
		w.WriteHeader(204)
	case "GET /api/settings", "POST /api/settings", "POST /api/settings/checks", "POST /api/settings/cache":
		c.settingsAPI(w, r)
	case "POST /api/updates/install":
		c.work.installAPI(w, r, false)
	case "POST /api/updates/check":
		if !c.updates.TryLock() {
			deny(w, 409, "update_busy")
			return
		}
		defer c.updates.Unlock()
		info, err := runUpdate(r.Context(), nil)
		if err != nil {
			deny(w, 502, codeOf(err))
			return
		}
		respond(w, 200, info)
	case "POST /api/history":
		c.work.currentArea().board.editHistory(w, r)
	case "GET /api/overview":
		c.overview(w, r)
	case "POST /api/pair":
		c.pair(w, r)
	case "POST /api/intake":
		c.setIntake(w, r)
	case "GET /api/profiles":
		c.profiles(w)
	case "POST /api/profiles":
		c.save(w, r)
	default:
		deny(w, 404, "not_found")
	}
}
func (c *mediaConsole) login(w http.ResponseWriter) {
	now := time.Now()
	var raw [32]byte
	if _, err := rand.Read(raw[:]); err != nil {
		deny(w, 503, "unavailable")
		return
	}
	value := hex.EncodeToString(raw[:])
	c.mu.Lock()
	for digest, until := range c.sessions {
		if !now.Before(until) {
			delete(c.sessions, digest)
		}
	}
	if len(c.sessions) >= 32 {
		c.mu.Unlock()
		deny(w, 429, "sessions_full")
		return
	}
	c.sessions[sha256.Sum256([]byte(value))] = now.Add(8 * time.Hour)
	c.mu.Unlock()
	respond(w, 200, map[string]string{"token": value})
}
func (c *mediaConsole) session(key [32]byte, revoke bool) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	ok := time.Now().Before(c.sessions[key])
	if !ok || revoke {
		delete(c.sessions, key)
	}
	return ok
}
func (c *mediaConsole) setIntake(w http.ResponseWriter, r *http.Request) {
	n := c.work.node
	if n == nil {
		deny(w, 503, "intake_storage")
		return
	}
	if r.Header.Get("Content-Type") != "application/json" {
		deny(w, 415, "intake_invalid")
		return
	}
	var request intakeSetting
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 512))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&request) != nil || decoder.Decode(&struct{}{}) != io.EOF || request.Revision == 0 || !validIntake(request.Mode) {
		deny(w, 400, "intake_invalid")
		return
	}
	if _, err := c.work.free(); err != nil {
		deny(w, 503, "intake_storage")
		return
	}
	if err := n.change(request.Mode, request.Revision); err != nil {
		status := 503
		if codeOf(err) == "intake_changed" {
			status = 409
		}
		deny(w, status, codeOf(err))
		return
	}
	respond(w, 200, n.state(time.Now()))
}
func (c *mediaConsole) profiles(w http.ResponseWriter) {
	if n := c.work.node; n.managed() {
		cfg := c.work.currentArea().c
		n.mu.RLock()
		items := []selectedProfile{}
		for _, item := range n.profiles {
			if cfg.codecEnabled(item.Settings.Encoder) {
				items = append(items, item)
			}
		}
		n.mu.RUnlock()
		respond(w, 200, map[string]any{"items": items, "remote": true, "baseCount": 0, "encoders": c.encoders, "maxThreads": c.work.library.cpus, "limit": profileLimit, "broken": false})
		return
	}
	p := c.work.library
	respond(w, 200, map[string]any{"items": p.list(), "baseCount": p.base, "encoders": c.encoders, "maxThreads": p.cpus, "limit": profileLimit, "broken": p.broken})
}
func (c *mediaConsole) save(w http.ResponseWriter, r *http.Request) {
	if c.work.node.managed() {
		deny(w, 409, "profile_managed")
		return
	}
	if r.Header.Get("Content-Type") != "application/json" {
		deny(w, 415, "profile_invalid")
		return
	}
	var edit profileEdit
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
	d.DisallowUnknownFields()
	if d.Decode(&edit) != nil || d.Decode(&struct{}{}) != io.EOF {
		deny(w, 400, "profile_invalid")
		return
	}
	if _, err := c.work.free(); err != nil {
		deny(w, 503, "profile_storage")
		return
	}
	saved, err := c.work.library.save(edit, c.encoders)
	if err != nil {
		code := codeOf(err)
		status := 400
		switch code {
		case "profile_limit", "profile_exists", "profile_stale":
			status = 409
		case "profile_storage":
			status = 503
		}
		deny(w, status, code)
		return
	}
	respond(w, 200, saved)
}

func (c *mediaConsole) pair(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("Content-Type") != "application/json" {
		deny(w, 415, "pair_code_invalid")
		return
	}
	var req pairingRequest
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&req) != nil || decoder.Decode(&struct{}{}) != io.EOF {
		deny(w, 400, "pair_code_invalid")
		return
	}
	result, err := c.work.applyPairing(r.Context(), req)
	if err != nil {
		code := codeOf(err)
		status := 400
		switch code {
		case "pair_managed_by_env", "pair_busy":
			status = 409
		case "unauthorized":
			status = 401
		case "permission_denied", "node_disabled":
			status = 403
		case "network_interrupted", "timeout", "worker_capability_missing":
			status = 502
		case "pair_storage", "intake_storage", "node_identity_storage":
			status = 503
		}
		deny(w, status, code)
		return
	}
	respond(w, 200, result)
}

type consoleView struct {
	Policy *policyView `json:"policy,omitempty"`
	Intake nodeView    `json:"intake"`
	activitySnapshot
	nodeResources
	Home          string        `json:"home"`
	Paired        bool          `json:"paired"`
	PairingSource string        `json:"pairingSource,omitempty"`
	ServerURL     string        `json:"serverURL,omitempty"`
	Nodes         []consoleNode `json:"nodes,omitempty"`
}

// Node IDs are assigned by the hub. Names and old history entries are
// unsuitable identifiers: they can change or refer to retired machines.
type consoleNode struct {
	nodeResources
	ID      string     `json:"id"`
	Node    string     `json:"node"`
	Online  bool       `json:"online"`
	Running []activity `json:"running"`
	Used    int64      `json:"used"`
}

type nodeResources struct {
	EncodeThreads int  `json:"encodeThreads,omitempty"`
	GalleryWait   *int `json:"galleryWait,omitempty"`
	Range         int  `json:"range,omitempty"`
	CacheHours    *int `json:"cacheHours,omitempty"`

	CPUs          string     `json:"cpus,omitempty"`
	Rate          int64      `json:"rate,omitempty"`
	MemoryReserve int64      `json:"memoryReserve,omitempty"`
	Container     bool       `json:"container,omitempty"`
	System        hostSample `json:"system"`
	Capacity      int        `json:"capacity"`
	Quota         int64      `json:"quota"`
	Free          int64      `json:"free"`
	Reserve       int64      `json:"reserve"`
	Tool          string     `json:"tool"`
	Threads       int        `json:"threads"`
	Encoders      []string   `json:"encoders"`
	GPU           string     `json:"gpu,omitempty"`
	GPUCQ         *float64   `json:"gpuCQ,omitempty"`
	HEIF          bool       `json:"heif"`
}

func (c *mediaConsole) overview(w http.ResponseWriter, r *http.Request) {
	limit := 5
	if r.URL.Query().Get("history") == "all" {
		limit = historyLimit
	}
	area := c.work.currentArea()
	cfg := area.c
	paired, source, serverURL := c.effectivePairing()
	view := consoleView{
		Intake: area.node.state(time.Now()), activitySnapshot: area.board.snapshot(limit),
		Home: c.homeURL(), Paired: paired, PairingSource: source, ServerURL: serverURL,
		nodeResources: nodeResources{
			CPUs: cfg.CPUList, Rate: cfg.Rate, MemoryReserve: cfg.MemoryReserve, Container: cfg.Container,
			Capacity: area.capacity(), Quota: cfg.Quota, Reserve: cfg.FreeReserve, Threads: cfg.Threads,
			Tool: cfg.ToolVersion, Encoders: c.encoders, HEIF: cfg.HEIFFmpeg != "", Free: -1,
		},
	}
	if cfg.Shared != nil && cfg.Shared.GPUFFmpeg != "" {
		view.GPU = cfg.Shared.GPUPreset
		view.GPUCQ = cfg.Shared.GPUCQ
	}
	if cfg.local != nil {
		view.EncodeThreads = cfg.effectiveEncodeThreads(0)
		view.Range = cfg.RangeBytes
		view.GalleryWait = &cfg.GalleryWaitSeconds
		view.CacheHours = &cfg.CacheHours
		view.Encoders = area.enabledCodecs(c.encoders)
		if n := area.node; n.managed() {
			n.mu.RLock()
			for _, item := range n.profiles {
				if !cfg.codecEnabled(item.Settings.Encoder) {
					view.Intake.Rejected++
				}
			}
			n.mu.RUnlock()
		}
		view.HEIF = area.heifEnabled() && cfg.local.enables("heif")
	}
	if r.URL.Query().Get("settings") == "1" && c.work.policy != nil {
		policy := c.work.policyView(r.Context())
		view.Policy = &policy
	}
	if r.URL.Query().Get("node") == "1" {
		view.System = c.samples.sample(r.Context())
		if free, err := area.free(); err == nil {
			view.Free = free
		} else {
			view.Warnings = append(view.Warnings, safeReason(err))
		}
		// Preserve the flattened local overview for older clients. Only
		// publish actual nodes, never synthetic entries for historical jobs.
		view.Nodes = []consoleNode{{
			nodeResources: view.nodeResources, ID: "local", Node: view.Node,
			Online: true, Running: view.Running, Used: view.Used,
		}}
	}
	respond(w, 200, view)
}

func nodeLabel() string {
	label := os.Getenv("NFM_MEDIA_NODE")
	if label == "" {
		label, _ = os.Hostname()
	}
	if len(label) == 0 || len(label) > 63 || strings.Trim(label, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789_.-") != "" {
		return "local"
	}
	return label
}

// Stop writing only after the slot loops have finished their last update.
func (w *workArea) startRecorder() func() {
	label := nodeLabel()
	if w.policy != nil {
		label = w.policy.live.c.local.Name
	}
	w.board = loadBoard(w.root, label)
	if w.policy != nil {
		w.policy.live.board = w.board
		w.board.checkpoints = w.policy.live.root
		w.board.protected, _ = w.board.pendingKeys()
		if w.policy.next != nil {
			w.policy.next.board = w.board
		}
	}
	alive, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); w.board.persist(alive) }()
	return func() { cancel(); <-done }
}
