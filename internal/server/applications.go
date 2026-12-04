package server

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"

	"github.com/a01lu01/nas-file-manager-server/internal/config"
)

const applicationRegistry = "managed_applications"

type managedApp struct {
	Label     string           `json:"label"`
	Principal config.Principal `json:"principal"`
}

type appView struct {
	ID      string         `json:"id"`
	Label   string         `json:"label"`
	Enabled bool           `json:"enabled"`
	Managed bool           `json:"managed"`
	Grants  []config.Grant `json:"grants"`
}

func (s *Server) readApplicationRegistry(ctx context.Context) ([]managedApp, string, error) {
	var apps []managedApp
	raw, err := s.store.ReadMetadata(ctx, applicationRegistry)
	if raw != "" && err == nil {
		err = json.Unmarshal([]byte(raw), &apps)
	}
	return apps, raw, err
}

func (s *Server) mergedApplicationPrincipals(base []config.Principal, apps []managedApp) ([]config.Principal, error) {
	cfg := s.config.Snapshot()
	cfg.Principals = slices.Clone(base)
	for _, app := range apps {
		if app.Principal.Kind != "application" {
			return nil, errors.New("application_registry_invalid")
		}
		cfg.Principals = append(cfg.Principals, app.Principal)
	}
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	return cfg.Principals, nil
}

func (s *Server) listApplications(w http.ResponseWriter, r *http.Request) {
	if !s.settingsAccess(w, r) {
		return
	}
	s.applicationMu.Lock()
	defer s.applicationMu.Unlock()
	apps, raw, err := s.readApplicationRegistry(r.Context())
	if err != nil {
		fail(w, r, "storage_failure")
		return
	}
	items := make([]appView, 0, len(apps))
	for _, app := range apps {
		p := app.Principal
		items = append(items, appView{p.ID, app.Label, p.Enabled, true, p.Grants})
	}
	for _, p := range s.credentialBase {
		if p.Kind == "application" {
			items = append(items, appView{p.ID, p.ID, p.Enabled, false, p.Grants})
		}
	}
	roots := []map[string]any{}
	for _, root := range s.config.Roots {
		if root.Backend == "delegated_local" {
			roots = append(roots, map[string]any{"id": root.ID, "label": root.Label, "sharing_enabled": s.videoSharingEnabled(root.ID)})
		}
	}
	send(w, http.StatusOK, map[string]any{"applications": items, "roots": roots, "revision": config.KeyHash(raw)})
}

func (s *Server) saveApplication(w http.ResponseWriter, r *http.Request) {
	if !s.settingsAccess(w, r) {
		return
	}
	var input struct {
		Revision string         `json:"revision"`
		ID       string         `json:"id"`
		Label    string         `json:"label"`
		Enabled  bool           `json:"enabled"`
		Existing bool           `json:"existing"`
		Rotate   bool           `json:"rotate,omitempty"`
		Grants   []config.Grant `json:"grants"`
	}
	if !decode(w, r, &input) {
		return
	}
	if !config.ValidID(input.ID) || strings.HasPrefix(input.ID, "nas-") || strings.TrimSpace(input.Label) == "" || len(input.Label) > 256 ||
		strings.ContainsAny(input.Label, "\x00\r\n") || len(input.Grants) == 0 {
		fail(w, r, "invalid_request")
		return
	}
	s.applicationMu.Lock()
	defer s.applicationMu.Unlock()
	apps, raw, err := s.readApplicationRegistry(r.Context())
	if err != nil {
		fail(w, r, "storage_failure")
		return
	}
	if input.Revision != config.KeyHash(raw) {
		fail(w, r, "precondition_failed")
		return
	}
	index := slices.IndexFunc(apps, func(app managedApp) bool { return app.Principal.ID == input.ID })
	if input.Existing != (index >= 0) || index < 0 && slices.ContainsFunc(s.credentialBase, func(p config.Principal) bool { return p.ID == input.ID }) {
		fail(w, r, "conflict")
		return
	}
	entry := managedApp{Label: input.Label, Principal: config.Principal{
		ID: input.ID, Kind: "application", Enabled: input.Enabled, Grants: input.Grants,
	}}
	secret := ""
	if index >= 0 {
		entry.Principal.KeySHA256 = apps[index].Principal.KeySHA256
	}
	if index < 0 || input.Rotate {
		var key [32]byte
		if _, err := rand.Read(key[:]); err != nil {
			fail(w, r, "storage_failure")
			return
		}
		secret = "nfm." + input.ID + "." + base64.RawURLEncoding.EncodeToString(key[:])
		entry.Principal.KeySHA256 = config.KeyHash(secret)
	}
	if index < 0 {
		apps = append(apps, entry)
	} else {
		apps[index] = entry
	}
	next, err := s.mergedApplicationPrincipals(s.credentialBase, apps)
	if err != nil {
		fail(w, r, "invalid_request")
		return
	}
	body, err := json.Marshal(apps)
	if err != nil {
		fail(w, r, "storage_failure")
		return
	}
	saved, err := s.store.WriteMetadata(r.Context(), applicationRegistry, raw, string(body))
	if err != nil {
		fail(w, r, "storage_failure")
		return
	}
	if !saved {
		fail(w, r, "precondition_failed")
		return
	}
	s.setCredentials(next)
	status := http.StatusOK
	if index < 0 {
		status = http.StatusCreated
	}
	reply := map[string]any{"revision": config.KeyHash(string(body))}
	if secret != "" {
		reply["key"] = secret
	}
	send(w, status, reply)
}
