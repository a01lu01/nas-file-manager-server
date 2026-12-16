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
	roots, mounts := []map[string]any{}, []map[string]any{}
	for _, root := range s.config.Roots {
		locations := s.applicationLocations(root.ID)
		if root.Backend != "delegated_local" {
			if len(locations) > 0 {
				mounts = append(mounts, map[string]any{"id": root.ID, "label": root.Label, "locations": locations, "read_only": root.ReadOnly})
			}
			continue
		}
		roots = append(roots, map[string]any{"id": root.ID, "label": root.Label, "locations": locations, "read_only": root.ReadOnly,
			"available": s.roots[root.ID] != nil, "sharing_enabled": s.videoSharingEnabled(root.ID)})
	}
	rights := map[string][]string{}
	if cfg := s.managementSettings(); cfg != nil {
		for _, app := range items {
			if ops := cfg.Applications[app.ID]; len(ops) > 0 {
				rights[app.ID] = ops
			}
		}
	}
	send(w, http.StatusOK, map[string]any{"applications": items, "roots": roots, "browse_only": mounts, "account_operations": rights,
		"version": Version, "build": BuildNumber, "instance_id": s.store.InstanceID, "revision": config.KeyHash(raw)})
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
	// Invalid legacy grants must never prevent emergency disablement. They
	// must be corrected before re-enabling or issuing a new credential.
	if input.Enabled || index < 0 || input.Rotate || !sameApplicationGrants(apps[index].Principal.Grants, input.Grants) {
		for _, grant := range input.Grants {
			if reason := s.invalidApplicationGrant(grant); reason != "" {
				failField(w, r, "invalid_request", "grants", reason)
				return
			}
		}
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

// Only an exact configured root identity establishes a mapping. Directory is
// a display prefix within a root, never a restriction on a bearer grant.
func (s *Server) applicationLocations(id string) []map[string]string {
	result := []map[string]string{}
	for _, v := range s.config.Volumes {
		for _, l := range v.Locations {
			if l.RootID == id {
				result = append(result, map[string]string{"volume": v.Label, "path": l.Path, "directory": l.Directory})
			}
		}
	}
	return result
}

func sameApplicationGrants(a, b []config.Grant) bool {
	return slices.EqualFunc(a, b, func(x, y config.Grant) bool {
		return x.RootID == y.RootID && slices.Equal(x.Permissions, y.Permissions)
	})
}

func (s *Server) invalidApplicationGrant(g config.Grant) string {
	root, ok := s.definition(g.RootID)
	if !ok || root.Backend != "delegated_local" || s.roots[g.RootID] == nil {
		return "unavailable"
	}
	has := func(p string) bool { return slices.Contains(g.Permissions, p) }
	for _, p := range g.Permissions {
		switch p {
		case "list", "read", "jobs":
		case "upload", "copy", "delete":
			if root.ReadOnly {
				return "read_only"
			}
			if p != "upload" && !has("jobs") {
				return "requires_jobs"
			}
		case config.VideoShare:
			if !s.videoSharingEnabled(root.ID) {
				return "sharing_disabled"
			}
			if !has("list") || !has("read") {
				return "requires_list_read"
			}
		default:
			return "unsupported_permission"
		}
	}
	return ""
}
