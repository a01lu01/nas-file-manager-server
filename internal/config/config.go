package config

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"maps"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

type Config struct {
	Webhooks          []Webhook          `json:"webhooks,omitempty"`
	ClientDiscovery   *ClientDiscovery   `json:"client_discovery,omitempty"`
	ListenAddress     string             `json:"listen_address"`
	DataDirectory     string             `json:"data_directory"`
	ConcurrentJobs    int                `json:"concurrent_jobs"`
	MaxQueuedJobs     int                `json:"max_queued_jobs"`
	MaxUploadBytes    int64              `json:"max_upload_bytes"`
	MaxActiveUploads  int                `json:"max_active_uploads"`
	Roots             []Root             `json:"roots"`
	Volumes           []Volume           `json:"volumes,omitempty"`
	Galleries         []Gallery          `json:"galleries,omitempty"`
	Principals        []Principal        `json:"principals"`
	NAS               *NAS               `json:"nas,omitempty"`
	ShareBaseURL      string             `json:"share_base_url,omitempty"`
	PublicURL         string             `json:"public_url,omitempty"`
	TrustedOrigins    []string           `json:"trusted_origins,omitempty"`
	UploadDelegations []UploadDelegation `json:"upload_delegations,omitempty"`
	UploadEvents      *UploadEvents      `json:"upload_events,omitempty"`
	FileMonitoring    *FileMonitoring    `json:"file_monitoring,omitempty"`
	MediaVerification *MediaVerification `json:"media_verification,omitempty"`
	VideoSharing      *VideoSharing      `json:"video_sharing,omitempty"`
	ShareUnfurl       *ShareUnfurl       `json:"share_unfurl,omitempty"`
	Administration    *Administration    `json:"administration,omitempty"`
	SMTP              *SMTP              `json:"smtp,omitempty"`
}

type MonitorRoot struct {
	ManagedWatch      bool               `json:"-"`
	RootID            string             `json:"root_id"`
	Path              string             `json:"path"`
	OnDemand          bool               `json:"on_demand,omitempty"`
	WatchDirectories  []WatchDirectory   `json:"watch_directories,omitempty"`
	VideoRegistration *VideoRegistration `json:"video_registration,omitempty"`
	AutomaticMedia    *AutomaticMedia    `json:"automatic_media,omitempty"`
}

// WatchDirectory maps a read-only container mount to a relative SMB directory.
type WatchDirectory struct {
	Within bool   `json:"-"` // Prefix starts inside the managed bind.
	Prefix string `json:"prefix"`
	Path   string `json:"path"`
}

const (
	DefaultWatchDirectories      = 16384
	DefaultTotalWatchDirectories = 65536
	MaxWatchDirectories          = 32768
	MaxTotalWatchDirectories     = 98304
	RecommendedSystemWatches     = 131072
)

type FileMonitoring struct {
	Roots               []MonitorRoot `json:"roots"`
	MaxTotalDirectories int           `json:"max_total_directories,omitempty"`
	MaxDirectories      int           `json:"max_directories"`
	MaxPending          int           `json:"max_pending"`
	MaxCandidates       int           `json:"max_candidates"`
	MaxChanges          int           `json:"max_changes"`
	ChangeRetentionDays int           `json:"change_retention_days"`
	ScanEntryBudget     int           `json:"scan_entry_budget"`
	QuietSeconds        int           `json:"quiet_seconds"`
}

func (p *FileMonitoring) Defaults() {
	if p.MaxTotalDirectories == 0 {
		p.MaxTotalDirectories = DefaultTotalWatchDirectories
	}
	if p.MaxDirectories == 0 {
		p.MaxDirectories = DefaultWatchDirectories
	}
	if p.MaxPending == 0 {
		p.MaxPending = 512
	}
	if p.MaxCandidates == 0 {
		p.MaxCandidates = 10000
	}
	if p.MaxChanges == 0 {
		p.MaxChanges = 10000
	}
	if p.ChangeRetentionDays == 0 {
		p.ChangeRetentionDays = 7
	}
	if p.ScanEntryBudget == 0 {
		p.ScanEntryBudget = 5000
	}
	if p.QuietSeconds == 0 {
		p.QuietSeconds = 5
	}
}

type UploadEvents struct {
	RootIDs       []string `json:"root_ids"`
	MaxRecords    int      `json:"max_records"`
	RetentionDays int      `json:"retention_days"`
}

type UploadDelegation struct {
	RootID string `json:"root_id"`
	Path   string `json:"path"`
}

type NAS struct {
	Platform          string    `json:"platform,omitempty"`
	Server            string    `json:"server"`
	IdentityDirectory string    `json:"identity_directory"`
	SessionMinutes    int       `json:"session_minutes"`
	MaxSessions       int       `json:"max_sessions"`
	MaxConnections    int       `json:"max_connections"`
	Rules             []NASRule `json:"rules"`
}

type NASRule struct {
	Users  []string `json:"users,omitempty"`
	Groups []string `json:"groups,omitempty"`
	Grants []Grant  `json:"grants"`
}

type SMBRoot struct {
	Share  string `json:"share"`
	Prefix string `json:"prefix,omitempty"`
}

type Root struct {
	ID          string   `json:"id"`
	Label       string   `json:"label,omitempty"`
	Path        string   `json:"path"`
	Backend     string   `json:"backend"`
	ReadOnly    bool     `json:"read_only"`
	WatchParent string   `json:"-"`
	SMB         *SMBRoot `json:"smb,omitempty"`
}

type Grant struct {
	RootID      string   `json:"root_id"`
	Permissions []string `json:"permissions"`
}

type Principal struct {
	ShowMounts        bool     `json:"-"` // Runtime-only visibility for managed application keys.
	AccountOperations []string `json:"-"` // 运行时注入的受管应用账号管理权限。
	NASStatusRead     bool     `json:"nas_status_read,omitempty"`
	ID                string   `json:"id"`
	Kind              string   `json:"kind"`
	KeySHA256         string   `json:"key_sha256"`
	Enabled           bool     `json:"enabled"`
	Grants            []Grant  `json:"grants"`
}

func (c Config) Snapshot() Config {
	copy := c
	if c.SMTP != nil {
		copy.SMTP = new(*c.SMTP)
	}
	copy.Webhooks = slices.Clone(c.Webhooks)
	for i, w := range c.Webhooks {
		copy.Webhooks[i].Roots = slices.Clone(w.Roots)
		copy.Webhooks[i].Events = slices.Clone(w.Events)
	}
	copy.TrustedOrigins = slices.Clone(c.TrustedOrigins)
	copy.ClientDiscovery = c.ClientDiscovery.snapshot()
	copy.Roots = slices.Clone(c.Roots)
	for i := range copy.Roots {
		if c.Roots[i].SMB != nil {
			root := *c.Roots[i].SMB
			copy.Roots[i].SMB = &root
		}
	}
	if c.Administration != nil {
		policy := *c.Administration
		policy.Users = slices.Clone(policy.Users)
		if policy.StorageWatches != nil {
			scope := *policy.StorageWatches
			scope.Groups = slices.Clone(scope.Groups)
			scope.Roots = slices.Clone(scope.Roots)
			policy.StorageWatches = &scope
		}
		policy.MonitorMounts = slices.Clone(policy.MonitorMounts)
		if manager := policy.Accounts; manager != nil {
			accounts := *manager
			accounts.ProtectedUsers = slices.Clone(accounts.ProtectedUsers)
			accounts.Groups = slices.Clone(accounts.Groups)
			accounts.ExcludedGroups = slices.Clone(accounts.ExcludedGroups)
			accounts.Shares = slices.Clone(accounts.Shares)
			accounts.ACLRoots = maps.Clone(accounts.ACLRoots)
			accounts.Applications = make(map[string][]string, len(manager.Applications))
			for id, rights := range manager.Applications {
				accounts.Applications[id] = slices.Clone(rights)
			}
			if manager.WelcomeMail != nil {
				welcome := *manager.WelcomeMail
				accounts.WelcomeMail = &welcome
			}
			policy.Accounts = &accounts
		}
		copy.Administration = &policy
	}
	copy.Galleries = slices.Clone(c.Galleries)
	copy.Volumes = slices.Clone(c.Volumes)
	for i := range copy.Volumes {
		copy.Volumes[i].Locations = slices.Clone(c.Volumes[i].Locations)
	}
	copy.Principals = slices.Clone(c.Principals)
	copy.UploadDelegations = slices.Clone(c.UploadDelegations)
	if c.FileMonitoring != nil {
		policy := *c.FileMonitoring
		policy.Roots = slices.Clone(policy.Roots)
		for i := range policy.Roots {
			policy.Roots[i].WatchDirectories = slices.Clone(policy.Roots[i].WatchDirectories)
			if registration := policy.Roots[i].VideoRegistration; registration != nil {
				snapshot := *registration
				snapshot.OutputSuffixes = slices.Clone(registration.OutputSuffixes)
				snapshot.OutputDirectories = slices.Clone(registration.OutputDirectories)
				snapshot.AutomaticReplacements = slices.Clone(registration.AutomaticReplacements)
				policy.Roots[i].VideoRegistration = &snapshot
			}
			if automatic := policy.Roots[i].AutomaticMedia; automatic != nil {
				snapshot := *automatic
				policy.Roots[i].AutomaticMedia = &snapshot
			}
		}
		copy.FileMonitoring = &policy
	}
	if c.MediaVerification != nil {
		policy := *c.MediaVerification
		if policy.OutputStorage != nil {
			storage := *policy.OutputStorage
			policy.OutputStorage = &storage
		}
		policy.Workers = slices.Clone(policy.Workers)
		for index := range policy.Workers {
			policy.Workers[index].RootIDs = slices.Clone(policy.Workers[index].RootIDs)
		}
		copy.MediaVerification = &policy
	}
	if c.ShareUnfurl != nil {
		policy := *c.ShareUnfurl
		if policy.Slack != nil {
			slack := *policy.Slack
			policy.Slack = &slack
		}
		if policy.Teams != nil {
			teams := *policy.Teams
			policy.Teams = &teams
		}
		copy.ShareUnfurl = &policy
	}
	if c.VideoSharing != nil {
		policy := *c.VideoSharing
		policy.RootIDs = slices.Clone(policy.RootIDs)
		copy.VideoSharing = &policy
	}
	if c.UploadEvents != nil {
		events := *c.UploadEvents
		events.RootIDs = slices.Clone(events.RootIDs)
		copy.UploadEvents = &events
	}
	for i := range copy.Principals {
		copy.Principals[i].AccountOperations = slices.Clone(c.Principals[i].AccountOperations)
		copy.Principals[i].Grants = slices.Clone(c.Principals[i].Grants)
		for j := range copy.Principals[i].Grants {
			copy.Principals[i].Grants[j].Permissions = slices.Clone(c.Principals[i].Grants[j].Permissions)
		}
	}
	if c.NAS != nil {
		nas := *c.NAS
		nas.Rules = slices.Clone(c.NAS.Rules)
		for i := range nas.Rules {
			nas.Rules[i].Users = slices.Clone(nas.Rules[i].Users)
			nas.Rules[i].Groups = slices.Clone(nas.Rules[i].Groups)
			nas.Rules[i].Grants = slices.Clone(nas.Rules[i].Grants)
			for j := range nas.Rules[i].Grants {
				nas.Rules[i].Grants[j].Permissions = slices.Clone(nas.Rules[i].Grants[j].Permissions)
			}
		}
		copy.NAS = &nas
	}
	return copy
}

var validBasePath = regexp.MustCompile(`^/([a-zA-Z0-9_-]+/)*$`)

var validID = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,64}$`)

const VideoManage = "video_manage"

var rootPermissions = []string{
	"list", "read", "upload", "copy", "move", "delete", "jobs", "upload_finalize", "upload_cleanup", VideoManage, VideoShare, TrainingRead, TrainingProgress, "oa_direct", "oa_files",
}

func OrderedRootPermissions(granted map[string]bool) []string {
	var result []string
	for _, permission := range rootPermissions {
		if granted[permission] {
			result = append(result, permission)
		}
	}
	return result
}

func ValidID(id string) bool { return validID.MatchString(id) }

func KeyHash(key string) string {
	sum := sha256.Sum256([]byte(key))
	return hex.EncodeToString(sum[:])
}

func Load(path string) (Config, error) {
	f, err := os.Open(path)
	if err != nil {
		return Config{}, errors.New("config_unreadable")
	}
	defer f.Close()
	return Decode(f)
}

func Decode(r io.Reader) (Config, error) {
	c := Config{ListenAddress: "127.0.0.1:8787", ConcurrentJobs: 1,
		MaxQueuedJobs: 1000, MaxUploadBytes: 64 << 30, MaxActiveUploads: 128}
	d := json.NewDecoder(io.LimitReader(r, 1<<20))
	d.DisallowUnknownFields()
	if err := d.Decode(&c); err != nil {
		return Config{}, errors.New("config_invalid_json")
	}
	if err := d.Decode(new(any)); err != io.EOF {
		return Config{}, errors.New("config_trailing_data")
	}
	if c.UploadEvents != nil {
		if c.UploadEvents.MaxRecords == 0 {
			c.UploadEvents.MaxRecords = 10000
		}
		if c.UploadEvents.RetentionDays == 0 {
			c.UploadEvents.RetentionDays = 7
		}
	}
	if c.FileMonitoring != nil {
		c.FileMonitoring.Defaults()
	}
	return c, c.Validate()
}

func (c Config) Validate() error {
	if !validHooks(c.Webhooks) {
		return errors.New("config_invalid_webhooks")
	}
	if c.SMTP != nil {
		if err := c.SMTP.validate(); err != nil {
			return err
		}
	}
	if c.PublicURL != "" {
		u, err := url.Parse(c.PublicURL)
		if err != nil || u.User != nil || u.Host == "" || u.RawQuery != "" || u.Fragment != "" || u.RawPath != "" || u.Path != "" && !validBasePath.MatchString(u.Path) || u.Scheme != "https" && !(u.Scheme == "http" && (u.Hostname() == "127.0.0.1" || u.Hostname() == "localhost" || u.Hostname() == "::1")) {
			return errors.New("config_invalid_public_url")
		}
	}
	for _, origin := range c.TrustedOrigins {
		if !validTrustedOrigin(origin) {
			return errors.New("config_invalid_trusted_origins")
		}
	}
	if err := c.validateShareBaseURL(); err != nil {
		return err
	}
	if _, _, err := net.SplitHostPort(c.ListenAddress); err != nil {
		return errors.New("config_invalid_listen_address")
	}
	if !filepath.IsAbs(c.DataDirectory) || c.ConcurrentJobs < 1 || c.ConcurrentJobs > 4 ||
		c.MaxQueuedJobs < 1 || c.MaxQueuedJobs > 10000 || c.MaxUploadBytes < 1 || c.MaxActiveUploads < 1 || c.MaxActiveUploads > 1000 {
		return errors.New("config_invalid_limits")
	}
	rootIDs := map[string]bool{}
	nasRoots := map[string]bool{}
	var smbRoots []Root
	paths := map[string]bool{}
	for _, root := range c.Roots {
		if root.Backend == "nas_smb" {
			if !ValidID(root.ID) || rootIDs[root.ID] || c.NAS == nil || root.SMB == nil || root.SMB.Share == "" || strings.ContainsAny(root.SMB.Share, "/\\\x00") || root.Path != "" || !validPrefix(root.SMB.Prefix) {
				return errors.New("config_invalid_nas_root")
			}
			rootIDs[root.ID] = true
			nasRoots[root.ID] = true
			for _, previous := range smbRoots {
				if previous.ID == root.WatchParent && previous.ReadOnly && root.WatchParent != "" &&
					strings.EqualFold(previous.SMB.Share, root.SMB.Share) && withinPrefix(previous.SMB.Prefix, root.SMB.Prefix) &&
					!strings.EqualFold(previous.SMB.Prefix, root.SMB.Prefix) {
					continue // Only a runtime-generated narrower watch may sit below a read-only view.
				}
				if strings.EqualFold(previous.SMB.Share, root.SMB.Share) && (withinPrefix(previous.SMB.Prefix, root.SMB.Prefix) || withinPrefix(root.SMB.Prefix, previous.SMB.Prefix)) {
					return errors.New("config_overlapping_roots")
				}
			}
			smbRoots = append(smbRoots, root)
			continue
		}
		path := filepath.Clean(root.Path)
		if !ValidID(root.ID) || rootIDs[root.ID] || paths[path] ||
			!filepath.IsAbs(path) || path == "/" || root.Backend != "delegated_local" || root.SMB != nil {
			return errors.New("config_invalid_root")
		}
		if within(path, c.DataDirectory) || within(c.DataDirectory, path) {
			return errors.New("config_data_root_overlap")
		}
		for previous := range paths {
			if within(previous, path) || within(path, previous) {
				return errors.New("config_overlapping_roots")
			}
		}
		rootIDs[root.ID], paths[path] = true, true
	}
	if err := c.validateClientDiscovery(nasRoots); err != nil {
		return err
	}
	if err := validateGalleries(c.Galleries, rootIDs); err != nil {
		return err
	}
	if err := c.validateAdministration(nasRoots); err != nil {
		return err
	}
	if err := validateVolumes(c.Volumes, rootIDs); err != nil {
		return err
	}
	if c.NAS != nil {
		if c.NAS.Platform != "" && c.NAS.Platform != "dsm" && c.NAS.Platform != "ugos" {
			return errors.New("config_invalid_nas_platform")
		}
		if c.NAS.Platform == "ugos" && c.Administration != nil && c.Administration.Accounts != nil {
			return errors.New("config_ugos_dsm_accounts_unsupported")
		}
		if _, _, err := net.SplitHostPort(c.NAS.Server); err != nil || c.PublicURL == "" || !filepath.IsAbs(c.NAS.IdentityDirectory) || c.NAS.SessionMinutes < 5 || c.NAS.SessionMinutes > 480 || c.NAS.MaxSessions < 1 || c.NAS.MaxSessions > 128 || c.NAS.MaxConnections < 1 || c.NAS.MaxConnections > 16 {
			return errors.New("config_invalid_nas_limits")
		}
		for _, rule := range c.NAS.Rules {
			if len(rule.Users)+len(rule.Groups) == 0 || len(rule.Grants) == 0 {
				return errors.New("config_invalid_nas_rule")
			}
			for _, subject := range append(slices.Clone(rule.Users), rule.Groups...) {
				if strings.TrimSpace(subject) == "" || strings.ContainsAny(subject, "\x00\r\n") {
					return errors.New("config_invalid_nas_rule")
				}
			}
			for _, grant := range rule.Grants {
				if !nasRoots[grant.RootID] || len(grant.Permissions) == 0 {
					return errors.New("config_invalid_nas_rule")
				}
				for _, permission := range grant.Permissions {
					if !slices.Contains(rootPermissions, permission) || permission == TrainingRead || permission == TrainingProgress || permission == "oa_direct" || permission == "oa_files" {
						return errors.New("config_invalid_nas_rule")
					}
				}
			}
		}
	}
	if c.UploadEvents != nil {
		policy := c.UploadEvents
		if len(policy.RootIDs) == 0 || policy.MaxRecords < 1 || policy.MaxRecords > 100000 || policy.RetentionDays < 1 || policy.RetentionDays > 365 {
			return errors.New("config_invalid_upload_events")
		}
		seen := map[string]bool{}
		for _, id := range policy.RootIDs {
			if !rootIDs[id] || seen[id] {
				return errors.New("config_invalid_upload_events")
			}
			seen[id] = true
			for _, root := range c.Roots {
				if root.ID == id && root.ReadOnly {
					return errors.New("config_invalid_upload_events")
				}
			}
		}
	}
	principalIDs := map[string]bool{}
	if c.FileMonitoring != nil {
		policy := c.FileMonitoring
		if policy.MaxTotalDirectories < 0 || policy.MaxTotalDirectories > MaxTotalWatchDirectories || len(policy.Roots) == 0 || policy.MaxDirectories < 1 || policy.MaxDirectories > MaxWatchDirectories || policy.MaxPending < 1 || policy.MaxPending > 10000 || policy.MaxCandidates < 1 || policy.MaxCandidates > 100000 || policy.MaxChanges < 1 || policy.MaxChanges > 100000 || policy.ChangeRetentionDays < 1 || policy.ChangeRetentionDays > 365 || policy.ScanEntryBudget < 1 || policy.ScanEntryBudget > 100000 || policy.QuietSeconds < 1 || policy.QuietSeconds > 300 {
			return errors.New("config_invalid_file_monitoring")
		}
		seen := map[string]bool{}
		var locations []string
		for _, item := range policy.Roots {
			if !rootIDs[item.RootID] || seen[item.RootID] {
				return errors.New("config_invalid_file_monitoring")
			}
			if err := item.VideoRegistration.validate(); err != nil {
				return err
			}
			if err := c.validateAutomaticReplacements(item); err != nil {
				return err
			}
			seen[item.RootID] = true
			if item.OnDemand {
				if item.Path != "" || len(item.WatchDirectories) > min(16, policy.MaxDirectories) ||
					len(item.WatchDirectories) != 0 && (!nasRoots[item.RootID] || item.VideoRegistration == nil) {
					return errors.New("config_invalid_file_monitoring")
				}
				var prefixes []string
				for _, watch := range item.WatchDirectories {
					if !validVideoDirectory(watch.Prefix) || watch.Prefix == "." && (!item.ManagedWatch || len(item.WatchDirectories) != 1) {
						return errors.New("config_invalid_file_monitoring")
					}
					for _, previous := range prefixes {
						if withinPrefix(previous, watch.Prefix) || withinPrefix(watch.Prefix, previous) {
							return errors.New("config_overlapping_monitor_roots")
						}
					}
					prefixes = append(prefixes, watch.Prefix)
					location := filepath.Clean(watch.Path)
					for localRoot := range paths {
						if within(localRoot, location) || within(location, localRoot) {
							return errors.New("config_overlapping_monitor_roots")
						}
					}
					if err := addMonitorLocation(location, c.DataDirectory, &locations); err != nil {
						return err
					}
				}
				continue
			}
			if len(item.WatchDirectories) != 0 {
				return errors.New("config_invalid_file_monitoring")
			}
			location := filepath.Clean(item.Path)
			for _, root := range c.Roots {
				if root.ID == item.RootID && root.Backend == "delegated_local" && filepath.Clean(root.Path) != location {
					return errors.New("config_invalid_file_monitoring")
				}
			}
			if err := addMonitorLocation(location, c.DataDirectory, &locations); err != nil {
				return err
			}
		}
	}
	delegatedRoots := map[string]bool{}
	delegatedPaths := []string{}
	for _, delegation := range c.UploadDelegations {
		location := filepath.Clean(delegation.Path)
		if !nasRoots[delegation.RootID] || delegatedRoots[delegation.RootID] || !filepath.IsAbs(location) || location == "/" || within(location, c.DataDirectory) || within(c.DataDirectory, location) {
			return errors.New("config_invalid_upload_delegation")
		}
		for _, root := range c.Roots {
			if root.ID == delegation.RootID && root.ReadOnly {
				return errors.New("config_invalid_upload_delegation")
			}
		}
		for _, previous := range delegatedPaths {
			if within(previous, location) || within(location, previous) {
				return errors.New("config_overlapping_upload_delegations")
			}
		}
		for previous := range paths {
			if within(previous, location) || within(location, previous) {
				return errors.New("config_overlapping_upload_delegations")
			}
		}
		delegatedRoots[delegation.RootID] = true
		delegatedPaths = append(delegatedPaths, location)
	}
	for _, principal := range c.Principals {
		key, err := hex.DecodeString(principal.KeySHA256)
		if !ValidID(principal.ID) || c.NAS != nil && strings.HasPrefix(principal.ID, "nas-") || principalIDs[principal.ID] || err != nil || len(key) != 32 ||
			(principal.NASStatusRead && principal.Kind != "application") ||
			(principal.Kind != "administrator" && principal.Kind != "application" && principal.Kind != "worker") {
			return errors.New("config_invalid_principal")
		}
		principalIDs[principal.ID] = true
		granted := map[string]bool{}
		for _, grant := range principal.Grants {
			if !rootIDs[grant.RootID] || nasRoots[grant.RootID] || granted[grant.RootID] || len(grant.Permissions) == 0 {
				return errors.New("config_invalid_grant")
			}
			granted[grant.RootID] = true
			seen := map[string]bool{}
			for _, permission := range grant.Permissions {
				if !slices.Contains(rootPermissions, permission) || seen[permission] || permission == VideoManage && principal.Kind != "administrator" {
					return errors.New("config_invalid_permission")
				}
				seen[permission] = true
			}
			if (seen["oa_direct"] || seen["oa_files"]) && principal.Kind != "application" {
				return errors.New("config_invalid_application_grant")
			}
			if (seen[TrainingRead] || seen[TrainingProgress]) && (principal.Kind != "application" || !seen["list"] || !seen["read"] || !seen[TrainingRead]) {
				return errors.New("config_invalid_permission")
			}
		}
	}
	if err := c.validateVideoSharing(); err != nil {
		return err
	}
	if err := c.validateShareUnfurl(); err != nil {
		return err
	}
	return c.validateMediaVerification()
}

func addMonitorLocation(location, data string, locations *[]string) error {
	if !filepath.IsAbs(location) || location == "/" || within(location, data) || within(data, location) {
		return errors.New("config_invalid_file_monitoring")
	}
	for _, previous := range *locations {
		if within(previous, location) || within(location, previous) {
			return errors.New("config_overlapping_monitor_roots")
		}
	}
	*locations = append(*locations, location)
	return nil
}

func withinPrefix(parent, child string) bool {
	parent, child = strings.ToLower(parent), strings.ToLower(child)
	return parent == "" || child == parent || strings.HasPrefix(child, parent+"/")
}

func validPrefix(value string) bool {
	return value == "" || fs.ValidPath(value) && value != "." && len(value) <= 4096 && !strings.ContainsAny(value, "\\\x00")
}

// validTrustedOrigin 校验受信任来源是否为不含路径、查询串、凭据或通配符的合法 HTTP(S) Origin。
func validTrustedOrigin(origin string) bool {
	if origin == "" || strings.Contains(origin, "*") {
		return false
	}
	u, err := url.Parse(origin)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.User != nil || u.Host == "" || u.Hostname() == "" || u.Path != "" || u.RawPath != "" || u.RawQuery != "" || u.Fragment != "" {
		return false
	}
	return origin == u.Scheme+"://"+u.Host
}

func within(parent, child string) bool {
	rel, err := filepath.Rel(parent, child)
	return err == nil && rel != ".." && !filepath.IsAbs(rel) && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}
