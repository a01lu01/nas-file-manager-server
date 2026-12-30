package server

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/a01lu01/nas-file-manager-server/internal/config"
	"github.com/a01lu01/nas-file-manager-server/internal/nas"
	"github.com/a01lu01/nas-file-manager-server/internal/store"
)

func hookRevision(h config.Webhook) string {
	body, _ := json.Marshal(h)
	return config.KeyHash(string(body))
}
func (s *Server) initHooks() error {
	var subs []store.HookSubscription
	for _, h := range s.config.Webhooks {
		secret, e := nas.ReadPrivateSecret(h.SecretFile)
		if e != nil || len(secret) < 32 {
			return errors.New("invalid_webhook_secret")
		}
		for _, event := range h.Events {
			subs = append(subs, store.HookSubscription{ID: h.ID, App: h.Application, Revision: hookRevision(h), Event: event})
		}
	}
	return s.store.ConfigureHooks(context.Background(), subs)
}

func (s *Server) accountEvent(a requestAuth, event, id string) {
	if len(s.config.Webhooks) == 0 || !a.usesApplicationKey() {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	// DSM and SQLite are separate systems. The confirmed account operation
	// must not be repeated if the local notice cannot be recorded.
	_ = s.store.EmitHook(ctx, a.principal.ID, "", event, id, "completed")
}

func (s *Server) hookAllowed(h config.Webhook, d store.HookDelivery) bool {
	p, ok := s.credential(h.Application)
	if !ok || p.Kind != "application" || !p.Enabled || !slices.Contains(h.Events, d.Event) || d.Revision != hookRevision(h) {
		return false
	}
	switch d.Event {
	case "storage.low":
		return p.NASStatusRead
	case "account.created", "account.disabled", "account.enabled", "account.email", "account.groups", "mail.result":
		cfg := s.managementSettings()
		if cfg == nil {
			return false
		}
		ops := s.applicationAccountOperations(cfg, p)
		if d.Event == "mail.result" {
			return slices.Contains(ops, "mail_read")
		}
		if d.Event == "account.email" && !slices.Contains(ops, "profile_read") {
			return false
		}
		return slices.Contains(ops, "read")
	}
	if d.Root == "" || !slices.Contains(h.Roots, d.Root) {
		return false
	}
	if _, ok := s.definition(d.Root); !ok {
		return false
	}
	if d.Event == "upload.completed" || d.Event == "upload.ready" {
		return permitted(p, d.Root, "upload")
	}
	if strings.HasPrefix(d.Event, "video.") {
		return permitted(p, d.Root, "read") && permitted(p, d.Root, "list")
	}
	op := "move"
	if d.Event == "file.deleted" {
		op = "delete"
	}
	return permitted(p, d.Root, op) && permitted(p, d.Root, "jobs")
}

func (s *Server) hookHistory(w http.ResponseWriter, r *http.Request) {
	a, ok := s.oaApplication(w, r)
	if !ok {
		return
	}
	if len(s.config.Webhooks) == 0 {
		send(w, 200, map[string]any{"items": []any{}})
		return
	}
	rows := []store.HookDelivery{}
	for _, h := range s.config.Webhooks {
		if h.Application != a.principal.ID || r.URL.Query().Get("subscription_id") != "" && r.URL.Query().Get("subscription_id") != h.ID {
			continue
		}
		batch, e := s.store.HookHistory(r.Context(), h.ID, hookRevision(h))
		if e != nil {
			fail(w, r, "storage_failure")
			return
		}
		for _, item := range batch {
			if s.hookAllowed(h, item) {
				rows = append(rows, item)
			}
		}
	}
	send(w, 200, map[string]any{"items": rows})
}

func deliverEvent(ctx context.Context, client *http.Client, h config.Webhook, d store.HookDelivery) bool {
	secret, e := nas.ReadPrivateSecret(h.SecretFile)
	if e != nil || len(secret) < 32 {
		return false
	}
	body, e := json.Marshal(d.HookEvent)
	if e != nil {
		return false
	}
	r, e := http.NewRequestWithContext(ctx, "POST", h.URL, bytes.NewReader(body))
	if e != nil {
		return false
	}
	stamp := strconv.FormatInt(time.Now().Unix(), 10)
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(stamp + "."))
	mac.Write(body)
	r.Header.Set("X-NFM-Timestamp", stamp)
	r.Header.Set("X-NFM-Signature", "sha256="+hex.EncodeToString(mac.Sum(nil)))
	r.Header.Set("Content-Type", "application/json")
	response, e := client.Do(r)
	if e != nil {
		return false
	}
	defer response.Body.Close()
	return response.StatusCode >= 200 && response.StatusCode < 300
}
func (s *Server) sendHook(ctx context.Context, client *http.Client, now time.Time) bool {
	d, e := s.store.NextHook(ctx, now.UnixMilli())
	if e != nil {
		return false
	}
	state := "revoked"
	next := int64(0)
	for _, h := range s.config.Webhooks {
		if h.ID != d.Hook || !s.hookAllowed(h, d) {
			continue
		}
		state = "delivered"
		if !deliverEvent(ctx, client, h, d) {
			backoff := [...]time.Duration{10 * time.Second, time.Minute, 5 * time.Minute, 30 * time.Minute, 2 * time.Hour}
			state = "failed"
			if d.Attempts < len(backoff) {
				state = "pending"
				next = time.Now().Add(backoff[d.Attempts]).UnixMilli()
			}
		}
		break
	}
	return s.store.FinishHook(ctx, d, state, next) == nil
}
func (s *Server) watchLowSpace(ctx context.Context, now time.Time, low map[string]bool) {
	snap := s.nasStatus.snapshot(now).Storage
	if snap.Status != nasAvailable || snap.Value == nil {
		return
	}
	for _, h := range s.config.Webhooks {
		if !slices.Contains(h.Events, "storage.low") {
			continue
		}
		for _, v := range *snap.Value {
			if v.Status != nasAvailable || v.Value == nil {
				continue
			}
			key := h.ID + "/" + v.ID
			if v.Value.AvailableBytes >= h.LowSpaceBytes {
				delete(low, key)
				continue
			}
			if !low[key] && s.store.EmitHook(ctx, h.Application, h.ID, "storage.low", v.ID, "low") == nil {
				low[key] = true
			}
		}
	}
}
func (s *Server) runHooks() {
	ctx := s.jobContext
	client := &http.Client{Timeout: 6 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	ticker := time.NewTicker(2 * time.Second)
	defer ticker.Stop()
	low := map[string]bool{}
	var last time.Time
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-ticker.C:
			if now.Sub(last) >= time.Minute {
				s.watchLowSpace(ctx, now, low)
				_ = s.store.TrimHooks(ctx, now.Add(-7*24*time.Hour).UnixMilli())
				last = now
			}
			for i := 0; i < 16 && ctx.Err() == nil && s.sendHook(ctx, client, time.Now()); i++ {
			}
		}
	}
}
