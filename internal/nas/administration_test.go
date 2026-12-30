package nas

import (
	"encoding/json"
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/a01lu01/nas-file-manager-server/internal/config"
)

func TestDSMAdministrationKeepsSessionCookiesAndCSRFTokenIsolated(t *testing.T) {
	var logins atomic.Int32
	backend := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := r.ParseForm(); err != nil {
			t.Error(err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		var data any = map[string]string{}
		if r.Form.Get("method") == "login" {
			if r.URL.Path != "/webapi/entry.cgi" || r.URL.RawQuery != "" ||
				r.Form.Get("format") != "cookie" || r.Form.Get("enable_syno_token") != "yes" || r.Header.Get("Cookie") != "" {
				t.Error("login used unexpected session transport")
			}
			id := strconv.FormatInt(int64(logins.Add(1)), 10)
			http.SetCookie(w, &http.Cookie{Name: "id", Value: "cookie-" + id, Path: "/webapi", Secure: true, HttpOnly: true})
			data = map[string]string{"synotoken": "csrf-" + id, "sid": "unused-body-sid"}
		} else {
			cookie, err := r.Cookie("id")
			id, csrf := strings.CutPrefix(r.Header.Get("X-Syno-Token"), "csrf-")
			if err != nil || !csrf || cookie.Value != "cookie-"+id || r.Form.Get("_sid") != "" || r.URL.RawQuery != "" {
				t.Error("missing cookie or CSRF token, or used a duplicate SID")
				_ = json.NewEncoder(w).Encode(map[string]any{"success": false, "error": map[string]int{"code": 119}})
				return
			}
			data = map[string]string{"session": cookie.Value}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"success": true, "data": data})
	}))
	defer backend.Close()
	admin := testDSMAdministration(t, backend)
	first, err := admin.Login(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer first.Close()
	second, err := admin.Login(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer second.Close()
	for i, session := range []*AdminSession{first, second, first} {
		var result struct{ Session string }
		err := session.Call(t.Context(), "SYNO.Core.User", "get", map[string]any{"name": "fixture-account"}, &result)
		if err != nil || result.Session != "cookie-"+strconv.Itoa(1+i%2) {
			t.Fatal(result, err)
		}
	}
}

func testDSMAdministration(t *testing.T, backend *httptest.Server) *DSMAdministration {
	t.Helper()
	dir := t.TempDir()
	ca, secret := filepath.Join(dir, "ca.pem"), filepath.Join(dir, "dsm-password")
	if err := os.WriteFile(ca, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: backend.Certificate().Raw}), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(secret, []byte("fixture-only"), 0600); err != nil {
		t.Fatal(err)
	}
	admin, err := NewDSMAdministration(config.AccountManagement{DSMURL: backend.URL + "/", Username: "fixture-manager", CAFile: ca, PasswordFile: secret})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(admin.Close)
	return admin
}
