package server

import (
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
	available, readOnly                 bool
}

const mountPrefix = "api-mount-"

func (s *Server) initApplicationMounts() {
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
			// An edited label does not change the grant. A different share, volume,
			// root or scoped directory must never inherit an old grant.
			id := mountPrefix + config.KeyHash(strings.Join([]string{volume.ID, root.ID, root.SMB.Share, prefix}, "\x00"))[:32]
			if _, exists := s.definition(id); exists || s.isApplicationMount(id) {
				continue
			}
			m := applicationMount{id: id, source: root.ID, volumeID: volume.ID, volume: volume.Label, label: loc.Path, readOnly: true}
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
		"id": m.id, "label": m.label, "mounted": true, "sharing_enabled": false, "available": m.available, "read_only": m.readOnly,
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
		item["monitoring"], item["video_sharing"], item["video_publishing"] = false, false, false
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

func mountPermission(p string) bool { return p == "list" || p == "read" || p == "upload" }

// Dynamic locations are not config.Roots. Keep their grants separate on disk
// so an unplugged share cannot invalidate credentials for other roots.
func (app managedApp) grants() []config.Grant {
	grants := make([]config.Grant, 0, len(app.Principal.Grants)+len(app.MountGrants))
	return append(append(grants, app.Principal.Grants...), app.MountGrants...)
}

func (s *Server) activeMountGrants(app managedApp) []config.Grant {
	var result []config.Grant
	for _, g := range app.MountGrants {
		local := s.roots[g.RootID]
		if local == nil || !s.isApplicationMount(g.RootID) {
			continue
		}
		effective := config.Grant{RootID: g.RootID}
		for _, p := range g.Permissions {
			if mountPermission(p) && (p != "upload" || !local.Config.ReadOnly) {
				effective.Permissions = append(effective.Permissions, p)
			}
		}
		if len(effective.Permissions) > 0 {
			result = append(result, effective)
		}
	}
	return result
}
