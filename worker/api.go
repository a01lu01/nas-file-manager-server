package main

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
)

const (
	apiPrefix    = "/api/v1"
	checksPath   = apiPrefix + "/media-checks"
	maxJSONBytes = 64 << 10
	maxRange     = 8 << 20
	leaseLength  = 2 * time.Minute
)

type apiFault struct {
	status int
	code   string
	retry  time.Duration
}

func (f *apiFault) Error() string { return f.code }

func fault(code string) error { return &apiFault{code: code} }

func codeOf(err error) string {
	var f *apiFault
	switch {
	case errors.As(err, &f):
		return f.code
	case errors.Is(err, context.Canceled):
		return "cancelled"
	case errors.Is(err, context.DeadlineExceeded):
		return "timeout"
	default:
		return "workspace_io"
	}
}

func canRetry(err error) bool {
	var f *apiFault
	return errors.As(err, &f) && (f.status == http.StatusTooManyRequests ||
		f.status >= 500 || f.code == "network_interrupted" || f.code == "short_range")
}

type inputDescriptor struct {
	Bytes     int64  `json:"size_bytes"`
	Version   string `json:"version"`
	MediaType string `json:"media_type"`
}

type lease struct {
	Dispatch *assignment `json:"dispatch,omitempty"`
	Check    struct {
		ID              string            `json:"id"`
		TaskNumber      taskNumber        `json:"task_number,omitempty"`
		VideoID         string            `json:"video_id"`
		ReplacementID   string            `json:"replacement_id"`
		MappingRevision int64             `json:"mapping_revision"`
		State           string            `json:"state"`
		Kind            string            `json:"kind"`
		Profile         profileReference  `json:"profile"`
		Assessment      *assessmentPolicy `json:"assessment,omitempty"`
	} `json:"check"`
	AttemptID  string          `json:"attempt_id"`
	ExpiresMS  int64           `json:"lease_expires_ms"`
	RangeLimit int             `json:"max_range_bytes"`
	Source     inputDescriptor `json:"source"`
	Candidate  inputDescriptor `json:"candidate"`
}

func hexToken(s string, length int) bool {
	if len(s) != length || strings.ToLower(s) != s {
		return false
	}
	_, err := hex.DecodeString(s)
	return err == nil
}

func (l lease) valid() bool {
	common := hexToken(l.Check.ID, 32) &&
		hexToken(l.AttemptID, 32) && l.Check.State == "leased" && l.Check.MappingRevision > 0 &&
		l.RangeLimit > 0 && l.RangeLimit <= maxRange && l.Source.Bytes > 0 && hexToken(l.Source.Version, 64)
	if l.assessing() || l.encoding() && l.Check.Assessment != nil {
		return common && (l.Check.VideoID == "" || hexToken(l.Check.VideoID, 32)) && l.Check.ReplacementID == "" &&
			l.Check.Assessment != nil && hexToken(l.Check.Assessment.RuleRevision, 64) && l.Check.Assessment.SkipBitrateBPS > 0 &&
			validProfileName(l.Check.Profile.Name) && hexToken(l.Check.Profile.Revision, 64) && l.Candidate == (inputDescriptor{})
	}
	common = common && hexToken(l.Check.VideoID, 32) && l.Check.Assessment == nil
	if l.encoding() {
		return common && (l.Check.ReplacementID == "" || hexToken(l.Check.ReplacementID, 32)) &&
			validProfileName(l.Check.Profile.Name) && hexToken(l.Check.Profile.Revision, 64) && l.Candidate == (inputDescriptor{})
	}
	return common && (l.Check.Kind == "" || l.Check.Kind == "verification") && hexToken(l.Check.ReplacementID, 32) &&
		l.Candidate.Bytes > 0 && hexToken(l.Candidate.Version, 64)
}

func (l lease) encoding() bool { return l.Check.Kind == "encoding" }

func (l lease) assessing() bool { return l.Check.Kind == "assessment" }

type serverCred struct {
	base string
	key  string
}

type apiClient struct {
	preferred     string
	registered    string
	filter        bool
	kinds         string
	nodes         bool
	renewals      *apiClient
	base          string
	key           string
	cred          *atomic.Pointer[serverCred]
	http          *http.Client
	reports       bool
	reportBackend bool
	videotoolbox  bool
	outputs       bool
	assessments   bool
	autoEncodes   bool
}

func (c *apiClient) currentCred() serverCred {
	if c == nil {
		return serverCred{}
	}
	if c.cred != nil {
		if v := c.cred.Load(); v != nil {
			return *v
		}
	}
	return serverCred{base: c.base, key: c.key}
}

func (c *apiClient) updateCred(base, key string) {
	if c == nil {
		return
	}
	next := &serverCred{base: strings.TrimRight(base, "/"), key: key}
	if c.cred != nil {
		c.cred.Store(next)
		return
	}
	c.base = next.base
	c.key = next.key
}

func newAPI(base, key string) (*apiClient, error) {
	u, err := url.Parse(base)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.RawQuery != "" ||
		u.ForceQuery || u.Fragment != "" || u.Opaque != "" || u.RawPath != "" || strings.Contains(u.Path, "\\") {
		return nil, fault("server_url_invalid")
	}
	for _, segment := range strings.Split(u.Path, "/") {
		if segment == "." || segment == ".." {
			return nil, fault("server_url_invalid")
		}
	}
	if len(key) < 32 || len(key) > 256 || strings.ContainsAny(key, " \t\r\n") {
		return nil, fault("node_key_invalid")
	}
	normalized := strings.TrimRight(u.String(), "/")
	cred := &atomic.Pointer[serverCred]{}
	cred.Store(&serverCred{base: normalized, key: key})
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = nil
	transport.DisableCompression = true
	transport.MaxConnsPerHost = 2
	transport.MaxIdleConnsPerHost = 2
	transport.ResponseHeaderTimeout = 15 * time.Second
	return &apiClient{base: normalized, key: key, cred: cred, http: &http.Client{
		Transport: transport,
		Timeout:   28 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}}, nil
}

func (c *apiClient) request(ctx context.Context, method, route string, body []byte, headers ...[2]string) (*http.Response, error) {
	cred := c.currentCred()
	req, err := http.NewRequestWithContext(ctx, method, cred.base+route, bytes.NewReader(body))
	if err != nil {
		return nil, fault("server_url_invalid")
	}
	req.Header.Set("Authorization", "Bearer "+cred.key)
	req.Header.Set("Accept-Encoding", "identity")
	if c.registered != "" {
		req.Header.Set("X-NFM-Node-ID", c.registered)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	for _, h := range headers {
		req.Header.Set(h[0], h[1])
	}
	result, err := c.http.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return nil, context.Cause(ctx)
		}
		return nil, fault("network_interrupted")
	}
	return result, nil
}

func decodeLimited(r io.Reader, target any) error {
	raw, err := io.ReadAll(io.LimitReader(r, maxJSONBytes+1))
	if err != nil || len(raw) > maxJSONBytes {
		return fault("response_invalid")
	}
	if json.Unmarshal(raw, target) != nil {
		return fault("response_invalid")
	}
	return nil
}

func retryDelay(header string, fallback time.Duration) time.Duration {
	seconds, err := strconv.Atoi(header)
	if err == nil && seconds > 0 && seconds <= 60 {
		return time.Duration(seconds) * time.Second
	}
	return fallback
}

func serverFault(r *http.Response) error {
	var response struct {
		Error struct{ Code string } `json:"error"`
	}
	code := "server_rejected"
	if decodeLimited(r.Body, &response) == nil {
		switch response.Error.Code {
		case "unauthorized", "permission_denied", "node_disabled", "media_check_lease_lost", "media_check_owner_unavailable",
			"source_changed", "precondition_failed", "media_check_invalid_range", "queue_full", "timeout",
			"capability_unavailable", "not_found", "storage_failure", "media_report_invalid", "media_report_conflict",
			"media_output_changed", "media_output_not_ready", "offset_mismatch", "request_interrupted", "insufficient_space":
			code = response.Error.Code
		}
	}
	if code == "server_rejected" {
		switch r.StatusCode {
		case http.StatusForbidden:
			code = "permission_denied"
		case http.StatusUnauthorized:
			code = "unauthorized"
		}
	}
	return &apiFault{r.StatusCode, code, retryDelay(r.Header.Get("Retry-After"), time.Second)}
}

func (c *apiClient) instance(ctx context.Context) (string, error) {
	return c.discoverInstance(ctx, "")
}

func (c *apiClient) discoverInstance(ctx context.Context, bound string) (string, error) {
	resp, err := c.request(ctx, http.MethodGet, apiPrefix+"/capabilities", nil)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", serverFault(resp)
	}
	var info struct {
		API          int      `json:"api_version"`
		ID           string   `json:"instance_id"`
		Capabilities []string `json:"capabilities"`
	}
	if err := decodeLimited(resp.Body, &info); err != nil {
		return "", err
	}
	if info.API != 1 || !hexToken(info.ID, 32) || info.Capabilities == nil || slices.Contains(info.Capabilities, "") {
		return "", fault("worker_capability_missing")
	}
	if bound != "" && bound != info.ID {
		return "", fault("node_identity_mismatch")
	}
	if !slices.Contains(info.Capabilities, "media.verification.worker") {
		// A disabled node still authenticates on Server 6/7, but loses
		// worker access before it can receive the disabled heartbeat.
		// Only a complete capability list from the bound server is decisive.
		if bound != "" {
			return "", fault("node_disabled")
		}
		return "", fault("worker_capability_missing")
	}
	c.filter = slices.Contains(info.Capabilities, taskFilterCapability)
	c.nodes = slices.Contains(info.Capabilities, nodeCapability)
	c.reports = slices.Contains(info.Capabilities, "media.verification.report")
	c.reportBackend = c.nodes && c.reports && slices.Contains(info.Capabilities, "media.worker.execution.v1")
	c.videotoolbox = c.reportBackend && slices.Contains(info.Capabilities, videoToolboxCapability)
	c.outputs = c.reports && slices.Contains(info.Capabilities, "media.verification.output")
	c.assessments = c.reports && slices.Contains(info.Capabilities, "media.assessment.worker")
	c.autoEncodes = c.assessments && c.outputs && slices.Contains(info.Capabilities, "media.automatic_encoding.worker")
	return info.ID, nil
}

// Subtract the HTTP Date uncertainty and the full request transit time.
func leaseDeadline(start time.Time, h http.Header, expires int64, maximum, dateMargin time.Duration) (time.Time, error) {
	serverTime, err := http.ParseTime(h.Get("Date"))
	if err != nil {
		return time.Time{}, fault("server_clock_unavailable")
	}
	remaining := time.UnixMilli(expires).Sub(serverTime) - dateMargin
	end := start.Add(remaining)
	if remaining > maximum || !time.Now().Before(end) {
		return time.Time{}, fault("lease_time_invalid")
	}
	return end, nil
}

func (c *apiClient) claim(ctx context.Context, budget int64, profiles ...profileReference) (lease, time.Time, time.Duration, error) {
	start := time.Now()
	body := []byte("{}")
	if c.preferred != "" || (c.outputs || c.assessments) && len(profiles) != 0 {
		var err error
		body, err = json.Marshal(struct {
			Preferred         string             `json:"preferred_check_id,omitempty"`
			Profiles          []profileReference `json:"profiles,omitempty"`
			Assessments       bool               `json:"assessments,omitempty"`
			AutomaticEncoding bool               `json:"automatic_encoding,omitempty"`
		}{c.preferred, profiles, c.assessments, c.autoEncodes})
		if err != nil {
			return lease{}, time.Time{}, 0, err
		}
	}
	headers := [][2]string{{"X-NFM-Video-Policy", "1"}, {"X-NFM-Work-Bytes", strconv.FormatInt(budget, 10)}}
	if c.filter && c.kinds != "" {
		headers = append(headers, [2]string{"X-NFM-Task-Kinds", c.kinds})
	}
	resp, err := c.request(ctx, http.MethodPost, checksPath+"/claim", body, headers...)
	if err != nil {
		return lease{}, time.Time{}, 0, err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNoContent {
		return lease{}, time.Time{}, retryDelay(resp.Header.Get("Retry-After"), 30*time.Second), nil
	}
	if resp.StatusCode != http.StatusOK {
		return lease{}, time.Time{}, 0, serverFault(resp)
	}
	var got lease
	if err := decodeLimited(resp.Body, &got); err != nil || !got.valid() {
		return lease{}, time.Time{}, 0, fault("claim_invalid")
	}
	end, err := leaseDeadline(start, resp.Header, got.ExpiresMS, leaseLength, time.Second)
	return got, end, 0, err
}

func (c *apiClient) renew(ctx context.Context, task lease) (time.Time, error) {
	if c.renewals != nil {
		c = c.renewals
	}
	start := time.Now()
	body, _ := json.Marshal(map[string]string{"attempt_id": task.AttemptID})
	resp, err := c.request(ctx, http.MethodPost, checksPath+"/"+task.Check.ID+"/renew", body)
	if err != nil {
		return time.Time{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return time.Time{}, serverFault(resp)
	}
	var renewed struct {
		Expires int64 `json:"lease_expires_ms"`
	}
	if err := decodeLimited(resp.Body, &renewed); err != nil {
		return time.Time{}, err
	}
	return leaseDeadline(start, resp.Header, renewed.Expires, leaseLength, time.Second)
}

func (c *apiClient) rangeInto(ctx context.Context, task lease, name string, input inputDescriptor, offset int64, chunk []byte) error {
	return c.readRange(ctx, task, checksPath+"/"+task.Check.ID+"/inputs/"+name, input, offset, chunk)
}

func (c *apiClient) readRange(ctx context.Context, task lease, route string, input inputDescriptor, offset int64, chunk []byte) error {
	end := offset + int64(len(chunk)) - 1
	rangeHeader := fmt.Sprintf("bytes=%d-%d", offset, end)
	etag := "\"" + input.Version + "\""
	resp, err := c.request(ctx, http.MethodGet, route, nil,
		[2]string{"Range", rangeHeader}, [2]string{"If-Match", etag}, [2]string{"X-NFM-Media-Attempt", task.AttemptID})
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusPartialContent {
		return serverFault(resp)
	}
	if resp.Header.Get("Content-Range") != fmt.Sprintf("bytes %d-%d/%d", offset, end, input.Bytes) ||
		resp.Header.Get("ETag") != etag || resp.ContentLength != int64(len(chunk)) ||
		resp.Header.Get("Content-Encoding") != "" {
		return fault("range_metadata_mismatch")
	}
	if _, err := io.ReadFull(resp.Body, chunk); err != nil {
		return fault("short_range")
	}
	return context.Cause(ctx)
}
