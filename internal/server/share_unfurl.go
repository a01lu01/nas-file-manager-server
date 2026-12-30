package server

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"path"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/a01lu01/nas-file-manager-server/internal/config"
	"github.com/a01lu01/nas-file-manager-server/internal/nas"
	"github.com/a01lu01/nas-file-manager-server/internal/store"
)

const slackUnfurlURL = "https://slack.com/api/chat.unfurl"

type shareUnfurls struct {
	slack       *config.SlackUnfurl
	teams       *teamCardAuth
	slackSecret string
	slackToken  string
	client      *http.Client
	pending     chan slackLinkEvent
	mu          sync.Mutex
	recent      map[string]time.Time
}

type slackLinkEvent struct {
	Type      string `json:"type"`
	Channel   string `json:"channel"`
	Timestamp string `json:"message_ts"`
	Links     []struct {
		URL string `json:"url"`
	} `json:"links"`
}

func newShareUnfurls(policy *config.ShareUnfurl) (*shareUnfurls, error) {
	if policy == nil {
		return nil, nil
	}
	client := &http.Client{
		Timeout:       5 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	u := &shareUnfurls{client: client, slack: policy.Slack}
	if policy.Teams != nil {
		u.teams = &teamCardAuth{app: policy.Teams.AppID, client: client}
	}
	if u.slack != nil {
		var err error
		u.slackSecret, err = nas.ReadPrivateSecret(u.slack.SigningSecretFile)
		if err != nil {
			return nil, err
		}
		u.slackToken, err = nas.ReadPrivateSecret(u.slack.BotTokenFile)
		if err != nil || !strings.HasPrefix(u.slackToken, "xoxb-") {
			return nil, errors.New("share_unfurl_credentials_unavailable")
		}
		u.pending = make(chan slackLinkEvent, 16)
		u.recent = make(map[string]time.Time)
	}
	return u, nil
}

func (s *Server) shareCardForLink(ctx context.Context, value, language string) (shareCard, bool) {
	link, err := url.Parse(value)
	if err != nil || len(value) > 2048 || link.User != nil || link.RawPath != "" {
		return shareCard{}, false
	}
	var token string
	for _, configured := range []string{s.config.ShareEndpoint(), s.config.PublicURL} {
		base, err := url.Parse(configured)
		if err != nil || base.Scheme != "https" || link.Scheme != base.Scheme || !strings.EqualFold(link.Host, base.Host) {
			continue
		}
		if rest, ok := strings.CutPrefix(link.Path, strings.TrimRight(base.Path, "/")+"/s/"); ok && !strings.Contains(rest, "/") {
			token = rest
			break
		}
	}
	if token == "" {
		return shareCard{}, false
	}
	purpose, id := s.resolveShareToken(ctx, token)
	_, ownerID, rootID, _, active := s.shareTarget(ctx, token)
	owner, allowed := s.shareOwner(ownerID, rootID)
	if !active || !allowed {
		return shareCard{}, false
	}
	access, _, err := s.shareAccess(ctx, id)
	if err != nil {
		return shareCard{}, false
	}
	if access.Mode != "anonymous" || access.CodeProof != "" {
		return s.shareCard(ctx, language, purpose, id, ""), true
	}
	root, release, err := s.openRoot(ctx, owner, rootID)
	if err != nil {
		return shareCard{}, false
	}
	defer release()
	var name string
	switch purpose {
	case "share":
		if link, err := s.store.GetVideoShare(ctx, id, time.Now().UnixMilli()); err == nil {
			name = s.managedVideoLabel(ctx, root, link.VideoID, ownerID).name
		}
	case "folder-share":
		if link, err := s.store.GetFolderShare(ctx, id, time.Now().UnixMilli()); err == nil {
			if location, ok := s.sharedFolderLocation(root, link); ok {
				name = path.Base(location)
				if location == "." {
					name = root.Config.Label
				}
			}
		}
	case "image-share":
		if link, err := s.store.GetImageShare(ctx, id, time.Now().UnixMilli()); err == nil {
			if target, code := imageTarget(root, link.Path, link.Version, link.Kind); code == "" && target == link.SharedImage {
				name = path.Base(link.Path)
			}
		}
	}
	return s.shareCard(ctx, language, purpose, id, name), name != ""
}

func readUnfurlBody(w http.ResponseWriter, r *http.Request) ([]byte, error) {
	defer r.Body.Close()
	return io.ReadAll(http.MaxBytesReader(w, r.Body, 64<<10))
}

func verifySlackUnfurl(r *http.Request, body []byte, secret string, now time.Time) bool {
	raw := r.Header.Get("X-Slack-Request-Timestamp")
	value, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || value < now.Unix()-300 || value > now.Unix()+300 {
		return false
	}
	digest := hmac.New(sha256.New, []byte(secret))
	digest.Write([]byte("v0:" + raw + ":"))
	digest.Write(body)
	expected := "v0=" + hex.EncodeToString(digest.Sum(nil))
	return hmac.Equal([]byte(r.Header.Get("X-Slack-Signature")), []byte(expected))
}

func (s *Server) slackUnfurl(w http.ResponseWriter, r *http.Request) {
	u := s.shareUnfurls
	if u == nil || u.slack == nil {
		http.NotFound(w, r)
		return
	}
	body, err := readUnfurlBody(w, r)
	if err != nil || !verifySlackUnfurl(r, body, u.slackSecret, time.Now()) {
		fail(w, r, "unauthorized")
		return
	}
	var event struct {
		Type      string         `json:"type"`
		Challenge string         `json:"challenge"`
		Team      string         `json:"team_id"`
		App       string         `json:"api_app_id"`
		ID        string         `json:"event_id"`
		Event     slackLinkEvent `json:"event"`
	}
	if json.Unmarshal(body, &event) != nil {
		fail(w, r, "invalid_request")
		return
	}
	if event.Type == "url_verification" && event.Challenge != "" && len(event.Challenge) <= 256 {
		send(w, http.StatusOK, map[string]string{"challenge": event.Challenge})
		return
	}
	if event.Team != u.slack.TeamID || event.App != u.slack.AppID {
		fail(w, r, "permission_denied")
		return
	}
	if event.Type != "event_callback" || event.Event.Type != "link_shared" {
		w.WriteHeader(http.StatusOK)
		return
	}
	if event.ID == "" || len(event.ID) > 80 || event.Event.Channel == "" || event.Event.Timestamp == "" {
		fail(w, r, "invalid_request")
		return
	}
	u.mu.Lock()
	defer u.mu.Unlock()
	now := time.Now()
	for key, expiration := range u.recent {
		if !expiration.After(now) {
			delete(u.recent, key)
		}
	}
	if u.recent[event.ID].After(now) {
		w.WriteHeader(http.StatusOK)
		return
	}
	select {
	case u.pending <- event.Event:
		if len(u.recent) < 512 {
			u.recent[event.ID] = now.Add(5 * time.Minute)
		}
		w.WriteHeader(http.StatusOK)
	default:
		w.WriteHeader(http.StatusServiceUnavailable)
	}
}

func (s *Server) runSlackUnfurls() {
	u := s.shareUnfurls
	for {
		select {
		case <-s.jobContext.Done():
			return
		case event := <-u.pending:
			ctx, cancel := context.WithTimeout(s.jobContext, 9*time.Second)
			if err := s.sendSlackUnfurl(ctx, u, event); err != nil && ctx.Err() == nil {
				slog.Warn("share_unfurl_delivery_failed", "platform", "slack")
			}
			cancel()
		}
	}
}

func (s *Server) sendSlackUnfurl(ctx context.Context, u *shareUnfurls, event slackLinkEvent) error {
	unfurls := map[string]any{}
	for _, link := range event.Links[:min(4, len(event.Links))] {
		card, ok := s.shareCardForLink(ctx, link.URL, "en")
		if !ok {
			continue
		}
		unfurls[link.URL] = map[string]any{"blocks": []any{
			map[string]any{"type": "section", "text": map[string]any{"type": "plain_text", "text": card.Title + "\n" + card.Description},
				"accessory": map[string]any{"type": "image", "image_url": card.Image, "alt_text": card.Site}},
		}}
	}
	if len(unfurls) == 0 {
		return nil
	}
	payload, _ := json.Marshal(map[string]any{"channel": event.Channel, "ts": event.Timestamp, "unfurls": unfurls})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, slackUnfurlURL, bytes.NewReader(payload))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+u.slackToken)
	response, err := u.client.Do(req)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	var result struct {
		OK bool `json:"ok"`
	}
	if response.StatusCode != http.StatusOK || json.NewDecoder(io.LimitReader(response.Body, 8192)).Decode(&result) != nil || !result.OK {
		return store.ErrConflict
	}
	return nil
}
