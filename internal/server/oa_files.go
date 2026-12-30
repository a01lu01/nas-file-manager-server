package server

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/json"
	"mime"
	"net/http"

	"net/url"
	"path"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/a01lu01/nas-file-manager-server/internal/files"
	"github.com/a01lu01/nas-file-manager-server/internal/store"
)

func (s *Server) oaApplication(w http.ResponseWriter, r *http.Request) (requestAuth, bool) {
	a, ok := s.authenticate(w, r)
	if ok && !a.usesApplicationKey() {
		fail(w, r, "permission_denied")
		return a, false
	}
	return a, ok
}

// Match only known mount prefixes on component boundaries. A display label is
// never used as a host path. Stat via the same confined root as normal reads.
func (s *Server) oaResolve(w http.ResponseWriter, r *http.Request) {
	a, ok := s.oaApplication(w, r)
	if !ok {
		return
	}
	var in struct {
		Path string `json:"path"`
		Root string `json:"root_id,omitempty"`
	}
	if !decode(w, r, &in) {
		return
	}
	if !strings.HasPrefix(in.Path, "/") || in.Path == "/" || path.Clean(in.Path) != in.Path || strings.ContainsAny(in.Path, "\\\x00") {
		fail(w, r, "invalid_path")
		return
	}
	type match struct {
		Root      string `json:"root_id"`
		Path      string `json:"path"`
		Version   string `json:"version"`
		Directory bool   `json:"directory"`
	}
	matches := []match{}
	seen := map[string]bool{}
	bases := s.oaBases(s.managementSettings())
	for _, grant := range a.principal.Grants {
		id := grant.RootID
		if (in.Root != "" && id != in.Root) || !permitted(a.principal, id, "list") || !permitted(a.principal, id, "read") {
			continue
		}
		root := s.roots[id]
		if root == nil {
			continue
		}
		type scope struct{ base, dir string }
		candidates := []scope{}
		if base := bases[id]; base != "" {
			candidates = append(candidates, scope{base, ""})
		}
		for _, m := range s.applicationMounts {
			if m.id == id && m.available {
				if m.verifiedBase != "" {
					candidates = append(candidates, scope{m.verifiedBase, ""})
				}
				candidates = append(candidates, scope{path.Join("/", m.label), ""}, scope{path.Join("/", m.volume, m.label), ""})
				if conf, ok := s.definition(m.aclRoot); ok && conf.SMB != nil {
					candidates = append(candidates, scope{path.Join("/", conf.SMB.Share, conf.SMB.Prefix, m.aclDirectory), ""})
				}
			}
		}
		for _, l := range s.applicationLocations(id) {
			candidates = append(candidates, scope{path.Join("/", l["path"]), l["directory"]}, scope{path.Join("/", l["volume"], l["path"]), l["directory"]})
		}
		for _, c := range candidates {
			if in.Path != c.base && !strings.HasPrefix(in.Path, c.base+"/") {
				continue
			}
			rel := path.Join(c.dir, strings.TrimPrefix(strings.TrimPrefix(in.Path, c.base), "/"))
			if rel == "" {
				rel = "."
			}
			if _, err := files.Path(rel, true); err != nil || seen[id+"\x00"+rel] || rel != "." && !sharePathAllowed(rel) {
				continue
			}
			seen[id+"\x00"+rel] = true
			if info, e := root.Stat(rel); e == nil {
				matches = append(matches, match{id, rel, info.Version, info.Directory})
			}
		}
	}
	if len(matches) == 0 {
		fail(w, r, "not_found")
		return
	}
	if len(matches) > 1 {
		send(w, 409, map[string]any{"error": map[string]string{"code": "ambiguous_path"}, "matches": matches, "request_id": w.Header().Get("X-Request-ID")})
		return
	}
	send(w, 200, matches[0])
}

// Intentionally process-local. Restart drops authorizations but not uploads.
// The default bearer and the opt-in URL secret are never interchangeable.
type transferGrant struct {
	grant                                                         string
	byURL, extended                                               bool
	deadline                                                      int64
	variant                                                       string
	course                                                        string
	owner, root, revision, name, version, purpose, upload, origin string
	key, secret, officeSecret                                     [32]byte
	until                                                         time.Time
}
type transferCache struct {
	sync.Mutex
	entries map[string]transferGrant
}

func (c *transferCache) add(id string, t transferGrant) bool {
	c.Lock()
	defer c.Unlock()
	if c.entries == nil {
		c.entries = map[string]transferGrant{}
	}
	count := 0
	for k, e := range c.entries {
		if !time.Now().Before(e.until) {
			delete(c.entries, k)
		} else if e.owner == t.owner {
			count++
		}
	}
	if count >= 512 || len(c.entries) >= 4096 {
		return false
	}
	c.entries[id] = t
	return true
}
func (c *transferCache) get(id string) (transferGrant, bool) {
	c.Lock()
	defer c.Unlock()
	t, ok := c.entries[id]
	return t, ok && time.Now().Before(t.until)
}
func (s *Server) oaRevoke(w http.ResponseWriter, r *http.Request) {
	a, ok := s.oaApplication(w, r)
	if !ok {
		return
	}
	id := r.PathValue("ticket")
	s.transfers.Lock()
	if t := s.transfers.entries[id]; t.owner == a.principal.ID {
		delete(s.transfers.entries, id)
	}
	s.transfers.Unlock()
	send(w, 200, map[string]bool{"revoked": true})
}
func transferMime(purpose, name string) string {
	ext := strings.ToLower(path.Ext(name))
	switch purpose {
	case "download":
		return "application/octet-stream"
	case "play":
		return map[string]string{".mp4": "video/mp4", ".m4v": "video/mp4", ".mov": "video/quicktime", ".webm": "video/webm", ".mp3": "audio/mpeg", ".m4a": "audio/mp4", ".ogg": "audio/ogg"}[ext]
	case "preview":
		if mime := officeShareType(name); mime != "" {
			return mime
		}
		return map[string]string{".png": "image/png", ".gif": "image/gif", ".jpg": "image/jpeg", ".jpeg": "image/jpeg", ".webp": "image/webp", ".avif": "image/avif", ".pdf": "application/pdf", ".txt": "text/plain; charset=utf-8"}[ext]
	}
	return ""
}
func validTransferOrigin(origin string) bool {
	if origin == "" {
		return true
	}
	u, e := url.Parse(origin)
	return e == nil && u.Scheme == "https" && u.Hostname() != "" && origin == "https://"+u.Host && !strings.Contains(u.Host, "*") && len(origin) <= 512
}

type ticketInput struct {
	Grant    string `json:"grant_id,omitempty"`
	Delivery string `json:"delivery,omitempty"`
	Variant  string `json:"variant,omitempty"`
	Root     string `json:"root_id"`
	Path     string `json:"path"`
	Version  string `json:"version"`
	Upload   string `json:"upload_id"`
	Purpose  string `json:"purpose"`
	TTL      int    `json:"ttl_seconds"`
	Origin   string `json:"origin"`
}

func (s *Server) oaTicketBatch(w http.ResponseWriter, r *http.Request) {
	a, ok := s.oaApplication(w, r)
	if !ok {
		return
	}
	var in struct {
		Items []ticketInput `json:"items"`
	}
	if !decodeLimit(w, r, &in, 256<<10) {
		return
	}
	if len(in.Items) == 0 || len(in.Items) > 100 {
		fail(w, r, "invalid_request")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	items := []json.RawMessage{}
	for _, item := range in.Items {
		out := newIntakeResponse()
		s.oaIssueOne(out, r, a, item)
		items = append(items, json.RawMessage(out.Body.Bytes()))
	}
	send(w, 200, map[string]any{"items": items})
}
func (s *Server) oaTicket(w http.ResponseWriter, r *http.Request) {
	a, ok := s.oaApplication(w, r)
	if !ok {
		return
	}
	var in ticketInput
	if !decode(w, r, &in) {
		return
	}
	s.oaIssueOne(w, r, a, in)
}
func (s *Server) oaIssueOne(w http.ResponseWriter, r *http.Request, a requestAuth, in ticketInput) {
	if in.Delivery != "" && in.Delivery != "header" && in.Delivery != "url" || in.Variant != "" && (in.Purpose != "preview" || !slices.Contains([]string{"thumbnail", "screen", "cover"}, in.Variant)) {
		fail(w, r, "invalid_request")
		return
	}
	if !validTransferOrigin(in.Origin) {
		fail(w, r, "invalid_request")
		return
	}
	t := transferGrant{grant: in.Grant, byURL: in.Delivery == "url", variant: in.Variant, extended: in.Delivery == "url" || in.Variant != "" || in.Purpose == "preview" && officeShareType(in.Path) != "", owner: a.principal.ID, key: a.hash, root: in.Root, purpose: in.Purpose, name: in.Path, origin: in.Origin}
	limit := 600
	if in.Purpose == "upload" {
		if in.Root != "" || in.Path != "" || in.Version != "" || in.Upload == "" {
			fail(w, r, "invalid_request")
			return
		}
		u, e := s.store.GetUpload(r.Context(), in.Upload, t.owner)
		if e != nil {
			fail(w, r, "not_found")
			return
		}
		if !s.active(a, u.RootID, "upload") || s.roots[u.RootID] == nil || s.roots[u.RootID].Revision != u.RootRevision {
			fail(w, r, "permission_denied")
			return
		}
		t.upload, t.name, t.root, t.revision = u.ID, u.Path, u.RootID, u.RootRevision
		limit = 3600
		if u.Policy != nil {
			if u.Policy.RestoredFrom > 0 || !s.intakeAccess(a, u) {
				fail(w, r, "permission_denied")
				return
			}
			if time.Now().UnixMilli() >= intakeExpiry(u) {
				fail(w, r, "session_expired")
				return
			}
			if u.State != "registered" && u.State != "receiving" {
				fail(w, r, "conflict")
				return
			}
			t.extended = true
			t.deadline = intakeExpiry(u)
			if in.Grant != "" && in.Grant != u.Policy.Grant {
				fail(w, r, "permission_denied")
				return
			}
			t.grant = u.Policy.Grant
		} else if t.byURL || in.Grant != "" {
			fail(w, r, "invalid_request")
			return
		}
	} else {
		if in.Upload != "" || !slices.Contains([]string{"download", "play", "preview"}, in.Purpose) {
			fail(w, r, "invalid_request")
			return
		}
		if _, e := files.Path(in.Path, false); e != nil || !sharePathAllowed(in.Path) {
			fail(w, r, "invalid_path")
			return
		}
		root := s.roots[in.Root]
		if root == nil || !s.active(a, in.Root, "read") {
			fail(w, r, "permission_denied")
			return
		}
		info, e := root.Stat(in.Path)
		if e != nil {
			fail(w, r, files.Code(e))
			return
		}
		if in.Purpose == "preview" && officeShareType(in.Path) != "" && info.Size > maxOfficeSharePreview {
			fail(w, r, "too_large")
			return
		}
		if in.Variant == "cover" && !slices.Contains([]string{".mp4", ".mov", ".m4v"}, strings.ToLower(path.Ext(in.Path))) || in.Variant != "" && in.Variant != "cover" && !strings.HasPrefix(intakeMIME(in.Path), "image/") {
			fail(w, r, "unsupported_file_type")
			return
		}
		if info.Directory || transferMime(in.Purpose, in.Path) == "" && in.Variant != "cover" {
			fail(w, r, "unsupported_file_type")
			return
		}
		if in.Version != "" && in.Version != info.Version {
			fail(w, r, "precondition_failed")
			return
		}
		t.version, t.revision = info.Version, root.Revision
	}
	if t.grant != "" {
		until := s.grantDeadline(a, t.grant, t.root, t.name, t.upload != "")
		if until <= 0 {
			fail(w, r, "permission_denied")
			return
		}
		if t.deadline == 0 || t.deadline > until {
			t.deadline = until
		}
		t.extended = true
	}
	if t.extended && !s.active(a, t.root, "oa_direct") {
		fail(w, r, "permission_denied")
		return
	}
	if in.TTL == 0 {
		in.TTL = limit
	}
	if in.TTL < 1 || in.TTL > limit {
		fail(w, r, "invalid_request")
		return
	}
	s.issueTransfer(w, r, t, in.TTL)
}
func (s *Server) issueTransfer(w http.ResponseWriter, r *http.Request, t transferGrant, ttl int) {
	id, token := store.ID(), "nfm-direct."+store.ID()+store.ID()
	if t.byURL {
		token = store.ID() + store.ID()
	}
	t.secret = sha256.Sum256([]byte(token))
	officeToken := ""
	if !t.byURL && t.purpose == "preview" && officeShareType(t.name) != "" {
		officeToken = store.ID() + store.ID()
		t.officeSecret = sha256.Sum256([]byte(officeToken))
	}
	t.until = time.Now().Add(time.Duration(ttl) * time.Second)
	if t.deadline != 0 && t.deadline < t.until.UnixMilli() {
		t.until = time.UnixMilli(t.deadline)
	}
	if !s.transfers.add(id, t) {
		fail(w, r, "queue_full")
		return
	}
	setCallRoot(r, t.root)
	endpoint := "direct/" + id
	out := map[string]any{"id": id, "ticket_id": id, "purpose": t.purpose, "expires_ms": t.until.UnixMilli(), "expires_at": t.until.UTC().Format(time.RFC3339Nano), "version": t.version}
	base := strings.TrimRight(s.config.PublicURL, "/")
	if t.byURL {
		endpoint += "." + token
		out["url"] = base + "/api/v1/" + endpoint
	} else {
		out["token"] = token
	}
	out["endpoint"] = endpoint
	if t.purpose == "preview" && officeShareType(t.name) != "" {
		params := url.Values{"name": {path.Base(t.name)}, "source": {"api/v1/" + endpoint}}
		if !t.byURL {
			params.Set("source", "api/v1/"+endpoint+"."+officeToken)
		}
		out["preview_url"] = base + "/office-preview.html#" + params.Encode()
	}
	w.Header().Set("Cache-Control", "no-store")
	send(w, 201, out)
}

type directUploadContext struct{}

func (s *Server) oaDirect(w http.ResponseWriter, r *http.Request) {
	id, urlSecret, byURL := strings.Cut(r.PathValue("ticket"), ".")
	r.SetPathValue("ticket", id)
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("Cache-Control", "private, no-store")
	t, ok := s.transfers.get(id)
	if !ok {
		fail(w, r, "unauthorized")
		return
	}
	if origin := r.Header.Get("Origin"); origin != "" && t.origin != "" {
		if origin != t.origin && origin != strings.TrimRight(strings.TrimSuffix(s.config.PublicURL, s.shareRoute("/")), "/") {
			fail(w, r, "origin_not_allowed")
			return
		}
		w.Header().Add("Vary", "Origin")
		w.Header().Set("Access-Control-Allow-Origin", t.origin)
		w.Header().Set("Access-Control-Expose-Headers", "ETag, Content-Range, Accept-Ranges, X-Request-ID")
		if r.Method == "OPTIONS" {
			w.Header().Set("Access-Control-Allow-Headers", "Authorization, Content-Type, Range, If-Range, If-Match")
			w.Header().Set("Access-Control-Allow-Methods", "GET, HEAD, PUT, POST")
			w.WriteHeader(204)
			return
		}
	}
	header := r.Header.Get("Authorization")
	secret := strings.TrimPrefix(header, "Bearer ")
	if byURL {
		secret = urlSecret
	}
	digest := sha256.Sum256([]byte(secret))
	matches := t.byURL == byURL && subtle.ConstantTimeCompare(digest[:], t.secret[:]) == 1
	if !t.byURL && byURL && t.officeSecret != [32]byte{} {
		matches = subtle.ConstantTimeCompare(digest[:], t.officeSecret[:]) == 1
	}
	if !matches || byURL && header != "" || !byURL && !strings.HasPrefix(header, "Bearer ") {
		fail(w, r, "unauthorized")
		return
	}
	principal, ok := s.credential(t.owner)
	a := requestAuth{principal: principal, name: t.owner, hash: t.key}
	setCallAuth(r, "application", t.owner, true)
	setCallRoot(r, t.root)
	perm := "read"
	if t.upload != "" {
		perm = "upload"
	}
	root := s.roots[t.root]
	if !ok || !a.usesApplicationKey() || t.extended && !s.active(a, t.root, "oa_direct") || root == nil || root.Revision != t.revision || !s.active(a, t.root, perm) || s.grantDeadline(a, t.grant, t.root, t.name, t.upload != "") < 0 {
		fail(w, r, "permission_denied")
		return
	}
	if t.upload != "" {
		r = r.WithContext(context.WithValue(r.Context(), directUploadContext{}, a))
		r.SetPathValue("id", t.upload)
		if t.extended {
			u, e := s.store.GetUpload(r.Context(), t.upload, t.owner)
			if e != nil || u.Policy == nil || !s.intakeAccess(a, u) {
				fail(w, r, "permission_denied")
				return
			}
			if u.State == "cancelled" || u.State == "expired" || u.State == "failed" || time.Now().UnixMilli() >= intakeExpiry(u) {
				fail(w, r, "session_expired")
				return
			}
			if r.Method == "POST" {
				if u.Policy.Mode != "single" || !strings.HasPrefix(r.Header.Get("Content-Type"), "multipart/form-data") {
					fail(w, r, "permission_denied")
					return
				}
				s.writeUpload(w, r)
				return
			}
		}
		switch r.Method {
		case "GET", "HEAD":
			s.getUpload(w, r)
		case "PUT":
			s.writeUpload(w, r)
		case "POST":
			s.completeUpload(w, r)
		default:
			fail(w, r, "invalid_request")
		}
		return
	}
	if r.Method != "GET" && r.Method != "HEAD" {
		fail(w, r, "permission_denied")
		return
	}
	if t.course != "" {
		s.oaCourseStream(w, r, a, t, id)
		return
	}
	f, info, err := root.OpenRegular(t.name)
	if err != nil {
		fail(w, r, files.Code(err))
		return
	}
	defer f.Close()
	if info.Version != t.version {
		fail(w, r, "precondition_failed")
		return
	}
	if t.variant != "" {
		var content []byte
		typ := "image/jpeg"
		if t.variant == "cover" {
			probe := movieProbe{ctx: r.Context(), src: f, remaining: 4096}
			probe.boxes(0, info.Size, "")
			if len(probe.cover) == 0 {
				fail(w, r, "not_found")
				return
			}
			content = probe.cover
			typ = probe.coverType
		} else {
			if info.Size > 16<<20 {
				fail(w, r, "too_large")
				return
			}
			dim := 320
			if t.variant == "screen" {
				dim = 1600
			}
			content, err = s.coverCache.thumbnail(r.Context(), "oa/"+t.root+"/"+root.Revision+"/"+info.Identity+"/"+t.version+"/"+t.variant, f, dim, int(info.Size))
			if err != nil {
				fail(w, r, "unsupported_file_type")
				return
			}
		}
		if _, ok = s.transfers.get(id); !ok || !s.active(a, t.root, "read") || !s.active(a, t.root, "oa_direct") || s.grantDeadline(a, t.grant, t.root, t.name, false) < 0 || files.Changed(info, f) != nil {
			fail(w, r, "precondition_failed")
			return
		}
		w.Header().Set("Content-Type", typ)
		http.ServeContent(w, r, "", time.UnixMilli(info.ModifiedMS), bytes.NewReader(content))
		return
	}
	mode := "inline"
	if t.purpose == "download" {
		mode = "attachment"
	}
	w.Header().Set("Content-Type", transferMime(t.purpose, t.name))
	w.Header().Set("Content-Disposition", mime.FormatMediaType(mode, map[string]string{"filename": info.Name}))
	w.Header().Set("Content-Security-Policy", "default-src 'none'; sandbox")
	w.Header().Set("ETag", `"`+info.Version+`"`)
	http.ServeContent(w, r, info.Name, time.UnixMilli(info.ModifiedMS), authorizedFile{f, func() bool {
		_, live := s.transfers.get(id)
		return live && r.Context().Err() == nil && s.grantDeadline(a, t.grant, t.root, t.name, false) >= 0 && s.active(a, t.root, "read") && (!t.extended || s.active(a, t.root, "oa_direct"))
	}})
}
