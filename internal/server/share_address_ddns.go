package server

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/a01lu01/nas-file-manager-server/internal/nas"
)

var ddnsLabel = regexp.MustCompile(`^[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?$`)

type ddnsRecord struct {
	Hostname string `json:"hostname"`
	Enabled  *bool  `json:"enabled"`
}

func ddnsCandidates(base string, records []ddnsRecord) []string {
	result := []string{}
	address, err := url.Parse(base)
	if err != nil || address.Scheme != "https" || address.User != nil || address.Host == "" {
		return result
	}
	seen := map[string]bool{}
	for _, record := range records {
		host := strings.ToLower(strings.TrimSuffix(record.Hostname, "."))
		if record.Enabled != nil && !*record.Enabled || len(host) > 253 || net.ParseIP(host) != nil ||
			!strings.Contains(host, ".") || seen[host] {
			continue
		}
		if slices.ContainsFunc(strings.Split(host, "."), func(label string) bool { return !ddnsLabel.MatchString(label) }) {
			continue
		}
		seen[host] = true
		candidate := *address
		candidate.Host = host
		if port := address.Port(); port != "" {
			candidate.Host = net.JoinHostPort(host, port)
		}
		result = append(result, candidate.String())
		if len(result) == 16 {
			break
		}
	}
	slices.Sort(result)
	return result
}

func (s *Server) getShareAddressDDNS(w http.ResponseWriter, r *http.Request) {
	if !s.settingsAccess(w, r) {
		return
	}
	if s.accountAdmin == nil || s.baseConfig.VideoSharing == nil {
		fail(w, r, "capability_unavailable")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
	defer cancel()
	session, err := s.accountAdmin.Login(ctx)
	if err != nil {
		fail(w, r, "nas_management_unavailable")
		return
	}
	defer session.Close()
	var raw json.RawMessage
	if err := session.Call(ctx, "SYNO.Core.DDNS.Record", "list", nil, &raw); err != nil {
		fail(w, r, "nas_management_unavailable")
		return
	}
	records, err := parseDDNSRecords(raw)
	if err != nil {
		fail(w, r, "nas_management_unavailable")
		return
	}
	send(w, http.StatusOK, map[string]any{"candidates": ddnsCandidates(s.baseConfig.ShareEndpoint(), records)})
}

func parseDDNSRecords(raw json.RawMessage) ([]ddnsRecord, error) {
	var records []ddnsRecord
	if json.Unmarshal(raw, &records) == nil {
		return records, nil
	}
	var list struct {
		Records []ddnsRecord `json:"records"`
		Items   []ddnsRecord `json:"list"`
	}
	if err := json.Unmarshal(raw, &list); err != nil {
		return nil, nas.ErrUnavailable
	}
	return append(list.Records, list.Items...), nil
}
