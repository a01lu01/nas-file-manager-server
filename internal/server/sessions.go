package server

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/a01lu01/nas-file-manager-server/internal/config"
	"github.com/a01lu01/nas-file-manager-server/internal/files"
	"github.com/a01lu01/nas-file-manager-server/internal/nas"
	"github.com/a01lu01/nas-file-manager-server/internal/store"
)

const sessionCookie = "nfm_session"

func (s *Server) sameOrigin(r *http.Request) bool {
	return sameOriginForAddress(r, s.config.PublicURL)
}

func sameOriginForAddress(r *http.Request, address string) bool {
	if site := r.Header.Get("Sec-Fetch-Site"); site != "" && site != "same-origin" && site != "none" {
		return false
	}
	origin := r.Header.Get("Origin")
	if origin == "" {
		return true
	}
	u, err := url.Parse(address)
	return err == nil && origin == u.Scheme+"://"+u.Host
}

func (s *Server) login(w http.ResponseWriter, r *http.Request) {
	if s.nas == nil {
		fail(w, r, "capability_unavailable")
		return
	}
	if !s.sameOrigin(r) || !strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
		fail(w, r, "permission_denied")
		return
	}
	var input struct {
		Username string `json:"username"`
		Password string `json:"password"`
	}
	if !decode(w, r, &input) {
		return
	}
	token, session, err := s.nas.Login(r.Context(), input.Username, input.Password)
	input.Password = ""
	if err != nil {
		code := files.Code(err)
		if errors.Is(err, nas.ErrUnauthorized) {
			code = "unauthorized"
		}
		if errors.Is(err, nas.ErrCapacity) {
			code = "queue_full"
		}
		if errors.Is(err, nas.ErrUnavailable) {
			code = "nas_unavailable"
		}
		fail(w, r, code)
		return
	}
	if !s.settingsUser(session.Name) {
		s.nas.Logout(token)
		fail(w, r, "permission_denied")
		return
	}
	http.SetCookie(w, s.cookie(token, session.Expires))
	s.wakeJobs()
	s.wakeAutomaticVideoReplacements()
	send(w, http.StatusOK, map[string]any{"username": session.Name, "expires_ms": session.Expires.UnixMilli(), "settings": s.settingsUser(session.Name)})
}

func (s *Server) cookie(token string, expiry time.Time) *http.Cookie {
	secure := strings.HasPrefix(s.config.PublicURL, "https://")
	public, _ := url.Parse(s.config.PublicURL)
	path := "/"
	if public != nil && public.Path != "" {
		path = public.Path
	}
	cookie := &http.Cookie{Name: sessionCookie, Value: token, Path: path, HttpOnly: true, Secure: secure, SameSite: http.SameSiteStrictMode, Expires: expiry}
	if token == "" {
		cookie.MaxAge = -1
	}
	return cookie
}

func (s *Server) logout(w http.ResponseWriter, r *http.Request) {
	if !s.sameOrigin(r) || r.Header.Get("X-NFM-Request") != "1" {
		fail(w, r, "permission_denied")
		return
	}
	if cookie, err := r.Cookie(sessionCookie); err == nil && s.nas != nil {
		s.nas.Logout(cookie.Value)
	}
	http.SetCookie(w, s.cookie("", time.Unix(1, 0)))
	send(w, http.StatusOK, map[string]bool{"logged_out": true})
}

func (s *Server) session(w http.ResponseWriter, r *http.Request) {
	auth, ok := s.authenticate(w, r)
	if !ok {
		return
	}
	send(w, http.StatusOK, map[string]any{"username": auth.name, "principal_id": auth.principal.ID, "nas_user": auth.token != "", "settings": s.settingsAllowed(auth)})
}

func (s *Server) definition(id string) (config.Root, bool) {
	if local := s.roots[id]; local != nil {
		return local.Config, true
	}
	for _, root := range s.config.Roots {
		if root.ID == id {
			return root, true
		}
	}
	return config.Root{}, false
}

func (s *Server) owner(id string) (config.Principal, bool) {
	if s.nas != nil && strings.HasPrefix(id, "nas-") {
		return s.nas.Principal(id)
	}
	principal, ok := s.auth.Load().principals[id]
	return principal, ok && principal.Enabled
}

func (s *Server) openRoot(ctx context.Context, principal config.Principal, id string) (*files.Root, func(), error) {
	definition, ok := s.definition(id)
	if !ok {
		return nil, nil, errors.New("permission_denied")
	}
	if definition.Backend == "nas_smb" {
		if s.nas == nil || !strings.HasPrefix(principal.ID, "nas-") {
			return nil, nil, nas.ErrUnauthorized
		}
		return s.nas.OpenRoot(ctx, principal.ID, definition)
	}
	root := s.roots[id]
	if root == nil || strings.HasPrefix(principal.ID, "nas-") {
		return nil, nil, nas.ErrUnauthorized
	}
	return root, func() {}, nil
}

func (s *Server) claimJob() (store.Job, error) {
	if s.nas == nil {
		return s.store.Claim(s.jobContext)
	}
	return s.store.ClaimWithNASOwners(s.jobContext, s.nas.Owners())
}
