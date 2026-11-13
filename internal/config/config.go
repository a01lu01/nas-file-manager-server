package config

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

type Config struct {
	ListenAddress    string      `json:"listen_address"`
	DataDirectory    string      `json:"data_directory"`
	ConcurrentJobs   int         `json:"concurrent_jobs"`
	MaxQueuedJobs    int         `json:"max_queued_jobs"`
	MaxUploadBytes   int64       `json:"max_upload_bytes"`
	MaxActiveUploads int         `json:"max_active_uploads"`
	Roots            []Root      `json:"roots"`
	Principals       []Principal `json:"principals"`
}

type Root struct {
	ID       string `json:"id"`
	Label    string `json:"label,omitempty"`
	Path     string `json:"path"`
	Backend  string `json:"backend"`
	ReadOnly bool   `json:"read_only"`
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
	copy.Principals = slices.Clone(c.Principals)
	for i := range copy.Principals {
		copy.Principals[i].Grants = slices.Clone(c.Principals[i].Grants)
		for j := range copy.Principals[i].Grants {
			copy.Principals[i].Grants[j].Permissions = slices.Clone(c.Principals[i].Grants[j].Permissions)
		}
	}
	return copy
}

var validID = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,64}$`)

var permissions = map[string]bool{
	"list": true, "read": true, "upload": true, "delete": true,
	"copy": true, "jobs": true,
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
	return c, c.Validate()
}

func (c Config) Validate() error {
	if _, _, err := net.SplitHostPort(c.ListenAddress); err != nil {
		return errors.New("config_invalid_listen_address")
	}
	if !filepath.IsAbs(c.DataDirectory) || c.ConcurrentJobs < 1 || c.ConcurrentJobs > 4 ||
		c.MaxQueuedJobs < 1 || c.MaxQueuedJobs > 10000 || c.MaxUploadBytes < 1 || c.MaxActiveUploads < 1 || c.MaxActiveUploads > 1000 {
		return errors.New("config_invalid_limits")
	}
	rootIDs := map[string]bool{}
	paths := map[string]bool{}
	for _, root := range c.Roots {
		path := filepath.Clean(root.Path)
		if !ValidID(root.ID) || rootIDs[root.ID] || paths[path] ||
			!filepath.IsAbs(path) || path == "/" || root.Backend != "delegated_local" {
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
	principalIDs := map[string]bool{}
	for _, principal := range c.Principals {
		key, err := hex.DecodeString(principal.KeySHA256)
		if !ValidID(principal.ID) || principalIDs[principal.ID] || err != nil || len(key) != 32 ||
			(principal.Kind != "administrator" && principal.Kind != "application" && principal.Kind != "worker") {
			return errors.New("config_invalid_principal")
		}
		principalIDs[principal.ID] = true
		granted := map[string]bool{}
		for _, grant := range principal.Grants {
			if !rootIDs[grant.RootID] || granted[grant.RootID] || len(grant.Permissions) == 0 {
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

func within(parent, child string) bool {
	rel, err := filepath.Rel(parent, child)
	return err == nil && rel != ".." && !filepath.IsAbs(rel) && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}
