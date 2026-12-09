package server

import (
	"context"
	"crypto"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"io"
	"math/big"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"
)

const botIssuer = "https://api.botframework.com"
const botSigningKeys = "https://login.botframework.com/v1/.well-known/keys"

type teamCardAuth struct {
	app    string
	client *http.Client
	mu     sync.Mutex
	keys   map[string]*rsa.PublicKey
	loaded time.Time
	last   time.Time
}

func (a *teamCardAuth) key(ctx context.Context, kid string, now time.Time) *rsa.PublicKey {
	a.mu.Lock()
	defer a.mu.Unlock()
	if now.Sub(a.loaded) < 24*time.Hour && a.keys[kid] != nil {
		return a.keys[kid]
	}
	if now.Sub(a.last) < time.Minute {
		return nil
	}
	a.last = now
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, botSigningKeys, nil)
	if err != nil {
		return nil
	}
	res, err := a.client.Do(req)
	if err != nil {
		return nil
	}
	defer res.Body.Close()
	var set struct {
		Keys []struct {
			KID, Kty, N, E string
			Endorsements   []string `json:"endorsements"`
		} `json:"keys"`
	}
	if res.StatusCode != http.StatusOK || json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(&set) != nil || len(set.Keys) > 64 {
		return nil
	}
	keys := make(map[string]*rsa.PublicKey)
	for _, item := range set.Keys {
		if item.Kty != "RSA" || !slices.Contains(item.Endorsements, "msteams") {
			continue
		}
		modulus, nerr := base64.RawURLEncoding.DecodeString(item.N)
		exponent, eerr := base64.RawURLEncoding.DecodeString(item.E)
		n, e := new(big.Int).SetBytes(modulus), new(big.Int).SetBytes(exponent)
		if nerr == nil && eerr == nil && n.BitLen() >= 2048 && n.BitLen() <= 4096 && e.IsInt64() && e.Int64() >= 3 && e.Int64() <= 1<<31-1 {
			keys[item.KID] = &rsa.PublicKey{N: n, E: int(e.Int64())}
		}
	}
	a.keys, a.loaded = keys, now
	return keys[kid]
}

func (a *teamCardAuth) valid(ctx context.Context, header, service string, now time.Time) bool {
	raw, ok := strings.CutPrefix(header, "Bearer ")
	if !ok || len(raw) > 8192 || service == "" {
		return false
	}
	parts := strings.Split(raw, ".")
	if len(parts) != 3 {
		return false
	}
	var head struct{ Alg, Kid string }
	var claims struct {
		Iss        string `json:"iss"`
		Aud        string `json:"aud"`
		ServiceURL string `json:"serviceurl"`
		Exp        int64  `json:"exp"`
		Nbf        int64  `json:"nbf"`
	}
	binary, err := base64.RawURLEncoding.Strict().DecodeString(parts[0])
	if err != nil || json.Unmarshal(binary, &head) != nil || head.Alg != "RS256" || head.Kid == "" || len(head.Kid) > 128 {
		return false
	}
	binary, err = base64.RawURLEncoding.Strict().DecodeString(parts[1])
	if err != nil || json.Unmarshal(binary, &claims) != nil || claims.Iss != botIssuer || claims.Aud != a.app ||
		claims.ServiceURL != service || claims.Exp <= now.Unix()-300 || claims.Nbf > now.Unix()+300 || claims.Exp <= claims.Nbf {
		return false
	}
	signature, err := base64.RawURLEncoding.Strict().DecodeString(parts[2])
	if err != nil {
		return false
	}
	key := a.key(ctx, head.Kid, now)
	digest := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	return key != nil && rsa.VerifyPKCS1v15(key, crypto.SHA256, digest[:], signature) == nil
}

func (s *Server) teamsUnfurl(w http.ResponseWriter, r *http.Request) {
	u := s.shareUnfurls
	if u == nil || u.teams == nil {
		http.NotFound(w, r)
		return
	}
	body, err := readUnfurlBody(w, r)
	var activity struct {
		Type       string `json:"type"`
		Name       string `json:"name"`
		Channel    string `json:"channelId"`
		ServiceURL string `json:"serviceUrl"`
		Locale     string `json:"locale"`
		Value      struct {
			URL string `json:"url"`
		} `json:"value"`
	}
	if err != nil || json.Unmarshal(body, &activity) != nil || activity.Type != "invoke" ||
		activity.Name != "composeExtension/queryLink" || activity.Channel != "msteams" {
		fail(w, r, "invalid_request")
		return
	}
	service, err := url.Parse(activity.ServiceURL)
	if err != nil || service.Scheme != "https" || service.Host == "" || service.User != nil {
		fail(w, r, "invalid_request")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	if !u.teams.valid(ctx, r.Header.Get("Authorization"), activity.ServiceURL, time.Now()) {
		fail(w, r, "unauthorized")
		return
	}
	result := map[string]any{"type": "result", "attachmentLayout": "list", "attachments": []any{}}
	if card, ok := s.shareCardForLink(ctx, activity.Value.URL, playbackText(activity.Locale).Language); ok {
		const contentType = "application/vnd.microsoft.card.thumbnail"
		content := map[string]any{"title": card.Title, "text": card.Description,
			"images":  []any{map[string]string{"url": card.Image, "alt": card.Site}},
			"buttons": []any{map[string]string{"type": "openUrl", "title": card.Site, "value": card.URL}}}
		attachment := map[string]any{"contentType": contentType, "content": content}
		result["attachments"] = []any{map[string]any{"contentType": contentType, "content": content, "preview": attachment}}
	}
	send(w, http.StatusOK, map[string]any{"composeExtension": result})
}
