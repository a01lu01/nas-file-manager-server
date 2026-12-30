package config

import (
	"errors"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
)

type Administration struct {
	Users          []string           `json:"users"`
	Accounts       *AccountManagement `json:"account_management,omitempty"`
	StorageWatches *StoragePolicy     `json:"storage_watches,omitempty"`
	MonitorMounts  []MonitorMount     `json:"monitor_mounts,omitempty"`
}

type MonitorMount struct {
	ID     string `json:"id"`
	RootID string `json:"root_id"`
	Prefix string `json:"prefix,omitempty"`
	Path   string `json:"path"`
}

type MonitorSelection struct {
	MountID   string `json:"mount_id"`
	Directory string `json:"directory"`
}

// Settings contains administrator choices over roots and mounts already
// provisioned in the deployment configuration.
type WatchBudgets struct {
	Root  int `json:"root"`
	Total int `json:"total"`
}
type Settings struct {
	WatchBudgets      *WatchBudgets                   `json:"watch_budgets,omitempty"`
	MediaFilters      *MediaFilters                   `json:"media_filters,omitempty"`
	MediaSince        map[string]int64                `json:"media_since,omitempty"`
	RecordingSuffixes *[]string                       `json:"recording_suffixes,omitempty"`
	MediaProfiles     map[string]MediaEncodingProfile `json:"media_profiles,omitempty"`
	ShareBaseURL      *string                         `json:"share_base_url,omitempty"`
	Volumes           *[]Volume                       `json:"volumes,omitempty"`
	Galleries         *[]Gallery                      `json:"galleries,omitempty"`
	StorageWatches    []StorageWatch                  `json:"storage_watches,omitempty"`
	Watches           *[]MonitorSelection             `json:"watches,omitempty"`
	Dispatch          map[string]string               `json:"dispatch,omitempty"`
	Registration      map[string]VideoRegistration    `json:"registration,omitempty"`
}

func (c Config) validateAdministration(nasRoots map[string]bool) error {
	if c.Administration == nil {
		return nil
	}
	if err := c.validateStoragePolicy(); err != nil {
		return err
	}
	if c.Administration.Accounts != nil {
		if c.NAS == nil {
			return errors.New("config_account_management_requires_nas")
		}
		accounts := c.Administration.Accounts
		if err := accounts.Validate(); err != nil {
			return err
		}
		if accounts.WelcomeMail != nil && c.SMTPSettings() == nil {
			return errors.New("config_invalid_account_management")
		}
		for id, mount := range accounts.ACLRoots {
			index := slices.IndexFunc(c.Roots, func(root Root) bool { return id == root.ID })
			if index < 0 || !nasRoots[id] {
				return errors.New("config_invalid_acl_root")
			}
			root := c.Roots[index]
			parts := strings.Split(strings.TrimPrefix(mount, "/"), "/")
			if root.ReadOnly || root.SMB == nil || len(parts) < 2 || !strings.HasPrefix(parts[0], "volume") ||
				strings.Trim(parts[0][len("volume"):], "0123456789") != "" || parts[0] == "volume" ||
				!strings.HasPrefix(mount, "/") || mount != path.Clean(mount) || strings.Contains(mount, "_SYNOFM_") ||
				strings.ContainsAny(mount, "\\\x00\r\n") || parts[1] != root.SMB.Share ||
				!slices.Contains(accounts.Shares, parts[1]) ||
				path.Clean("/"+strings.Join(parts[2:], "/")) != path.Clean("/"+root.SMB.Prefix) {
				return errors.New("config_invalid_acl_root")
			}
		}
	}
	seen := map[string]bool{}
	for _, name := range c.Administration.Users {
		if c.NAS == nil || strings.TrimSpace(name) != name || name == "" || len(name) > 256 || strings.ContainsAny(name, "\x00\r\n") {
			return errors.New("config_invalid_administration_user")
		}
	}
	for _, mount := range c.Administration.MonitorMounts {
		if !ValidID(mount.ID) || seen[mount.ID] || !nasRoots[mount.RootID] || !validPrefix(mount.Prefix) ||
			!filepath.IsAbs(mount.Path) || filepath.Clean(mount.Path) == "/" ||
			within(c.DataDirectory, mount.Path) || within(mount.Path, c.DataDirectory) {
			return errors.New("config_invalid_monitor_mount")
		}
		seen[mount.ID] = true
	}
	return nil
}

func (c Config) ApplySettings(saved Settings) (Config, error) {
	next := c.Snapshot()
	if saved.ShareBaseURL != nil {
		next.ShareBaseURL = *saved.ShareBaseURL
	}
	if saved.Galleries != nil {
		next.Galleries = slices.Clone(*saved.Galleries)
	}
	if saved.Volumes != nil {
		next.Volumes = slices.Clone(*saved.Volumes)
	}
	if saved.Watches != nil {
		if err := next.applyWatchSelections(*saved.Watches); err != nil {
			return Config{}, err
		}
	}
	for rootID, settings := range saved.Registration {
		rule := next.FileMonitoring.VideoRegistrationFor(rootID)
		if rule == nil {
			return Config{}, errors.New("invalid_recording_scope")
		}
		*rule = settings
	}
	for rootID, profile := range saved.MediaProfiles {
		rule := next.FileMonitoring.AutomaticMediaFor(rootID)
		if rule == nil || !profile.Valid() {
			return Config{}, errors.New("invalid_media_dispatch")
		}
		rule.Profile = profile
	}
	for rootID, mode := range saved.Dispatch {
		rule := next.FileMonitoring.AutomaticMediaFor(rootID)
		if rule == nil || (mode != "manual" && mode != "automatic") {
			return Config{}, errors.New("invalid_media_dispatch")
		}
		rule.Dispatch = mode
	}
	if err := next.Validate(); err != nil {
		return Config{}, err
	}
	return next, nil
}

func (c *Config) applyWatchSelections(selections []MonitorSelection) error {
	if c.Administration == nil {
		return errors.New("monitor_mounts_unavailable")
	}
	mounts := map[string]MonitorMount{}
	for _, mount := range c.Administration.MonitorMounts {
		mounts[mount.ID] = mount
	}
	if c.FileMonitoring == nil {
		if len(selections) == 0 {
			return nil
		}
		c.FileMonitoring = &FileMonitoring{}
		c.FileMonitoring.Defaults()
	}
	for i := range c.FileMonitoring.Roots {
		definition := &c.FileMonitoring.Roots[i]
		definition.WatchDirectories = slices.DeleteFunc(definition.WatchDirectories, func(watch WatchDirectory) bool {
			_, ok := c.managedWatch(definition.RootID, watch)
			return ok
		})
	}
	for _, selection := range selections {
		mount, ok := mounts[selection.MountID]
		if !ok || !validPrefix(selection.Directory) {
			return errors.New("invalid_monitor_selection")
		}
		prefix := path.Join(mount.Prefix, selection.Directory)
		if prefix == "" || prefix == "." {
			return errors.New("monitor_selection_requires_directory")
		}
		base, err := filepath.EvalSymlinks(mount.Path)
		if err != nil {
			return errors.New("monitor_mount_unavailable")
		}
		candidate := filepath.Join(base, filepath.FromSlash(selection.Directory))
		resolved, err := filepath.EvalSymlinks(candidate)
		if err != nil || resolved != candidate || !within(base, resolved) {
			return errors.New("monitor_directory_unavailable")
		}
		info, err := os.Stat(resolved)
		if err != nil || !info.IsDir() {
			return errors.New("monitor_directory_unavailable")
		}
		index := slices.IndexFunc(c.FileMonitoring.Roots, func(root MonitorRoot) bool { return root.RootID == mount.RootID })
		if index < 0 {
			c.FileMonitoring.Roots = append(c.FileMonitoring.Roots, MonitorRoot{RootID: mount.RootID, OnDemand: true})
			index = len(c.FileMonitoring.Roots) - 1
		}
		entry := &c.FileMonitoring.Roots[index]
		if !entry.OnDemand {
			return errors.New("monitor_mount_requires_scoped_root")
		}
		entry.WatchDirectories = append(entry.WatchDirectories, WatchDirectory{Prefix: prefix, Path: resolved})
	}
	return nil
}

func (c Config) managedWatch(rootID string, watch WatchDirectory) (MonitorSelection, bool) {
	if c.Administration == nil {
		return MonitorSelection{}, false
	}
	for _, mount := range c.Administration.MonitorMounts {
		if mount.RootID != rootID || !within(mount.Path, watch.Path) {
			continue
		}
		rel, err := filepath.Rel(mount.Path, watch.Path)
		if err != nil || path.Join(mount.Prefix, filepath.ToSlash(rel)) != watch.Prefix {
			continue
		}
		if rel == "." {
			rel = ""
		}
		return MonitorSelection{MountID: mount.ID, Directory: filepath.ToSlash(rel)}, true
	}
	return MonitorSelection{}, false
}

func (c Config) ManagedWatchDefaults() []MonitorSelection {
	result := []MonitorSelection{}
	if c.FileMonitoring == nil {
		return result
	}
	for _, definition := range c.FileMonitoring.Roots {
		for _, watch := range definition.WatchDirectories {
			if selection, ok := c.managedWatch(definition.RootID, watch); ok {
				result = append(result, selection)
			}
		}
	}
	return result
}
