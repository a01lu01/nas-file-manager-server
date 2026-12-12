package config

import (
	"errors"
	"net"
	"net/url"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// ClientDiscovery describes the NAS endpoints an administrator has verified for
// this deployment. Its publication channel determines whether a client can trust it.
type ClientDiscovery struct {
	SMB    []string       `json:"smb,omitempty"`
	WebDAV []ClientWebDAV `json:"webdav,omitempty"`
}

type ClientWebDAV struct {
	SharesAtRoot bool               `json:"shares_at_root,omitempty"`
	BaseURL      string             `json:"base_url"`
	Roots        []ClientWebDAVRoot `json:"roots"`
}

type ClientWebDAVRoot struct {
	RootID string `json:"root_id"`
	Path   string `json:"path"`
}

type ClientEndpoint struct {
	Protocol string `json:"protocol"`
	BaseURL  string `json:"base_url"`
}

type ClientRootMapping struct {
	ClientEndpoint
	Share string `json:"share,omitempty"`
	Path  string `json:"path"`
}

func (d *ClientDiscovery) snapshot() *ClientDiscovery {
	if d == nil {
		return nil
	}
	copy := *d
	copy.SMB = slices.Clone(d.SMB)
	copy.WebDAV = slices.Clone(d.WebDAV)
	for i, endpoint := range d.WebDAV {
		copy.WebDAV[i].Roots = slices.Clone(endpoint.Roots)
	}
	return &copy
}

func (d *ClientDiscovery) Endpoints() []ClientEndpoint {
	result := make([]ClientEndpoint, 0, len(d.SMB)+len(d.WebDAV))
	for _, endpoint := range d.SMB {
		result = append(result, ClientEndpoint{"smb", endpoint})
	}
	for _, endpoint := range d.WebDAV {
		result = append(result, ClientEndpoint{"webdav", endpoint.BaseURL})
	}
	return result
}

func (d *ClientDiscovery) RootMappings(root Root) []ClientRootMapping {
	if d == nil || root.SMB == nil {
		return nil
	}
	result := []ClientRootMapping{}
	for _, endpoint := range d.SMB {
		result = append(result, ClientRootMapping{ClientEndpoint{"smb", endpoint}, root.SMB.Share, root.SMB.Prefix})
	}
	for _, endpoint := range d.WebDAV {
		for _, mapping := range endpoint.Roots {
			if mapping.RootID == root.ID {
				result = append(result, ClientRootMapping{ClientEndpoint{"webdav", endpoint.BaseURL}, "", mapping.Path})
			}
		}
	}
	return result
}

// SupportsUpload retains protocol support for deployments using the existing
// manual binding. A discovery-enabled deployment advertises its explicit mappings.
func (d *ClientDiscovery) SupportsUpload(rootID, protocol string) bool {
	if d == nil {
		return true
	}
	if protocol == "smb" {
		return len(d.SMB) != 0
	}
	return protocol == "webdav" && slices.ContainsFunc(d.WebDAV, func(endpoint ClientWebDAV) bool {
		return slices.ContainsFunc(endpoint.Roots, func(mapping ClientWebDAVRoot) bool {
			return mapping.RootID == rootID
		})
	})
}

var clientHostLabel = regexp.MustCompile(`^[a-zA-Z0-9]([a-zA-Z0-9-]{0,61}[a-zA-Z0-9])?$`)

// The normalized form is used for checking duplicate origins and overlapping
// root paths, including aliases which only differ by a default port.
func clientEndpoint(raw, scheme string) (*url.URL, bool) {
	u, err := url.Parse(raw)
	if err != nil || len(raw) > 512 || u.Scheme != scheme || u.User != nil ||
		strings.ContainsAny(raw, "?#") || u.RawPath != "" || !strings.HasSuffix(u.Path, "/") ||
		path.Clean(u.Path) != strings.TrimSuffix(u.Path, "/") && u.Path != "/" ||
		strings.ContainsAny(u.Path, "\\\x00\r\n") || scheme == "smb" && u.Path != "/" {
		return nil, false
	}
	host := strings.ToLower(u.Hostname())
	if ip := net.ParseIP(host); ip != nil {
		host = ip.String()
	} else {
		host = strings.TrimSuffix(host, ".")
		if len(host) > 253 {
			return nil, false
		}
		for label := range strings.SplitSeq(host, ".") {
			if !clientHostLabel.MatchString(label) {
				return nil, false
			}
		}
	}
	port := u.Port()
	if port == "" {
		port = "443"
		if scheme == "smb" {
			port = "445"
		}
	}
	number, err := strconv.ParseUint(port, 10, 16)
	if err != nil || number == 0 {
		return nil, false
	}
	u.Host = net.JoinHostPort(host, strconv.FormatUint(number, 10))
	return u, true
}

func (c Config) validateClientDiscovery(nasRoots map[string]bool) error {
	d := c.ClientDiscovery
	if d == nil {
		return nil
	}
	invalid := errors.New("config_invalid_client_discovery")
	if _, ok := clientEndpoint(c.PublicURL, "https"); !ok || c.NAS == nil ||
		len(d.SMB)+len(d.WebDAV) == 0 || len(d.SMB)+len(d.WebDAV) > 64 {
		return invalid
	}
	smbHosts := make(map[string]bool)
	for _, raw := range d.SMB {
		u, ok := clientEndpoint(raw, "smb")
		if !ok || smbHosts[u.Host] {
			return invalid
		}
		smbHosts[u.Host] = true
	}
	webBases := make(map[string]bool)
	webPaths := make(map[string][]string)
	for _, endpoint := range d.WebDAV {
		u, ok := clientEndpoint(endpoint.BaseURL, "https")
		if !ok || webBases[u.String()] || len(endpoint.Roots) == 0 && !endpoint.SharesAtRoot {
			return invalid
		}
		webBases[u.String()] = true
		roots := make(map[string]bool)
		for _, mapping := range endpoint.Roots {
			if !nasRoots[mapping.RootID] || roots[mapping.RootID] || !validPrefix(mapping.Path) ||
				strings.ContainsAny(mapping.Path, "\r\n") {
				return invalid
			}
			roots[mapping.RootID] = true
			prefix := strings.TrimPrefix(path.Join(u.Path, mapping.Path), "/")
			for _, existing := range webPaths[u.Host] {
				if withinPrefix(existing, prefix) || withinPrefix(prefix, existing) {
					return invalid
				}
			}
			webPaths[u.Host] = append(webPaths[u.Host], prefix)
		}
	}
	return nil
}
