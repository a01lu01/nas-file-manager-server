package nas

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"net/url"
	"time"

	"github.com/flynn/noise"
)

// On DSM 7 a successful password login can allow reads but deny local user
// creation with 105. Use the DSM 7 Noise IK exchange inside the existing TLS
// connection. Never reuse handshake state between logins.
func (s *AdminSession) prepareOpeningLogin(ctx context.Context, form url.Values) (func(string) error, error) {
	var info struct {
		Auth struct {
			Min int `json:"minVersion"`
			Max int `json:"maxVersion"`
		} `json:"SYNO.API.Auth"`
	}
	if err := s.request(ctx, "SYNO.API.Info", "query", "1", url.Values{"query": {"SYNO.API.Auth"}}, &info); err != nil {
		return nil, err
	}
	if info.Auth.Min < 1 || info.Auth.Min > info.Auth.Max || info.Auth.Min > 7 || info.Auth.Max < 6 {
		return nil, ErrUnavailable
	}
	if info.Auth.Max == 6 {
		return nil, nil
	}
	s.authVersion = "7"
	if err := s.request(ctx, "SYNO.API.Auth.UIConfig", "get", "1", url.Values{}, nil); err != nil {
		return nil, err
	}
	encoding := base64.RawURLEncoding.Strict()
	peer, err := encoding.DecodeString(s.cookie("_SSID"))
	if err != nil || len(peer) != noise.DH25519.DHLen() {
		return nil, ErrUnavailable
	}
	key, err := noise.DH25519.GenerateKeypair(rand.Reader)
	if err != nil {
		return nil, ErrUnavailable
	}
	hs, err := noise.NewHandshakeState(noise.Config{
		CipherSuite:   noise.NewCipherSuite(noise.DH25519, noise.CipherChaChaPoly, noise.HashBLAKE2b),
		Pattern:       noise.HandshakeIK,
		Initiator:     true,
		StaticKeypair: key,
		PeerStatic:    peer,
	})
	if err != nil {
		return nil, ErrUnavailable
	}
	payload, _ := json.Marshal(map[string]int64{"time": time.Now().Unix()})
	message, _, _, err := hs.WriteMessage(nil, payload)
	if err != nil {
		return nil, ErrUnavailable
	}
	form.Set("ik_message", encoding.EncodeToString(message))
	return func(reply string) error {
		if reply == "" || len(reply) > 4096 {
			return ErrUnavailable
		}
		raw, err := encoding.DecodeString(reply)
		if err != nil {
			return ErrUnavailable
		}
		if _, send, receive, err := hs.ReadMessage(nil, raw); err != nil || send == nil || receive == nil {
			return ErrUnavailable
		}
		return nil
	}, nil
}
