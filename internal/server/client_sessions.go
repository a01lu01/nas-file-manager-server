package server

import (
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/a01lu01/nas-file-manager-server/internal/config"
	"github.com/a01lu01/nas-file-manager-server/internal/files"
	"github.com/a01lu01/nas-file-manager-server/internal/nas"
)

func (s *Server) serviceInfo(w http.ResponseWriter, r *http.Request) {
	view := map[string]any{"service": "nfm-server", "api_version": 1, "version": Version,
		"instance_id": s.store.InstanceID, "base_url": s.config.PublicURL, "client_sessions": s.nas != nil,
		"trust_required": "verified_nas_deployment_binding"}
	if s.config.ClientDiscovery != nil {
		view["deployment_binding"] = true
	}
	send(w, http.StatusOK, view)
}

func (s *Server) deploymentBinding(w http.ResponseWriter, r *http.Request) {
	policy := s.config.ClientDiscovery
	if policy == nil {
		fail(w, r, "not_found")
		return
	}
	send(w, http.StatusOK, map[string]any{"binding_version": 1, "service": "nfm-server", "api_version": 1,
		"instance_id": s.store.InstanceID, "base_url": s.config.PublicURL, "nas_endpoints": policy.Endpoints()})
}

func (s *Server) createClientSession(w http.ResponseWriter, r *http.Request) {
	if s.nas == nil {
		fail(w, r, "capability_unavailable")
		return
	}
	if !s.sameOrigin(r) || !strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
		fail(w, r, "permission_denied")
		return
	}
	var input struct {
		InstanceID string `json:"instance_id"`
		ClientID   string `json:"client_id"`
		Username   string `json:"username"`
		Password   string `json:"password"`
	}
	if !decode(w, r, &input) {
		return
	}
	if input.InstanceID != s.store.InstanceID {
		fail(w, r, "precondition_failed")
		return
	}
	if len(input.ClientID) < 8 || !config.ValidID(input.ClientID) {
		fail(w, r, "invalid_request")
		return
	}
	token, session, err := s.nas.LoginClient(r.Context(), input.Username, input.Password, input.ClientID)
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
	_ = s.store.RememberLogin(r.Context(), session.Principal.ID, "nfm_client", time.Now().UnixMilli())
	s.wakeJobs()
	s.wakeAutomaticVideoReplacements()
	send(w, http.StatusOK, map[string]any{"access_token": "nfm-session." + token, "token_type": "Bearer", "instance_id": s.store.InstanceID, "client_id": session.ClientID, "username": session.Name, "expires_ms": session.Expires.UnixMilli()})
}

func (s *Server) revokeClientSession(w http.ResponseWriter, r *http.Request) {
	auth, ok := s.authenticate(w, r)
	if !ok {
		return
	}
	if auth.token == "" || auth.clientID == "" {
		fail(w, r, "permission_denied")
		return
	}
	s.nas.Logout(auth.token)
	send(w, http.StatusOK, map[string]bool{"revoked": true})
}
