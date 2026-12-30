package server

import (
	"context"
	"errors"
	"os"
	"path"
	"reflect"
	"slices"
	"strings"
	"syscall"

	"github.com/a01lu01/nas-file-manager-server/internal/config"
	"github.com/a01lu01/nas-file-manager-server/internal/files"
)

var errWatch = errors.New("invalid_storage_watch")

type watchPlan struct {
	config.StorageWatch
	share, prefix      string
	id, parent, target string
}

func safeWatchDirectory(name string) bool {
	if name == "" {
		return true
	}
	if _, err := files.Path(name, false); err != nil || strings.IndexFunc(name, func(r rune) bool { return r < 32 }) >= 0 {
		return false
	}
	for _, part := range strings.Split(name, "/") {
		lower := strings.ToLower(part)
		if strings.HasPrefix(lower, "@") || lower == "#recycle" || strings.HasPrefix(lower, ".nfm-") {
			return false
		}
	}
	return true
}

func (s *Server) watchPlans(saved config.Settings, catalog volumeCatalog, allowOffline bool) ([]watchPlan, error) {
	if len(saved.StorageWatches) == 0 {
		return nil, nil
	}
	base := s.baseConfig
	if base.Administration == nil || base.Administration.StorageWatches == nil || len(saved.StorageWatches) > 128 {
		return nil, errWatch
	}
	volumes := base.Volumes
	if saved.Volumes != nil {
		volumes = *saved.Volumes
	}
	var plans []watchPlan
	for _, w := range saved.StorageWatches {
		if len(w.MediaRules) > 64 || w.PausedMediaDirectory != "" && (w.Media || !safeWatchDirectory(w.PausedMediaDirectory)) {
			return nil, errWatch
		}
		seen := map[string]bool{}
		for _, rule := range w.MediaRules {
			lower := strings.ToLower(rule.Directory)
			if lower == "" || seen[lower] || !safeWatchDirectory(rule.Directory) || !safeWatchDirectory(path.Join(w.LocationDirectory, w.Directory, w.MediaDirectory, rule.Directory)) {
				return nil, errWatch
			}
			seen[lower] = true
		}
		if w.MediaDirectory != "" && (!w.Media || !safeWatchDirectory(w.MediaDirectory) || !safeWatchDirectory(path.Join(w.LocationDirectory, w.Directory, w.MediaDirectory))) {
			return nil, errWatch
		}
		if (!w.Jobs && !w.Finalize && !w.Media) || !safeWatchDirectory(w.LocationDirectory) || !safeWatchDirectory(w.Directory) {
			return nil, errWatch
		}
		// Match the source, never the editable virtual path or an absolute path.
		mounted := slices.ContainsFunc(volumes, func(v config.Volume) bool {
			return v.ID == w.VolumeID && slices.ContainsFunc(v.Locations, func(l config.VolumeLocation) bool {
				return l.RootID == w.RootID && l.Directory == w.LocationDirectory
			})
		})
		if !mounted {
			return nil, errWatch
		}
		f, found := catalog.lookup(w.VolumeID, w.RootID)
		if !found {
			if allowOffline {
				continue
			}
			return nil, errWatch
		}
		if !f.Watchable {
			return nil, errWatch
		}
		parent := f.definition(w.LocationDirectory)
		prefix := path.Join(w.LocationDirectory, w.Directory)
		if prefix == "." {
			prefix = ""
		}
		if !safeWatchDirectory(prefix) {
			return nil, errWatch
		}
		if static, ok := configuredRoot(base, w.RootID); ok {
			// Legacy mounts and their workers are independent of web-managed watches.
			if !slices.Contains(base.Administration.StorageWatches.Roots, w.RootID) || static.SMB == nil || static.SMB.Prefix != "" || static.SMB.Share != f.Path || !static.ReadOnly {
				return nil, errWatch
			}
			parent = static
		}
		for _, prior := range plans {
			if strings.EqualFold(prior.share, f.Path) && folderOverlap(prior.prefix, prefix) {
				return nil, errWatch
			}
		}
		key := config.KeyHash(f.Volume + "\x00" + f.Path + "\x00" + prefix)[:32]
		plan := watchPlan{StorageWatch: w, share: f.Path, prefix: prefix, id: parent.ID, target: "/srv/nfm-watches/" + key}
		if prefix != parent.SMB.Prefix {
			plan.id = "watch-" + key
			plan.parent = parent.ID
		}
		plans = append(plans, plan)
	}
	return plans, nil
}

func folderOverlap(a, b string) bool {
	a, b = strings.ToLower(a), strings.ToLower(b)
	return a == "" || b == "" || a == b || strings.HasPrefix(a, b+"/") || strings.HasPrefix(b, a+"/")
}

func (s *Server) checkWatchAccess(ctx context.Context, auth requestAuth, catalog volumeCatalog, previous, next config.Settings) error {
	plans, err := s.watchPlans(next, catalog, reflect.DeepEqual(previous.StorageWatches, next.StorageWatches))
	if err != nil {
		return err
	}
	for _, w := range plans {
		if slices.ContainsFunc(previous.StorageWatches, func(v config.StorageWatch) bool { return reflect.DeepEqual(v, w.StorageWatch) }) {
			continue
		}
		// Only the signed-in NAS administrator can verify a new directory via SMB.
		if auth.token == "" || auth.clientID != "" || !s.settingsUser(auth.name) {
			return os.ErrPermission
		}
		root, release, err := s.folderRoot(ctx, auth, catalog, w.VolumeID, w.RootID)
		if err != nil {
			return err
		}
		err = checkFolder(root, w.prefix)
		if err == nil && w.MediaDirectory != "" {
			err = checkFolder(root, path.Join(w.prefix, w.MediaDirectory))
		}
		if w.Media {
			for _, rule := range w.MediaRules {
				if err == nil {
					err = checkFolder(root, path.Join(w.prefix, w.MediaDirectory, rule.Directory))
				}
			}
		}
		release()
		if err != nil {
			return err
		}
	}
	return nil
}

// The host binds exactly the selected directory at a path derived from the
// authoritative DSM share and its real prefix. An empty mountpoint is not a bind.
func mountedAccess(target string, binds map[string]bool) (readable, writable bool) {
	rw, ok := binds[target]
	if !ok {
		return false, false
	}
	info, err := os.Lstat(target)
	if err != nil || !info.IsDir() {
		return false, false
	}
	return syscall.Access(target, 5) == nil, rw && syscall.Access(target, 3) == nil
}

func watchBindings() (map[string]bool, bool) {
	data, err := os.ReadFile("/proc/self/mountinfo")
	if err != nil {
		return nil, false
	}
	return parseWatchBindings(string(data)), true
}
func parseWatchBindings(data string) map[string]bool {
	binds := map[string]bool{}
	for _, line := range strings.Split(data, "\n") {
		f := strings.Fields(line)
		if len(f) > 6 && strings.HasPrefix(f[4], "/srv/nfm-watches/") && len(path.Base(f[4])) == 32 {
			binds[f[4]] = slices.Contains(strings.Split(f[5], ","), "rw")
		}
	}
	return binds
}

type watchStatus struct {
	target         string
	Binding        string `json:"binding,omitempty"`
	FinalizeReason string `json:"finalize_reason,omitempty"`
	MediaState     string `json:"media_state,omitempty"`
	MediaReason    string `json:"media_reason,omitempty"`
	WatchCount     int    `json:"watch_count"`
	WatchLimit     int    `json:"watch_limit"`
	Previous       int    `json:"previous_count,omitempty"`
	Waiting        int    `json:"waiting_directories,omitempty"`
	Checked        int    `json:"checked,omitempty"`
	Restored       int    `json:"restored,omitempty"`
	Elapsed        int64  `json:"elapsed_ms,omitempty"`
	Recheck        bool   `json:"recheck_pending,omitempty"`
	Yield          string `json:"yield_reason,omitempty"`

	config.StorageWatch
	ActiveJobs     bool   `json:"active_jobs"`
	ActiveFinalize bool   `json:"active_finalize"`
	MediaReadable  bool   `json:"media_readable"`
	ActiveMedia    bool   `json:"active_media"`
	ResolvedID     string `json:"resolved_id"`
}

func applyStorageWatches(c *config.Config, plans []watchPlan, probe func(string) (bool, bool)) ([]watchStatus, error) {
	if len(plans) == 0 {
		return nil, nil
	}
	policy := c.Administration.StorageWatches
	if c.FileMonitoring == nil {
		c.FileMonitoring = &config.FileMonitoring{}
		c.FileMonitoring.Defaults()
	}
	var statuses []watchStatus
	for _, w := range plans {
		var read, write bool
		if w.Media || w.Finalize {
			read, write = probe(w.target)
		}
		status := watchStatus{target: w.target, StorageWatch: w.StorageWatch, ResolvedID: w.id, ActiveJobs: w.Jobs, ActiveFinalize: w.Finalize && read && write, MediaReadable: w.Media && read, ActiveMedia: w.Media && read && !w.DisableMonitoring}
		statuses = append(statuses, status)
		if w.parent != "" {
			parent, ok := configuredRoot(*c, w.parent)
			if !ok || !parent.ReadOnly || parent.SMB == nil || parent.SMB.Share != w.share {
				return nil, errWatch
			}
			c.Roots = append(c.Roots, config.Root{ID: w.id, Label: path.Join(w.share, w.prefix), Backend: "nas_smb", WatchParent: w.parent, ReadOnly: true, SMB: &config.SMBRoot{Share: w.share, Prefix: w.prefix}})
		}
		idx := slices.IndexFunc(c.Roots, func(r config.Root) bool { return r.ID == w.id })
		if idx < 0 || !c.Roots[idx].ReadOnly || c.Roots[idx].SMB == nil || c.Roots[idx].SMB.Share != w.share || c.Roots[idx].SMB.Prefix != w.prefix {
			return nil, errWatch
		}
		c.Roots[idx].ReadOnly = !(status.ActiveJobs || status.ActiveFinalize || status.MediaReadable && (!w.DisableHEIF || !w.DisableEncoding))
		// Only opt-in WebDAV endpoints publish DSM share-relative mappings.
		for i := range c.ClientDiscovery.WebDAV {
			e := &c.ClientDiscovery.WebDAV[i]
			if e.SharesAtRoot && !slices.ContainsFunc(e.Roots, func(r config.ClientWebDAVRoot) bool { return r.RootID == w.id }) {
				e.Roots = append(e.Roots, config.ClientWebDAVRoot{RootID: w.id, Path: path.Join(w.share, w.prefix)})
			}
		}
		perms := []string{"list", "read"}
		if status.ActiveJobs {
			perms = append(perms, "jobs", "copy", "delete", "move")
		}
		if status.ActiveFinalize {
			perms = append(perms, "upload")
			c.UploadDelegations = append(c.UploadDelegations, config.UploadDelegation{RootID: w.id, Path: w.target})
			if c.UploadEvents != nil && !slices.Contains(c.UploadEvents.RootIDs, w.id) {
				c.UploadEvents.RootIDs = append(c.UploadEvents.RootIDs, w.id)
			}
		}
		c.NAS.Rules = append(c.NAS.Rules, config.NASRule{Users: c.Administration.Users, Groups: policy.Groups, Grants: []config.Grant{{RootID: w.id, Permissions: perms}}})
		monitors := c.FileMonitoring
		i := slices.IndexFunc(monitors.Roots, func(m config.MonitorRoot) bool { return m.RootID == w.id })
		if i < 0 {
			i = len(monitors.Roots)
			monitors.Roots = append(monitors.Roots, config.MonitorRoot{RootID: w.id, OnDemand: true})
		}
		mon := &monitors.Roots[i]
		if !mon.OnDemand || len(mon.WatchDirectories) > 0 {
			return nil, errWatch
		}
		if mon.VideoRegistration == nil {
			mon.VideoRegistration = &config.VideoRegistration{}
		}
		if status.MediaReadable {
			mon.ManagedWatch = true
			if status.ActiveMedia {
				mon.VideoRegistration.ManagedPrefix = path.Clean(w.MediaDirectory)
			}
			if len(c.Administration.Users) > 0 {
				c.NAS.Rules = append(c.NAS.Rules, config.NASRule{Users: c.Administration.Users, Grants: []config.Grant{{RootID: w.id, Permissions: []string{"read", config.VideoManage}}}})
			}
			if status.ActiveMedia {
				mon.WatchDirectories = []config.WatchDirectory{{Prefix: path.Clean(w.MediaDirectory), Within: w.MediaDirectory != "", Path: w.target}}
			}
		}
		if c.VideoSharing != nil && !slices.Contains(c.VideoSharing.RootIDs, w.id) {
			c.VideoSharing.RootIDs = append(c.VideoSharing.RootIDs, w.id)
		}
	}
	return statuses, c.Validate()
}

func (s *Server) watchTemplateTarget(id string) bool {
	return strings.HasPrefix(id, folderPrefix) || strings.HasPrefix(id, "watch-") ||
		(s.baseConfig.Administration != nil && s.baseConfig.Administration.StorageWatches != nil && slices.Contains(s.baseConfig.Administration.StorageWatches.Roots, id))
}

func (s *Server) resolveStorage(saved config.Settings, catalog volumeCatalog, allowOffline bool, probe func(string) (bool, bool)) (config.Config, []string, []watchStatus, error) {
	defaults := config.DefaultRecordingSuffixes()
	if saved.RecordingSuffixes != nil {
		defaults = *saved.RecordingSuffixes
	}
	if err := config.ValidateRecordingSuffixes(defaults); err != nil {
		return config.Config{}, nil, nil, err
	}
	// A dynamic root does not exist before mount resolution. Keep its dormant
	// settings when a share is offline, without activating any directory.
	early := saved
	early.Registration = map[string]config.VideoRegistration{}
	early.MediaProfiles = map[string]config.MediaEncodingProfile{}
	early.Dispatch = map[string]string{}
	for id, v := range saved.Dispatch {
		if s.baseConfig.FileMonitoring.AutomaticMediaFor(id) != nil || !s.watchTemplateTarget(id) {
			early.Dispatch[id] = v
		}
	}
	for id, v := range saved.MediaProfiles {
		if s.baseConfig.FileMonitoring.AutomaticMediaFor(id) != nil || !s.watchTemplateTarget(id) {
			early.MediaProfiles[id] = v
		}
	}
	for id, rule := range saved.Registration {
		if s.watchTemplateTarget(id) {
			continue
		}
		early.Registration[id] = rule
	}
	c, web, err := s.applyVolumeSettings(early, catalog, allowOffline)
	if err != nil {
		return config.Config{}, nil, nil, err
	}
	plans, err := s.watchPlans(saved, catalog, allowOffline)
	if err != nil {
		return config.Config{}, nil, nil, err
	}
	statuses, err := applyStorageWatches(&c, plans, probe)
	if err != nil {
		return c, web, statuses, err
	}
	if q := saved.WatchBudgets; q != nil {
		if q.Root < 1 || q.Total < 1 || q.Root > config.MaxWatchDirectories || q.Total > config.MaxTotalWatchDirectories {
			return c, web, statuses, errWatch
		}
		if c.FileMonitoring != nil {
			c.FileMonitoring.MaxDirectories = q.Root
			c.FileMonitoring.MaxTotalDirectories = q.Total
		}
	}
	for _, status := range statuses {
		if !status.ActiveMedia {
			continue
		}
		id := status.ResolvedID
		rule := c.FileMonitoring.VideoRegistrationFor(id)
		prefix := rule.ManagedPrefix
		if m := c.MediaVerification; !status.DisableEncoding && m != nil && m.WatchTemplate != nil && slices.ContainsFunc(m.Workers, func(w config.MediaVerificationWorker) bool { return w.FollowMediaWatches }) {
			r := *m.WatchTemplate
			r.Directory = prefix
			if v, ok := saved.Dispatch[id]; ok {
				if v != "manual" && v != "automatic" {
					return config.Config{}, nil, nil, errWatch
				}
				r.Dispatch = v
			}
			if v, ok := saved.MediaProfiles[id]; ok {
				r.Profile = v
			}
			for i := range c.FileMonitoring.Roots {
				if c.FileMonitoring.Roots[i].RootID == id {
					c.FileMonitoring.Roots[i].AutomaticMedia = &r
				}
			}
		}
		override, explicit := saved.Registration[id]
		if explicit {
			*rule = override
			rule.ManagedPrefix = prefix
		}
		// Managed watches share a single filename policy. Legacy per-root
		// suffixes stay readable but cannot mask changes to the global list.
		rule.InheritSuffixes = true
		rule.OutputSuffixes = slices.Clone(defaults)
		// A narrower watch suspends out-of-scope pairs. Never broaden it to
		// keep an old rule alive, and never mutate administrator settings.
		within := func(pair config.VideoOutputDirectory) bool {
			return rule.Managed(path.Join(pair.SourceDirectory, "probe")) && rule.Managed(path.Join(pair.OutputDirectory, "probe"))
		}
		pairs := slices.Clone(rule.AutomaticReplacements)
		rule.AutomaticReplacements = slices.DeleteFunc(pairs, func(pair config.VideoOutputDirectory) bool { return !within(pair) })
		// Manual matching rules never authorize automatic replacement.
	}
	if err := c.ApplyMediaFilters(saved.MediaFilters); err != nil {
		return c, web, statuses, err
	}
	return c, web, statuses, c.Validate()
}
