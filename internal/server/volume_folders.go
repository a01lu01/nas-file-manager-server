package server

import (
	"context"
	"errors"
	"io"
	"net/http"
	"os"
	"path"
	"slices"
	"strings"

	"github.com/a01lu01/nas-file-manager-server/internal/config"
	"github.com/a01lu01/nas-file-manager-server/internal/files"
	"github.com/a01lu01/nas-file-manager-server/internal/nas"
)

const folderPrefix = "dsm-folder-"

type volumeFolder struct {
	Watchable bool   `json:"watchable,omitempty"`
	Volume    string `json:"-"`
	ID        string `json:"id"`
	Path      string `json:"path"`
	Scoped    bool   `json:"scoped,omitempty"`
}

type volumeCatalog map[string][]volumeFolder

func (s *Server) volumeCatalog() volumeCatalog {
	c := s.baseConfig
	result := volumeCatalog{}
	if c.NAS == nil || c.Administration == nil || len(c.Administration.Users) == 0 {
		return result
	}
	// Resolve only configured volumes. Prefer the stable ID over a display
	// label, which is used by older configurations with custom IDs.
	volumeIDs := make(map[string]string)
	for _, v := range c.Volumes {
		volumeIDs[strings.TrimPrefix(v.Label, "/")] = v.ID
	}
	for _, v := range c.Volumes {
		volumeIDs[v.ID] = v.ID
	}
	for _, item := range nas.PlatformFolders(c.NAS.IdentityDirectory, c.NAS.Platform) {
		volume, exists := volumeIDs[item.Volume]
		if !exists {
			if c.Administration.StorageWatches == nil {
				continue
			}
			volume = item.Volume
		}
		id := folderPrefix + config.KeyHash(item.Volume + "\x00" + item.Share)[:32]
		folder := volumeFolder{ID: id, Path: item.Share, Volume: item.Volume}
		for _, root := range c.Roots {
			if root.SMB != nil && strings.EqualFold(root.SMB.Share, item.Share) {
				// Do not broaden an explicitly scoped deployment to the parent share.
				if root.SMB.Prefix != "" {
					folder.Scoped = true
				} else {
					folder.ID = root.ID
				}
				break
			}
		}
		if policy := c.Administration.StorageWatches; policy != nil && !folder.Scoped {
			switch strings.ToLower(folder.Path) {
			case "docker", "home", "homes", "nfm-discovery":
			default:
				folder.Watchable = strings.HasPrefix(folder.ID, folderPrefix) || slices.Contains(policy.Roots, folder.ID)
			}
		}
		result[volume] = append(result[volume], folder)
	}
	return result
}

func (v volumeCatalog) lookup(volume, id string) (volumeFolder, bool) {
	for _, item := range v[volume] {
		if item.ID == id && !item.Scoped {
			return item, true
		}
	}
	return volumeFolder{}, false
}

func configuredLocation(c config.Config, root config.Root) map[string]string {
	row := map[string]string{"id": root.ID, "label": root.Label}
	if root.SMB != nil {
		row["path"] = path.Join(root.SMB.Share, root.SMB.Prefix)
	}
	for _, v := range c.Volumes {
		for _, l := range v.Locations {
			if l.RootID == root.ID {
				row["volume_id"] = v.ID
				if root.SMB == nil {
					row["path"] = l.Path
				}
			}
		}
	}
	return row
}

func (f volumeFolder) definition(directory string) config.Root {
	id, label := f.ID, f.Path
	if directory != "" {
		id = folderPrefix + config.KeyHash(f.ID + "\x00" + directory)[:32]
		label = path.Base(directory)
	}
	return config.Root{ID: id, Label: label, Backend: "nas_smb", ReadOnly: true, SMB: &config.SMBRoot{Share: f.Path, Prefix: directory}}
}

func configuredRoot(c config.Config, id string) (config.Root, bool) {
	for _, root := range c.Roots {
		if root.ID == id {
			return root, true
		}
	}
	return config.Root{}, false
}

// Resolve persisted IDs again on startup. Never treat a display path as the
// SMB source. An unmounted share stays in the saved settings for repair,
// without taking the service down or redirecting it to another share.
func (s *Server) applyVolumeSettings(saved config.Settings, catalog volumeCatalog, allowUnavailable bool) (config.Config, []string, error) {
	c := s.baseConfig.Snapshot()
	var webRoots []string
	if saved.Volumes != nil {
		volumes := []config.Volume{}
		for _, volume := range *saved.Volumes {
			locations := []config.VolumeLocation{}
			if len(volume.Locations) == 0 {
				return config.Config{}, nil, files.ErrInvalidPath
			}
			for _, loc := range volume.Locations {
				if loc.Directory != "" {
					if _, err := files.Path(loc.Directory, false); err != nil || strings.ContainsAny(loc.Directory, "\r\n") {
						return config.Config{}, nil, files.ErrInvalidPath
					}
				}
				if _, base := configuredRoot(s.baseConfig, loc.RootID); !base {
					f, found := catalog.lookup(volume.ID, loc.RootID)
					if !found {
						if allowUnavailable && strings.HasPrefix(loc.RootID, folderPrefix) {
							continue
						}
						return config.Config{}, nil, files.ErrInvalidPath
					}
					root := f.definition(loc.Directory)
					webRoots = append(webRoots, root.ID)
					c.Roots = append(c.Roots, root)
					loc.RootID, loc.Directory = root.ID, ""
				}
				locations = append(locations, loc)
			}
			if len(locations) > 0 {
				volume.Locations = locations
				volumes = append(volumes, volume)
			}
		}
		saved.Volumes = &volumes
	}
	// Preserve offline dynamic galleries in saved settings for later recovery.
	if allowUnavailable && saved.Galleries != nil {
		available := slices.DeleteFunc(slices.Clone(*saved.Galleries), func(g config.Gallery) bool {
			_, ok := configuredRoot(c, g.RootID)
			return !ok && strings.HasPrefix(g.RootID, folderPrefix)
		})
		saved.Galleries = &available
	}
	next, err := c.ApplySettings(saved)
	return next, webRoots, err
}

// Additional views are usable only in a NAS administrator's web session.
// Never modify the NAS actor shared with native clients or the API grants.
func (s *Server) webPrincipal(session nas.Session) config.Principal {
	p := session.Principal
	if len(s.webVolumeRoots) == 0 || session.ClientID != "" || !s.settingsUser(session.Name) {
		return p
	}
	p.Grants = slices.Clone(p.Grants)
	for _, id := range s.webVolumeRoots {
		if permitted(p, id, "list") {
			continue
		}
		p.Grants = append(p.Grants, config.Grant{RootID: id, Permissions: []string{"list", "read"}})
	}
	return p
}

func (s *Server) folderRoot(ctx context.Context, auth requestAuth, catalog volumeCatalog, volume, id string) (*files.Root, func(), error) {
	if _, exists := configuredRoot(s.baseConfig, id); exists {
		if !s.active(auth, id, "list") {
			return nil, nil, os.ErrPermission
		}
		return s.openRoot(ctx, auth.principal, id)
	}
	folder, ok := catalog.lookup(volume, id)
	if !ok || auth.token == "" || auth.clientID != "" || s.nas == nil || !s.settingsAllowed(auth) {
		return nil, nil, os.ErrPermission
	}
	return s.nas.OpenRoot(ctx, auth.principal.ID, folder.definition(""))
}

func (s *Server) settingsFolders(w http.ResponseWriter, r *http.Request) {
	auth, ok := s.settingsAuth(w, r)
	if !ok {
		return
	}
	q := r.URL.Query()
	name, ok := requestPath(w, r, true)
	if !ok {
		return
	}
	ctx, cancel := files.Deadline(r.Context())
	defer cancel()
	root, release, err := s.folderRoot(ctx, auth, s.volumeCatalog(), q.Get("volume_id"), q.Get("root_id"))
	if err != nil {
		fail(w, r, files.Code(err))
		return
	}
	defer release()
	items, more, err := root.ListMatching(ctx, name, q.Get("after"), 100, func(n string, dir bool) bool {
		return dir && !strings.HasPrefix(n, "@") && n != "#recycle" && !strings.ContainsAny(n, "\r\n")
	}, strings.Compare)
	if err != nil {
		fail(w, r, files.Code(err))
		return
	}
	names := make([]string, 0, len(items))
	for _, item := range items {
		if item.Directory {
			names = append(names, item.Name)
		}
	}
	send(w, http.StatusOK, map[string]any{"folders": names, "more": more})
}

func (s *Server) checkVolumeSelections(ctx context.Context, auth requestAuth, catalog volumeCatalog, previous config.Settings, next config.Settings) error {
	if next.Volumes == nil {
		return nil
	}
	old := s.baseConfig.Volumes
	if previous.Volumes != nil {
		old = *previous.Volumes
	}
	for _, v := range *next.Volumes {
		for _, l := range v.Locations {
			if slices.ContainsFunc(old, func(p config.Volume) bool {
				return v.ID == p.ID && slices.ContainsFunc(p.Locations, func(loc config.VolumeLocation) bool { return loc.RootID == l.RootID && loc.Directory == l.Directory })
			}) {
				continue
			}
			if policy := s.baseConfig.Administration; policy != nil && policy.StorageWatches != nil {
				if _, offered := catalog.lookup(v.ID, l.RootID); !offered {
					return files.ErrInvalidPath
				}
			} else if _, base := configuredRoot(s.baseConfig, l.RootID); base && l.Directory == "" {
				continue
			}
			root, release, err := s.folderRoot(ctx, auth, catalog, v.ID, l.RootID)
			if err != nil {
				return err
			}
			err = checkFolder(root, l.Directory)
			release()
			if err != nil {
				return err
			}
		}
	}
	return nil
}

func checkFolder(root *files.Root, name string) error {
	if name == "" {
		name = "."
	}
	if err := root.Check(name); err != nil {
		return err
	}
	d, err := root.FS.Open(name)
	if err != nil {
		return err
	}
	defer d.Close()
	_, err = d.ReadDir(1)
	if errors.Is(err, io.EOF) {
		return nil
	}
	return err
}
