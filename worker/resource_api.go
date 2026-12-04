package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// The coordinator can reuse its whole-second HTTP Date for one second.
const gpuDateMargin = 2 * time.Second

type resourceClient struct {
	endpoint string
	key      string
	http     *http.Client
}

type cpuQueueStatus struct {
	NUMA0Busy bool `json:"numa0Busy"`
	NUMA1Busy bool `json:"numa1Busy"`
}

type gpuGrant struct {
	ID       string    `json:"leaseId"`
	Expires  time.Time `json:"expiresAt"`
	Deadline time.Time `json:"holdDeadline"`
}

func newResourceClient(endpoint, key string) *resourceClient {
	u, err := url.Parse(endpoint)
	if err != nil || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || len(key) < 32 {
		return nil
	}
	loopback := u.Hostname() == "localhost" || net.ParseIP(u.Hostname()).IsLoopback()
	if u.Scheme != "https" && !(loopback && u.Scheme == "http") {
		return nil
	}
	return &resourceClient{
		endpoint: strings.TrimRight(endpoint, "/") + "/media-resources",
		key:      key,
		http: &http.Client{
			Timeout:       2 * time.Second,
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
	}
}

func (c *resourceClient) request(ctx context.Context, method, path string, body, target any) (bool, error) {
	if c == nil {
		return false, fault("resource_coordinator_unavailable")
	}
	var encoded []byte
	if body != nil {
		encoded, _ = json.Marshal(body)
	}
	request, err := http.NewRequestWithContext(ctx, method, c.endpoint+path, bytes.NewReader(encoded))
	if err != nil {
		return false, fault("resource_coordinator_unavailable")
	}
	request.Header.Set("X-NFM-Resource-Key", c.key)
	if body != nil {
		request.Header.Set("Content-Type", "application/json")
	}
	start := time.Now()
	response, err := c.http.Do(request)
	if err != nil {
		return false, fault("resource_coordinator_unavailable")
	}
	defer response.Body.Close()
	if response.StatusCode == http.StatusNoContent {
		return false, nil
	}
	if response.StatusCode != http.StatusOK || target == nil || decodeLimited(response.Body, target) != nil {
		return false, fault("resource_coordinator_unavailable")
	}
	if grant, ok := target.(*gpuGrant); ok {
		maximum := time.Duration(gpuMaxHold) * time.Second
		expires, expireErr := leaseDeadline(start, response.Header, grant.Expires.UnixMilli(), maximum, gpuDateMargin)
		deadline, deadlineErr := leaseDeadline(start, response.Header, grant.Deadline.UnixMilli(), maximum, gpuDateMargin)
		if expireErr != nil || deadlineErr != nil {
			return false, fault("resource_coordinator_unavailable")
		}
		grant.Expires, grant.Deadline = expires, deadline
	}
	return true, nil
}

func (c *resourceClient) cpuStatus(ctx context.Context) (cpuQueueStatus, bool) {
	var result struct {
		NUMA0Busy *bool `json:"numa0Busy"`
		NUMA1Busy *bool `json:"numa1Busy"`
	}
	ok, _ := c.request(ctx, http.MethodGet, "/status", nil, &result)
	if !ok || result.NUMA0Busy == nil || result.NUMA1Busy == nil {
		return cpuQueueStatus{}, false
	}
	return cpuQueueStatus{*result.NUMA0Busy, *result.NUMA1Busy}, true
}

func grantID() (string, error) {
	var id [16]byte
	if _, err := rand.Read(id[:]); err != nil {
		return "", err
	}
	id[6] = id[6]&0x0f | 0x40
	id[8] = id[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", id[:4], id[4:6], id[6:8], id[8:10], id[10:]), nil
}

func (c *resourceClient) borrow(ctx context.Context, id string, seconds int) (gpuGrant, bool, error) {
	var grant gpuGrant
	request := struct {
		RequestID string `json:"requestId"`
		Seconds   int    `json:"maxHoldSeconds"`
	}{id, seconds}
	ok, err := c.request(ctx, http.MethodPost, "/gpu/borrow", request, &grant)
	if ok && !grant.valid(id) {
		return gpuGrant{}, false, fault("resource_coordinator_unavailable")
	}
	return grant, ok, err
}

func (g gpuGrant) valid(id string) bool {
	return g.ID == id && time.Until(g.Expires) > time.Second && !g.Deadline.Before(g.Expires)
}

func (c *resourceClient) renew(ctx context.Context, id string) (time.Time, error) {
	var grant gpuGrant
	ok, err := c.request(ctx, http.MethodPost, "/gpu/"+id+"/renew", nil, &grant)
	if err != nil || !ok || !grant.valid(id) {
		return time.Time{}, fault("gpu_lease_lost")
	}
	return grant.Expires.Add(-time.Second), nil
}

func (c *resourceClient) release(id string) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	_, _ = c.request(ctx, http.MethodPost, "/gpu/"+id+"/release", nil, nil)
}
