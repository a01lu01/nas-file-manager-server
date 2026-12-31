package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// Release builds have no LAN configuration. Internal build inputs are fixed by
// the packager. The origin and credentials used for pairing are never consulted.
var (
	updateChannel = "release"
	updateSite    string
	updateLAN     string
)

const officialFeed = "https://nfm.skyloong.cc/updates/media-worker/"
const maxUpdateManifest = 32 << 10

type updateSource struct {
	channel  string
	platform string
	base     string
	client   *http.Client
}

type installAsset struct {
	File   string `json:"file"`
	Size   int64  `json:"sizeBytes"`
	Digest string `json:"sha256"`
}
type releaseInfo struct {
	Install  *installAsset     `json:"install,omitempty"`
	Channel  string            `json:"channel"`
	Platform string            `json:"platform"`
	Version  string            `json:"version"`
	Build    int               `json:"build"`
	Minimum  string            `json:"minimumVersion"`
	Notes    map[string]string `json:"notes"`
	File     string            `json:"file"`
	Size     int64             `json:"sizeBytes"`
	Digest   string            `json:"sha256"`
}
type updateResult struct {
	releaseInfo
	Auto         bool   `json:"auto,omitempty"`
	Current      string `json:"current"`
	CurrentBuild string `json:"currentBuild"`
	Status       string `json:"status"`
	Ticket       string `json:"ticket,omitempty"`
}

func newUpdateSource(channel, site, lan, platform string) (*updateSource, error) {
	dialer := &net.Dialer{Timeout: 5 * time.Second}
	transport := &http.Transport{
		DialContext:        dialer.DialContext,
		DisableCompression: true, DisableKeepAlives: true,
		ResponseHeaderTimeout: 8 * time.Second, TLSHandshakeTimeout: 6 * time.Second,
		MaxResponseHeaderBytes: 32 << 10,
	}
	switch channel {
	case "release":
		site = officialFeed
	case "internal":
		u, err := url.Parse(site)
		ip, parseErr := netip.ParseAddr(lan)
		if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.Hostname() == "nfm.skyloong.cc" || u.User != nil || u.RawQuery != "" || u.Fragment != "" ||
			u.ForceQuery || u.RawPath != "" || !strings.HasSuffix(u.Path, "/") ||
			parseErr != nil || !ip.Is4() || !ip.IsPrivate() {
			return nil, fault("update_unconfigured")
		}
		// Connect only to the configured LAN IP. Keep the HTTPS hostname for SNI
		// and normal OS certificate validation, even on networks without split DNS.
		port := u.Port()
		if port == "" {
			port = "443"
		}
		address := net.JoinHostPort(ip.String(), port)
		transport.DialContext = func(ctx context.Context, network, _ string) (net.Conn, error) {
			return dialer.DialContext(ctx, network, address)
		}
	default:
		return nil, fault("update_unconfigured")
	}
	if updateSuffix(platform) == "" {
		return nil, fault("update_platform")
	}
	return &updateSource{
		channel: channel, platform: platform, base: site + platform + "/",
		client: &http.Client{Transport: transport, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }},
	}, nil
}

func updateSuffix(platform string) string {
	switch platform {
	case "darwin-arm64":
		return ".dmg"
	case "windows-amd64":
		return ".exe"
	case "linux-amd64":
		return ".tar.gz"
	}
	return ""
}

func (s *updateSource) get(ctx context.Context, name string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, s.base+name, nil)
	if err != nil {
		return nil, fault("update_unconfigured")
	}
	req.Header.Set("Cache-Control", "no-cache")
	resp, err := s.client.Do(req)
	if err != nil {
		if s.channel == "internal" {
			return nil, fault("update_lan_offline")
		}
		return nil, fault("update_offline")
	}
	if resp.StatusCode != http.StatusOK {
		resp.Body.Close()
		if resp.StatusCode == http.StatusNotFound {
			return nil, fault("update_missing")
		}
		if resp.StatusCode >= 300 && resp.StatusCode < 400 {
			return nil, fault("update_invalid")
		}
		return nil, fault("update_offline")
	}
	return resp, nil
}

var versionPattern = regexp.MustCompile(`^(0|[1-9][0-9]{0,5})\.(0|[1-9][0-9]{0,5})\.(0|[1-9][0-9]{0,5})$`)

// Compare numeric components, including the build only for equal versions.
func versionRank(v string) int64 {
	if !versionPattern.MatchString(v) {
		return -1
	}
	var result int64
	for _, part := range strings.Split(v, ".") {
		n, _ := strconv.Atoi(part)
		result = result*1000000 + int64(n)
	}
	return result
}

func (s *updateSource) check(ctx context.Context) (updateResult, error) {
	ctx, cancel := context.WithTimeout(ctx, 9*time.Second)
	defer cancel()
	var result updateResult
	resp, err := s.get(ctx, "latest.json")
	if err != nil {
		return result, err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxUpdateManifest+1))
	var m releaseInfo
	if err != nil || len(raw) > maxUpdateManifest || !utf8.Valid(raw) || json.Unmarshal(raw, &m) != nil ||
		m.Channel != s.channel || m.Platform != s.platform || m.Build < 1 || m.Build > 999999999 ||
		versionRank(m.Minimum) < 0 || versionRank(m.Version) < versionRank(m.Minimum) ||
		m.Size <= 0 || m.Size > 1<<30 || !hexToken(m.Digest, 64) ||
		m.File != fmt.Sprintf("NFM-Media-Worker-%s-b%d-%s%s", m.Version, m.Build, s.platform, updateSuffix(s.platform)) {
		return result, fault("update_invalid")
	}
	for _, locale := range []string{"zh-CN", "zh-HK", "en"} {
		text := m.Notes[locale]
		if strings.TrimSpace(text) == "" || len(text) > 4096 || strings.ContainsAny(text, "<>\x00") {
			return result, fault("update_invalid")
		}
	}
	// A release user may also choose the manual installer. Verify that entry
	// before exposing *either* download path, even on an older feed.
	trusted := s.channel == "release" && s.checkSignature(ctx, raw)
	if s.channel == "release" && !trusted {
		return result, fault("update_signature")
	}
	result = updateResult{releaseInfo: m, Current: version, CurrentBuild: buildNumber, Status: "latest"}
	current, _ := strconv.Atoi(buildNumber)
	switch {
	case versionRank(version) < versionRank(m.Minimum):
		result.Status = "incompatible"
	case versionRank(m.Version) > versionRank(version) || m.Version == version && m.Build > current:
		result.Status = "available"
		sum := sha256.Sum256(raw)
		result.Ticket = hex.EncodeToString(sum[:])
		if m.Install != nil && validAsset(m) {
			result.Auto = trusted || s.checkSignature(ctx, raw)
		}
	}
	return result, nil
}

// A second fetch ties the user's confirmation to the exact manifest shown.
// No unverified bytes are written under an installable filename.
func (s *updateSource) download(ctx context.Context, ticket, dir string) (updateResult, error) {
	if !hexToken(ticket, 64) || !filepath.IsAbs(dir) {
		return updateResult{}, fault("update_invalid")
	}
	m, err := s.check(ctx)
	if err != nil {
		return m, err
	}
	if m.Status != "available" || m.Ticket != ticket {
		return m, fault("update_changed")
	}
	return s.fetch(ctx, m, dir, nil)
}
func (s *updateSource) fetch(ctx context.Context, m updateResult, dir string, progress func(int)) (updateResult, error) {
	dst := filepath.Join(dir, m.File)
	if _, err := os.Lstat(dst); err == nil {
		return m, fault("update_exists")
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()
	resp, err := s.get(ctx, m.File)
	if err != nil {
		return m, err
	}
	defer resp.Body.Close()
	if resp.ContentLength >= 0 && resp.ContentLength != m.Size {
		return m, fault("update_integrity")
	}
	tmp, err := os.CreateTemp(dir, ".nfm-update-*.part")
	if err != nil {
		return m, fault("update_storage")
	}
	defer os.Remove(tmp.Name())
	h := sha256.New()
	out := io.MultiWriter(tmp, h)
	if progress != nil {
		out = io.MultiWriter(out, &progressWriter{size: m.Size, report: progress})
	}
	n, copyErr := io.Copy(out, io.LimitReader(resp.Body, m.Size+1))
	if copyErr == nil {
		copyErr = tmp.Sync()
	}
	closeErr := tmp.Close()
	if copyErr != nil || closeErr != nil {
		return m, fault("update_download_failed")
	}
	if n != m.Size || hex.EncodeToString(h.Sum(nil)) != m.Digest {
		return m, fault("update_integrity")
	}
	if err := os.Link(tmp.Name(), dst); err != nil {
		if errors.Is(err, os.ErrExist) {
			return m, fault("update_exists")
		}
		return m, fault("update_storage")
	}
	m.Status = "downloaded"
	return m, nil
}

func runUpdate(ctx context.Context, args []string) (updateResult, error) {
	source, err := newUpdateSource(updateChannel, updateSite, updateLAN, runtime.GOOS+"-"+runtime.GOARCH)
	if err != nil {
		return updateResult{}, err
	}
	if len(args) == 2 {
		return source.download(ctx, args[0], args[1])
	}
	if len(args) != 0 {
		return updateResult{}, fault("usage")
	}
	return source.check(ctx)
}
