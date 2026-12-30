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
	MountPolicy       *mountPolicy     `json:"mount_policy,omitempty"`
	ShowMounts        bool             `json:"show_mounts,omitempty"`
	MountGrants       []config.Grant   `json:"mount_grants,omitempty"`
	AccountOperations []string         `json:"account_operations,omitempty"`
	Label             string           `json:"label"`
	Principal         config.Principal `json:"principal"`
}

type appView struct {
	MountPolicy       *mountPolicy   `json:"mount_policy,omitempty"`
	ShowMounts        bool           `json:"show_mounts"`
	ID                string         `json:"id"`
	Label             string         `json:"label"`
	Enabled           bool           `json:"enabled"`
	Managed           bool           `json:"managed"`
	Grants            []config.Grant `json:"grants"`
	AccountOperations []string       `json:"account_operations,omitempty"`
	NASStatusRead     bool           `json:"nas_status_read"`
}

func normalizeAccountOperations(ops []string) []string {
	if len(ops) == 0 {
		return nil
	}
	ordered := make([]string, 0, len(ops))
	for _, allowed := range config.AccountOperations {
		if slices.Contains(ops, allowed) {
			ordered = append(ordered, allowed)
		}
	}
	return ordered
}

func mergeAccountOperations(staticOps, managedOps []string) []string {
	if len(staticOps) == 0 && len(managedOps) == 0 {
		return nil
	}
	ordered := make([]string, 0, len(config.AccountOperations))
	for _, allowed := range config.AccountOperations {
		if slices.Contains(staticOps, allowed) || slices.Contains(managedOps, allowed) {
			ordered = append(ordered, allowed)
		}
	}
	return ordered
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
		if app.Principal.Kind != "application" || !app.validStoredPolicy() || !config.ValidAccountOperations(app.AccountOperations) {
			return nil, errors.New("application_registry_invalid")
		}
		cfg.Principals = append(cfg.Principals, app.Principal)
	}
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	for i, app := range apps {
		principal := &cfg.Principals[len(base)+i]
		principal.ShowMounts = app.ShowMounts
		principal.AccountOperations = normalizeAccountOperations(app.AccountOperations)
		principal.Grants = slices.Concat(principal.Grants, s.activeMountGrants(app))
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
		items = append(items, appView{
			MountPolicy:       app.MountPolicy,
			ShowMounts:        app.ShowMounts,
			ID:                p.ID,
			Label:             app.Label,
			Enabled:           p.Enabled,
			Managed:           true,
			Grants:            app.grants(),
			AccountOperations: normalizeAccountOperations(app.AccountOperations),
			NASStatusRead:     p.NASStatusRead,
		})
	}
	for _, p := range s.credentialBase {
		if p.Kind == "application" {
			items = append(items, appView{
				ID:            p.ID,
				Label:         p.ID,
				Enabled:       p.Enabled,
				Managed:       false,
				Grants:        p.Grants,
				NASStatusRead: p.NASStatusRead,
			})
		}
	}
	roots, mounts := []map[string]any{}, []map[string]any{}
	for _, root := range s.config.Roots {
		locations := s.applicationLocations(root.ID)
		if root.Backend != "delegated_local" {
			if len(locations) > 0 && root.Backend != "nas_smb" {
				mounts = append(mounts, map[string]any{"id": root.ID, "label": root.Label, "locations": locations, "read_only": root.ReadOnly})
			}
			continue
		}
		roots = append(roots, map[string]any{"id": root.ID, "label": root.Label, "locations": locations, "read_only": root.ReadOnly,
			"available": s.roots[root.ID] != nil, "sharing_enabled": s.videoSharingEnabled(root.ID)})
	}
	for _, mount := range s.applicationMounts {
		roots = append(roots, mount.description())
	}
	cfg := s.managementSettings()
	rights := map[string][]string{}
	if cfg != nil {
		for _, app := range items {
			if ops := mergeAccountOperations(cfg.Applications[app.ID], app.AccountOperations); len(ops) > 0 {
				rights[app.ID] = ops
			}
		}
	}
	send(w, http.StatusOK, map[string]any{
		"applications":               items,
		"roots":                      roots,
		"browse_only":                mounts,
		"account_operations":         rights,
		"account_management_enabled": cfg != nil && s.accountAdmin != nil,
		"allowed_account_operations": config.AccountOperations,
		"version":                    Version,
		"build":                      BuildNumber,
		"instance_id":                s.store.InstanceID,
		"revision":                   config.KeyHash(raw),
	})
}

func (s *Server) saveApplication(w http.ResponseWriter, r *http.Request) {
	if !s.settingsAccess(w, r) {
		return
	}
	var input struct {
		MountPolicy       *mountPolicy   `json:"mount_policy,omitempty"`
		ShowMounts        *bool          `json:"show_mounts,omitempty"`
		AccountOperations *[]string      `json:"account_operations,omitempty"`
		NASStatusRead     *bool          `json:"nas_status_read,omitempty"`
		Revision          string         `json:"revision"`
		ID                string         `json:"id"`
		Label             string         `json:"label"`
		Enabled           bool           `json:"enabled"`
		Existing          bool           `json:"existing"`
		Rotate            bool           `json:"rotate,omitempty"`
		Grants            []config.Grant `json:"grants"`
	}
	if !decode(w, r, &input) {
		return
	}
	if !config.ValidID(input.ID) || strings.HasPrefix(input.ID, "nas-") || strings.TrimSpace(input.Label) == "" || len(input.Label) > 256 ||
		strings.ContainsAny(input.Label, "\x00\r\n") {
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
	showMounts := index >= 0 && apps[index].ShowMounts
	if input.ShowMounts != nil {
		showMounts = *input.ShowMounts
	}
	nasStatusRead := index >= 0 && apps[index].Principal.NASStatusRead
	if input.NASStatusRead != nil {
		nasStatusRead = *input.NASStatusRead
	}
	// 旧版客户端在停用或轮换密钥时可能不传 account_operations，未传时保留既有配置；显式传空数组则清空。
	var accountOps []string
	if index >= 0 {
		accountOps = apps[index].AccountOperations
	}
	if input.AccountOperations != nil {
		if !config.ValidAccountOperations(*input.AccountOperations) {
			failField(w, r, "invalid_request", "account_operations", "unsupported_permission")
			return
		}
		if len(*input.AccountOperations) > 0 && (s.managementSettings() == nil || s.accountAdmin == nil) {
			failField(w, r, "invalid_request", "account_operations", "capability_unavailable")
			return
		}
		accountOps = normalizeAccountOperations(*input.AccountOperations)
	}
	// Older clients may disable or rotate a key without sending its policy.
	// An explicit empty policy is how a current client revokes all mount access.
	if input.MountPolicy == nil && index >= 0 {
		input.MountPolicy = apps[index].MountPolicy
	}
	if input.MountPolicy != nil {
		var prior managedApp
		if index >= 0 {
			prior = apps[index]
		}
		if reason := s.invalidPolicy(input.MountPolicy, prior); reason != "" {
			failField(w, r, "invalid_request", "mount_policy", reason)
			return
		}
	}
	hasFileAccess := input.MountPolicy != nil || showMounts || len(input.Grants) > 0
	hasAccountAccess := len(accountOps) > 0
	// Existing enabled keys may lose their last permission without being rotated.
	if !hasFileAccess && !hasAccountAccess && !nasStatusRead && (index < 0 || input.Rotate || input.Enabled && !apps[index].Principal.Enabled) {
		fail(w, r, "invalid_request")
		return
	}
	// Invalid legacy grants must never prevent emergency disablement. They
	// must be corrected before re-enabling or issuing a new credential.
	if input.Enabled || index < 0 || input.Rotate || !sameApplicationGrants(apps[index].grants(), input.Grants) {
		seen := map[string]bool{}
		for _, grant := range input.Grants {
			if seen[grant.RootID] || len(grant.Permissions) == 0 {
				fail(w, r, "invalid_request")
				return
			}
			seen[grant.RootID] = true
			if reason := s.invalidApplicationGrant(grant); reason != "" {
				failField(w, r, "invalid_request", "grants", reason)
				return
			}
		}
	}
	entry := managedApp{
		MountPolicy:       input.MountPolicy,
		Label:             input.Label,
		ShowMounts:        showMounts,
		AccountOperations: accountOps,
		Principal: config.Principal{
			ID: input.ID, Kind: "application", Enabled: input.Enabled, Grants: []config.Grant{}, NASStatusRead: nasStatusRead,
		},
	}
	// Preserve a disconnected mount on emergency disable, without converting
	// the dormant grant to a static one or binding it to a replacement root.
	var prior []config.Grant
	if index >= 0 {
		prior = apps[index].MountGrants
	}
	for _, grant := range input.Grants {
		wasMount := slices.ContainsFunc(prior, func(g config.Grant) bool { return g.RootID == grant.RootID })
		if s.isApplicationMount(grant.RootID) || wasMount {
			if input.MountPolicy != nil {
				failField(w, r, "invalid_request", "grants", "unsupported_permission")
				return
			}
			entry.MountGrants = append(entry.MountGrants, grant)
		} else {
			entry.Principal.Grants = append(entry.Principal.Grants, grant)
		}
	}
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
	isMount := s.isApplicationMount(g.RootID)
	for i, p := range g.Permissions {
		if slices.Contains(g.Permissions[:i], p) || (isMount && !legacyMountPermission(p)) {
			return "unsupported_permission"
		}
		switch p {
		case "list", "read", "jobs", "oa_direct", "oa_files":
		case "upload", "copy", "delete":
			if root.ReadOnly {
				return "read_only"
			}
			if p != "upload" && !has("jobs") {
				return "requires_jobs"
			}
		case config.VideoShare, config.TrainingRead, config.TrainingProgress:
			if p == config.TrainingProgress && !has(config.TrainingRead) {
				return "unsupported_permission"
			}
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
