package config

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

type Config struct {
	ListenAddress     string             `json:"listen_address"`
	DataDirectory     string             `json:"data_directory"`
	ConcurrentJobs    int                `json:"concurrent_jobs"`
	MaxQueuedJobs     int                `json:"max_queued_jobs"`
	MaxUploadBytes    int64              `json:"max_upload_bytes"`
	MaxActiveUploads  int                `json:"max_active_uploads"`
	Roots             []Root             `json:"roots"`
	Principals        []Principal        `json:"principals"`
	NAS               *NAS               `json:"nas,omitempty"`
	PublicURL         string             `json:"public_url,omitempty"`
	UploadDelegations []UploadDelegation `json:"upload_delegations,omitempty"`
	UploadEvents      *UploadEvents      `json:"upload_events,omitempty"`
	FileMonitoring    *FileMonitoring    `json:"file_monitoring,omitempty"`
}

type MonitorRoot struct {
	RootID string `json:"root_id"`
	Path   string `json:"path"`
}

type FileMonitoring struct {
	Roots               []MonitorRoot `json:"roots"`
	MaxDirectories      int           `json:"max_directories"`
	MaxPending          int           `json:"max_pending"`
	MaxCandidates       int           `json:"max_candidates"`
	MaxChanges          int           `json:"max_changes"`
	ChangeRetentionDays int           `json:"change_retention_days"`
	ScanEntryBudget     int           `json:"scan_entry_budget"`
	QuietSeconds        int           `json:"quiet_seconds"`
}

func (p *FileMonitoring) Defaults() {
	if p.MaxDirectories == 0 {
		p.MaxDirectories = 2048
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
	ID       string   `json:"id"`
	Label    string   `json:"label,omitempty"`
	Path     string   `json:"path"`
	Backend  string   `json:"backend"`
	ReadOnly bool     `json:"read_only"`
	SMB      *SMBRoot `json:"smb,omitempty"`
}

type Grant struct {
	RootID      string   `json:"root_id"`
	Permissions []string `json:"permissions"`
}

type Principal struct {
	ID        string  `json:"id"`
	Kind      string  `json:"kind"`
	KeySHA256 string  `json:"key_sha256"`
	Enabled   bool    `json:"enabled"`
	Grants    []Grant `json:"grants"`
}

func (c Config) Snapshot() Config {
	copy := c
	copy.Roots = slices.Clone(c.Roots)
	for i := range copy.Roots {
		if c.Roots[i].SMB != nil {
			root := *c.Roots[i].SMB
			copy.Roots[i].SMB = &root
		}
	}
	copy.Principals = slices.Clone(c.Principals)
	copy.UploadDelegations = slices.Clone(c.UploadDelegations)
	if c.FileMonitoring != nil {
		policy := *c.FileMonitoring
		policy.Roots = slices.Clone(policy.Roots)
		copy.FileMonitoring = &policy
	}
	if c.UploadEvents != nil {
		events := *c.UploadEvents
		events.RootIDs = slices.Clone(events.RootIDs)
		copy.UploadEvents = &events
	}
	for i := range copy.Principals {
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

var permissions = map[string]bool{
	"list": true, "read": true, "upload": true, "delete": true,
	"copy": true, "jobs": true,
	"upload_finalize": true, "upload_cleanup": true,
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
	if c.PublicURL != "" {
		u, err := url.Parse(c.PublicURL)
		if err != nil || u.User != nil || u.Host == "" || u.RawQuery != "" || u.Fragment != "" || u.RawPath != "" || u.Path != "" && !validBasePath.MatchString(u.Path) || u.Scheme != "https" && !(u.Scheme == "http" && (u.Hostname() == "127.0.0.1" || u.Hostname() == "localhost" || u.Hostname() == "::1")) {
			return errors.New("config_invalid_public_url")
		}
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
	var smbRoots []SMBRoot
	paths := map[string]bool{}
	for _, root := range c.Roots {
		if root.Backend == "nas_smb" {
			if !ValidID(root.ID) || rootIDs[root.ID] || c.NAS == nil || root.SMB == nil || root.SMB.Share == "" || strings.ContainsAny(root.SMB.Share, "/\\\x00") || root.Path != "" || !validPrefix(root.SMB.Prefix) {
				return errors.New("config_invalid_nas_root")
			}
			rootIDs[root.ID] = true
			nasRoots[root.ID] = true
			for _, previous := range smbRoots {
				if strings.EqualFold(previous.Share, root.SMB.Share) && (withinPrefix(previous.Prefix, root.SMB.Prefix) || withinPrefix(root.SMB.Prefix, previous.Prefix)) {
					return errors.New("config_overlapping_roots")
				}
			}
			smbRoots = append(smbRoots, *root.SMB)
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
	if c.NAS != nil {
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
					if !permissions[permission] {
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
		if len(policy.Roots) == 0 || policy.MaxDirectories < 1 || policy.MaxDirectories > 10000 || policy.MaxPending < 1 || policy.MaxPending > 10000 || policy.MaxCandidates < 1 || policy.MaxCandidates > 100000 || policy.MaxChanges < 1 || policy.MaxChanges > 100000 || policy.ChangeRetentionDays < 1 || policy.ChangeRetentionDays > 365 || policy.ScanEntryBudget < 1 || policy.ScanEntryBudget > 100000 || policy.QuietSeconds < 1 || policy.QuietSeconds > 300 {
			return errors.New("config_invalid_file_monitoring")
		}
		seen := map[string]bool{}
		var locations []string
		for _, item := range policy.Roots {
			location := filepath.Clean(item.Path)
			if !rootIDs[item.RootID] || seen[item.RootID] || !filepath.IsAbs(location) || location == "/" || within(location, c.DataDirectory) || within(c.DataDirectory, location) {
				return errors.New("config_invalid_file_monitoring")
			}
			for _, previous := range locations {
				if within(previous, location) || within(location, previous) {
					return errors.New("config_overlapping_monitor_roots")
				}
			}
			for _, root := range c.Roots {
				if root.ID == item.RootID && root.Backend == "delegated_local" && filepath.Clean(root.Path) != location {
					return errors.New("config_invalid_file_monitoring")
				}
			}
			seen[item.RootID] = true
			locations = append(locations, location)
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
				if !permissions[permission] || seen[permission] {
					return errors.New("config_invalid_permission")
				}
				seen[permission] = true
			}
		}
	}
	return nil
}

func withinPrefix(parent, child string) bool {
	parent, child = strings.ToLower(parent), strings.ToLower(child)
	return parent == "" || child == parent || strings.HasPrefix(child, parent+"/")
}

func validPrefix(value string) bool {
	return value == "" || fs.ValidPath(value) && value != "." && len(value) <= 4096 && !strings.ContainsAny(value, "\\\x00")
}

func within(parent, child string) bool {
	rel, err := filepath.Rel(parent, child)
	return err == nil && rel != ".." && !filepath.IsAbs(rel) && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}
