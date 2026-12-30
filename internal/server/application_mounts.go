package server

import (
	"context"
	"path"
	"slices"
	"strings"

	"github.com/a01lu01/nas-file-manager-server/internal/config"
	"github.com/a01lu01/nas-file-manager-server/internal/files"
)

// A mount is a volume location, not a grant on the administrator's SMB session.
// The catalogue can include unavailable sources; only exact verified local
// binds get a file handle. Never resolve a filesystem path from a display name.
type applicationMount struct {
	id, source, volumeID, volume, label string
	aclRoot, aclDirectory, verifiedBase string
	available, readOnly, sharing        bool
}

const mountPrefix = "api-mount-"

func (s *Server) initApplicationMounts() {
	catalog := s.volumeCatalog()
	for _, volume := range s.config.Volumes {
		for _, loc := range volume.Locations {
			root, ok := configuredRoot(s.config, loc.RootID)
			if !ok || root.Backend != "nas_smb" || root.SMB == nil {
				continue
			}
			prefix := path.Join(root.SMB.Prefix, loc.Directory)
			if prefix == "." {
				prefix = ""
			}
			// Renaming a label keeps the exception. A different share, volume,
			// root or scoped directory receives the key defaults instead.
			id := mountPrefix + config.KeyHash(strings.Join([]string{volume.ID, root.ID, root.SMB.Share, prefix}, "\x00"))[:32]
			if _, exists := s.definition(id); exists || s.isApplicationMount(id) {
				continue
			}
			m := applicationMount{id: id, source: root.ID, aclRoot: root.ID, aclDirectory: loc.Directory, volumeID: volume.ID, volume: volume.Label, label: loc.Path, readOnly: true}
			// Only the trusted host index may supply an absolute share path.
			// It never makes an unavailable mount available or expands its grants.
			if f, valid := catalog.lookup(volume.ID, root.ID); valid && f.Path == root.SMB.Share {
				m.verifiedBase = path.Join("/", f.Volume, f.Path, prefix)
			}
			for _, w := range s.storageWatches {
				if w.VolumeID != volume.ID || w.Directory != "" || w.LocationDirectory != prefix ||
					(w.ResolvedID != root.ID && (w.RootID != root.ID || w.LocationDirectory != loc.Directory)) ||
					(!w.ActiveFinalize && (!w.ActiveMedia || w.MediaDirectory != "")) {
					continue
				}
				local, err := files.Open(config.Root{ID: id, Label: loc.Path, Backend: "delegated_local", Path: w.target, ReadOnly: !w.ActiveFinalize})
				if err == nil {
					s.roots[id] = local
					m.available, m.readOnly, m.source = true, local.Config.ReadOnly, w.ResolvedID
					m.sharing = s.config.VideoSharing != nil && s.config.FileMonitoring != nil && slices.Contains(s.config.VideoSharing.RootIDs, m.source)
				}
				break
			}
			s.applicationMounts = append(s.applicationMounts, m)
		}
	}
}

func (s *Server) isApplicationMount(id string) bool {
	return strings.HasPrefix(id, mountPrefix) && slices.ContainsFunc(s.applicationMounts, func(m applicationMount) bool { return m.id == id })
}

func (m applicationMount) description() map[string]any {
	return map[string]any{
		"id": m.id, "label": m.label, "mounted": true, "sharing_enabled": m.sharing, "available": m.available, "read_only": m.readOnly,
		"locations": []map[string]string{{"volume": m.volume, "path": m.label, "directory": ""}},
	}
}

// The opt-in catalogue discloses logical names only. A catalogue entry cannot
// authorize a filesystem operation. Capabilities are computed from active grants.
func (s *Server) applicationCatalogue(auth requestAuth, roots []map[string]any) []map[string]any {
	if !auth.usesApplicationKey() {
		return roots
	}
	for _, m := range s.applicationMounts {
		rights := []string{}
		for _, g := range auth.principal.Grants {
			if g.RootID == m.id {
				rights = g.Permissions
				break
			}
		}
		if len(rights) == 0 && !auth.principal.ShowMounts {
			continue
		}
		item := m.description()
		item["backend"], item["permissions"], item["catalog_only"] = "delegated_local", rights, len(rights) == 0
		item["monitoring"], item["video_sharing"], item["video_publishing"] = false, s.videoSharingActive(auth, m.id), false
		item["capabilities"], item["revision"] = []string{}, ""
		if root := s.roots[m.id]; root != nil && len(rights) > 0 {
			item["capabilities"], item["revision"] = s.rootCapabilities(auth, root.Config), root.Revision
		}
		roots = append(roots, item)
	}
	return roots
}

func (s *Server) invalidMountPath(id, name string) bool {
	return s.isApplicationMount(id) && name != "." && !safeWatchDirectory(name)
}

func legacyMountPermission(p string) bool { return p == "list" || p == "read" || p == "upload" }

// Dynamic locations are not config.Roots. Keep their grants separate on disk
// so an unplugged share cannot invalidate credentials for other roots.
func (app managedApp) grants() []config.Grant {
	grants := make([]config.Grant, 0, len(app.Principal.Grants)+len(app.MountGrants))
	return append(append(grants, app.Principal.Grants...), app.MountGrants...)
}

// The policy applies only to verified NAS locations. Static delegated roots,
// account management, ACLs and NAS-user credentials are never inherited.
type mountPolicy struct {
	Permissions []string       `json:"permissions"`
	Overrides   []config.Grant `json:"overrides"`
}

func invalidPermissions(rights []string) string {
	if rights == nil {
		return "unsupported_permission"
	}
	for i, p := range rights {
		if slices.Contains(rights[:i], p) {
			return "unsupported_permission"
		}
		switch p {
		case "read", "list", "jobs", "upload", "oa_direct", "oa_files":
		case "delete", "move", "copy":
			if !slices.Contains(rights, "jobs") {
				return "requires_jobs"
			}
		case config.VideoShare, config.TrainingRead, config.TrainingProgress:
			if p == config.TrainingProgress && !slices.Contains(rights, config.TrainingRead) {
				return "unsupported_permission"
			}
			if !slices.Contains(rights, "list") || !slices.Contains(rights, "read") {
				return "requires_list_read"
			}
		default:
			return "unsupported_permission"
		}
	}
	return ""
}

func (p *mountPolicy) invalidReason() string {
	if reason := invalidPermissions(p.Permissions); reason != "" {
		return reason
	}
	// Omission must never turn a deny exception into an inherited grant.
	if p.Overrides == nil {
		return "unavailable"
	}
	seen := map[string]bool{}
	for _, g := range p.Overrides {
		if seen[g.RootID] || !strings.HasPrefix(g.RootID, mountPrefix) || !config.ValidID(g.RootID) {
			return "unavailable"
		}
		seen[g.RootID] = true
		if reason := invalidPermissions(g.Permissions); reason != "" {
			return reason
		}
	}
	return ""
}

func (app managedApp) validStoredPolicy() bool {
	if app.MountPolicy != nil {
		return len(app.MountGrants) == 0 && app.MountPolicy.invalidReason() == ""
	}
	// Old per-location grants stay narrow. They never become defaults.
	for _, g := range app.MountGrants {
		if !strings.HasPrefix(g.RootID, mountPrefix) || slices.ContainsFunc(g.Permissions, func(p string) bool { return !legacyMountPermission(p) }) {
			return false
		}
	}
	return true
}

func (s *Server) invalidPolicy(p *mountPolicy, prior managedApp) string {
	if reason := p.invalidReason(); reason != "" {
		return reason
	}
	previous := prior.MountGrants
	if prior.MountPolicy != nil {
		previous = prior.MountPolicy.Overrides
	}
	for _, g := range p.Overrides {
		if !s.isApplicationMount(g.RootID) && !slices.ContainsFunc(previous, func(old config.Grant) bool {
			return old.RootID == g.RootID && (len(g.Permissions) == 0 || slices.Equal(old.Permissions, g.Permissions))
		}) {
			return "unavailable"
		}
	}
	return ""
}

func (s *Server) activeMountGrants(app managedApp) []config.Grant {
	var result []config.Grant
	defaults, overrides := []string{}, app.MountGrants
	if p := app.MountPolicy; p != nil {
		defaults, overrides = p.Permissions, p.Overrides
	}
	byID := make(map[string][]string, len(overrides))
	for _, g := range overrides {
		byID[g.RootID] = g.Permissions
	}
	for _, m := range s.applicationMounts {
		if !m.available || s.roots[m.id] == nil {
			continue
		}
		rights, ok := byID[m.id]
		if !ok {
			rights = defaults
		}
		effective := config.Grant{RootID: m.id}
		for _, p := range rights {
			switch p {
			case "list", "read", "oa_direct", "oa_files":
			case config.VideoShare, config.TrainingRead, config.TrainingProgress:
				if !m.sharing {
					continue
				}
			case "upload", "copy", "move", "delete", "jobs":
				if m.readOnly {
					continue
				}
			default:
				continue
			}
			effective.Permissions = append(effective.Permissions, p)
		}
		if len(effective.Permissions) > 0 {
			result = append(result, effective)
		}
	}
	return result
}

// A share created by a service key uses its own root identity. The on-demand
// binding rechecks the object at access time without a second directory scan.
func (s *Server) applicationMonitoring() *config.FileMonitoring {
	if s.config.FileMonitoring == nil {
		return nil
	}
	cfg := *s.config.FileMonitoring
	cfg.Roots = slices.Clone(cfg.Roots)
	for _, m := range s.applicationMounts {
		if m.sharing {
			cfg.Roots = append(cfg.Roots, config.MonitorRoot{RootID: m.id, OnDemand: true})
		}
	}
	return &cfg
}

// NAS jobs and service-key jobs on the same verified location share the
// serialization slot and must see one another's in-flight uploads, too.
func (s *Server) activeLocationUpload(ctx context.Context, id, name string) (bool, error) {
	busy, err := s.store.HasActiveUpload(ctx, id, name)
	if busy || err != nil {
		return busy, err
	}
	for _, m := range s.applicationMounts {
		if !m.available || (id != m.id && m.source != id) {
			continue
		}
		other := m.source
		if id == m.source {
			other = m.id
		}
		busy, err = s.store.HasActiveUpload(ctx, other, name)
		if busy || err != nil {
			return busy, err
		}
	}
	return false, nil
}
