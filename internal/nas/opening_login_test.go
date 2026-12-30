package nas

import (
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/flynn/noise"
)

func TestOpeningLoginNegotiatesBeforeWritingAndNeverReplays(t *testing.T) {
	for _, tc := range []struct {
		name                     string
		logins, creates, logouts int32
		want                     error
	}{
		{"created", 1, 1, 1, nil},
		{"create denied", 1, 1, 1, ErrUnauthorized},
		{"no version", 0, 0, 0, ErrUnavailable},
		{"no public key", 0, 0, 0, ErrUnavailable},
		{"invalid public key", 0, 0, 0, ErrUnavailable},
		{"login denied", 1, 0, 0, ErrUnauthorized},
		{"missing reply", 1, 0, 1, ErrUnavailable},
		{"invalid reply", 1, 0, 1, ErrUnavailable},
		{"missing csrf", 1, 0, 1, ErrUnavailable},
		{"missing cookie", 1, 0, 1, ErrUnavailable},
	} {
		t.Run(tc.name, func(t *testing.T) {
			peer, err := noise.DH25519.GenerateKeypair(rand.Reader)
			if err != nil {
				t.Fatal(err)
			}
			var logins, creates, logouts atomic.Int32
			backend := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != "POST" || r.URL.Path != "/webapi/entry.cgi" || r.URL.RawQuery != "" || r.ParseForm() != nil {
					t.Error("unexpected DSM transport")
					w.WriteHeader(http.StatusBadRequest)
					return
				}
				method := r.Form.Get("api") + ":" + r.Form.Get("method")
				if method != "SYNO.API.Auth:login" && (r.Form.Has("account") || r.Form.Has("passwd") || r.Form.Has("ik_message")) {
					t.Error("login fields outside login")
				}
				deny := func() {
					_ = json.NewEncoder(w).Encode(map[string]any{"success": false, "error": map[string]int{"code": 105}})
				}
				data := map[string]any{}
				switch method {
				case "SYNO.API.Info:query":
					if r.Form.Get("query") != "SYNO.API.Auth" || r.Header.Get("Cookie") != "" {
						t.Error("bad discovery request")
					}
					if tc.name != "no version" {
						data["SYNO.API.Auth"] = map[string]int{"minVersion": 1, "maxVersion": 7}
					}
				case "SYNO.API.Auth.UIConfig:get":
					if tc.name != "no public key" {
						value := base64.RawURLEncoding.EncodeToString(peer.Public)
						if tc.name == "invalid public key" {
							value = "invalid"
						}
						http.SetCookie(w, &http.Cookie{Name: "_SSID", Value: value, Path: "/", Secure: true})
					}
				case "SYNO.API.Auth:login":
					logins.Add(1)
					if r.Form.Get("version") != "7" || r.Form.Get("account") != "fixture-manager" || r.Form.Get("passwd") != "fixture-only" || r.Form.Get("enable_syno_token") != "yes" {
						t.Error("missing DSM 7 credentials or unexpected downgrade")
					}
					if tc.name == "login denied" {
						deny()
						return
					}
					reply, ok := openingReply(t, peer, r.Form.Get("ik_message"))
					if !ok {
						w.WriteHeader(http.StatusBadRequest)
						return
					}
					if tc.name != "missing cookie" {
						http.SetCookie(w, &http.Cookie{Name: "id", Value: "session-cookie", Path: "/", Secure: true})
					}
					data["sid"] = "session-id"
					if tc.name != "missing csrf" {
						data["synotoken"] = "csrf-token"
					}
					if tc.name != "missing reply" {
						if tc.name == "invalid reply" {
							reply[len(reply)-1] ^= 1
						}
						data["ik_message"] = base64.RawURLEncoding.EncodeToString(reply)
					}
				case "SYNO.Core.User:create":
					creates.Add(1)
					cookie, err := r.Cookie("id")
					if err != nil || cookie.Value != "session-cookie" || r.Form.Has("_sid") || r.Header.Get("X-Syno-Token") != "csrf-token" ||
						r.Form.Get("name") != `"trial"` || r.Form.Get("password") != `"initial-test"` || r.Form.Get("expired") != `"normal"` {
						t.Error("missing authenticated account creation fields")
					}
					if tc.name == "create denied" {
						deny()
						return
					}
				case "SYNO.API.Auth:logout":
					logouts.Add(1)
					if r.Form.Get("version") != "7" || r.Form.Get("session") != "NFMAccountManagement" {
						t.Error("logout must close the same session")
					}
				default:
					t.Error("unexpected DSM call")
				}
				_ = json.NewEncoder(w).Encode(map[string]any{"success": true, "data": data})
			}))
			defer backend.Close()
			admin := testDSMAdministration(t, backend)
			session, err := admin.LoginForAccountCreation(t.Context())
			if err == nil {
				err = session.CreateLocalAccount(t.Context(), "trial", "initial-test", "qa@example.test", "")
				session.Close()
			}
			if !errors.Is(err, tc.want) || logins.Load() != tc.logins || creates.Load() != tc.creates || logouts.Load() != tc.logouts {
				t.Fatalf("error %v, login/create/logout %d/%d/%d", err, logins.Load(), creates.Load(), logouts.Load())
			}
		})
	}
}

func openingReply(t *testing.T, peer noise.DHKey, message string) ([]byte, bool) {
	t.Helper()
	hs, err := noise.NewHandshakeState(noise.Config{
		CipherSuite: noise.NewCipherSuite(noise.DH25519, noise.CipherChaChaPoly, noise.HashBLAKE2b),
		Pattern:     noise.HandshakeIK, StaticKeypair: peer,
	})
	if err != nil {
		t.Error(err)
		return nil, false
	}
	raw, err := base64.RawURLEncoding.DecodeString(message)
	if err != nil {
		t.Error("invalid login envelope")
		return nil, false
	}
	payload, _, _, err := hs.ReadMessage(nil, raw)
	var stamp struct{ Time int64 }
	if err != nil || json.Unmarshal(payload, &stamp) != nil || time.Now().Unix()-stamp.Time > 30 || stamp.Time > time.Now().Unix()+1 {
		t.Error("invalid DSM login timestamp")
		return nil, false
	}
	reply, _, _, err := hs.WriteMessage(nil, nil)
	if err != nil {
		t.Error(err)
		return nil, false
	}
	return reply, true
}
