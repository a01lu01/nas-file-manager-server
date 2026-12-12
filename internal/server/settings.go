package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"

	"github.com/a01lu01/nas-file-manager-server/internal/config"
	"github.com/a01lu01/nas-file-manager-server/internal/store"
)

func (s *Server) settingsUser(name string) bool {
	policy := s.baseConfig.Administration
	return policy != nil && slices.ContainsFunc(policy.Users, func(user string) bool { return strings.EqualFold(user, name) })
}

func (s *Server) settingsAllowed(auth requestAuth) bool {
	return auth.principal.Kind == "administrator" || auth.token != "" && auth.clientID == "" && s.settingsUser(auth.name)
}

func (s *Server) settingsAccess(w http.ResponseWriter, r *http.Request) bool {
	auth, ok := s.authenticate(w, r)
	if !ok {
		return false
	}
	if !s.settingsAllowed(auth) {
		fail(w, r, "permission_denied")
		return false
	}
	return true
}

func readConfiguredSettings(ctx context.Context, db *store.Store) (config.Settings, string, error) {
	var settings config.Settings
	raw, err := db.ReadSettings(ctx)
	if raw != "" && err == nil {
		err = json.Unmarshal([]byte(raw), &settings)
	}
	return settings, raw, err
}

func (s *Server) getSettings(w http.ResponseWriter, r *http.Request) {
	if !s.settingsAccess(w, r) {
		return
	}
	saved, raw, err := readConfiguredSettings(r.Context(), s.store)
	if err != nil {
		fail(w, r, "storage_failure")
		return
	}
	roots := make([]map[string]string, 0, len(s.baseConfig.Roots))
	for _, root := range s.baseConfig.Roots {
		roots = append(roots, map[string]string{"id": root.ID, "label": root.Label})
	}
	mounts := []map[string]string{}
	if policy := s.baseConfig.Administration; policy != nil {
		for _, mount := range policy.MonitorMounts {
			mounts = append(mounts, map[string]string{"id": mount.ID, "root_id": mount.RootID, "prefix": mount.Prefix})
		}
	}
	media := map[string]string{}
	registration := map[string]config.VideoRegistration{}
	if monitoring := s.baseConfig.FileMonitoring; monitoring != nil {
		for _, entry := range monitoring.Roots {
			if entry.AutomaticMedia != nil {
				media[entry.RootID] = entry.AutomaticMedia.Dispatch
			}
			if entry.VideoRegistration != nil {
				registration[entry.RootID] = *entry.VideoRegistration
			}
		}
	}
	configured := s.baseConfig.Volumes
	if saved.Volumes != nil {
		configured = *saved.Volumes
	}
	watches := s.baseConfig.ManagedWatchDefaults()
	if saved.Watches != nil {
		watches = *saved.Watches
	}
	galleries := s.baseConfig.Galleries
	if saved.Galleries != nil {
		galleries = *saved.Galleries
	}
	reply := map[string]any{
		"galleries": galleries, "registration_defaults": registration,
		"watches":  watches,
		"revision": config.KeyHash(raw), "needs_restart": config.KeyHash(raw) != s.settingsRevision,
		"settings": saved, "volumes": configured, "roots": roots, "monitor_mounts": mounts, "media_defaults": media,
	}
	reply["account_management"] = s.accountAdmin != nil
	if s.baseConfig.VideoSharing != nil {
		reply["share_ddns_available"] = s.accountAdmin != nil
		reply["share_address"] = map[string]string{
			"candidate": s.baseConfig.ShareEndpoint(),
			"active":    s.config.ShareEndpoint(),
		}
	}
	send(w, http.StatusOK, reply)
}

func (s *Server) saveSettings(w http.ResponseWriter, r *http.Request) {
	if !s.settingsAccess(w, r) {
		return
	}
	var input struct {
		Revision string          `json:"revision"`
		Settings config.Settings `json:"settings"`
	}
	if !decode(w, r, &input) {
		return
	}
	_, raw, err := readConfiguredSettings(r.Context(), s.store)
	if err != nil {
		fail(w, r, "storage_failure")
		return
	}
	if config.KeyHash(raw) != input.Revision {
		fail(w, r, "precondition_failed")
		return
	}
	if _, err := s.baseConfig.ApplySettings(input.Settings); err != nil {
		code := "invalid_request"
		if errors.Is(err, config.ErrShareBaseURL) {
			code = "invalid_share_address"
		}
		fail(w, r, code)
		return
	}
	encoded, err := json.Marshal(input.Settings)
	if err != nil {
		fail(w, r, "storage_failure")
		return
	}
	written, err := s.store.WriteSettings(r.Context(), raw, string(encoded))
	if err != nil {
		fail(w, r, "storage_failure")
		return
	}
	if !written {
		fail(w, r, "precondition_failed")
		return
	}
	send(w, http.StatusOK, map[string]any{"revision": config.KeyHash(string(encoded)), "needs_restart": config.KeyHash(string(encoded)) != s.settingsRevision})
}
