package server

import (
	"github.com/a01lu01/nas-file-manager-server/internal/config"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
)

func TestNoticeGuards(t *testing.T) {
	s := &Server{}
	no, yes := false, true
	email := "fixture@example.test"
	n := &accountNotice{Send: &yes, Subject: "Test", Body: "Hello\nworld"}
	if s.validateNotice(n, true, email, "") != "capability_unavailable" {
		t.Fatal("missing SMTP")
	}
	s.config.Administration = &config.Administration{Accounts: &config.AccountManagement{WelcomeMail: &config.WelcomeMail{}}}
	for _, invalid := range []accountNotice{{}, {Send: &no, Body: "unexpected"}, {Send: &yes, Subject: "only"}, {Send: &yes, Subject: "bad\nBcc", Body: "hi"}, {Send: &yes, Subject: "title", Body: "hi\nsecret"}, {Send: &yes, Subject: "test", Body: strings.Repeat("文", 8001)}} {
		if s.validateNotice(&invalid, true, email, "secret") != "invalid_request" {
			t.Fatal("accepted invalid notice")
		}
	}
	if s.validateNotice(n, true, "", "") != "invalid_request" || s.validateNotice(n, false, "", "") != "" {
		t.Fatal("mailbox selection")
	}
	n.IncludePassword = true
	if s.validateNotice(n, true, email, "") != "permission_denied" || s.validateNotice(n, false, "", "") != "invalid_request" || n.validRetry(n.digest()) {
		t.Fatal("password policy")
	}
	s.config.Administration.Accounts.WelcomeMail.ShowPassword = true
	n.IncludePassword = false
	if s.noticeMail(n, true).ShowPassword || !s.noticeMail(nil, true).ShowPassword || s.noticeMail(&accountNotice{Send: &no}, true) != nil {
		t.Fatal("per-request opt-in or opt-out failed")
	}
}

func TestSettingsSeparateReviewMailFromWelcomePolicy(t *testing.T) {
	f := newFixture(t)
	for _, enable := range []bool{false, true} {
		c := f.cfg.Snapshot()
		if enable {
			c.SMTP = &config.SMTP{From: "fixture@example.test", Address: "smtp.example.test:465", ImplicitTLS: true}
		}
		c.DataDirectory = filepath.Join(t.TempDir(), "db")
		s, err := New(c, f.configPath)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { s.Close() })
		w := httptest.NewRecorder()
		r := httptest.NewRequest("GET", "/api/v1/admin/settings", nil)
		r.Header.Set("Authorization", "Bearer "+f.adminKey)
		s.ServeHTTP(w, r)
		if w.Code != 200 || strings.Contains(w.Body.String(), `"media_mail":true`) != enable || !strings.Contains(w.Body.String(), `"media_mail_default":false`) || s.config.WelcomeMailSettings() != nil {
			t.Fatal("wrong SMTP capability")
		}
	}
}

func TestAccountCallPathsRedactIdentity(t *testing.T) {
	for path, want := range map[string]string{
		"nas/accounts/ExampleSurname/state":                             "account_state",
		"nas/accounts/ExampleSurname/state/retry-mail":                  "account_notice_retry",
		"nas/account-batches/ExampleBatch/items/ExampleItem/retry-mail": "account_notice_retry",
		"nas/accounts/ExampleSurname/ExampleUnknown":                    "app_api",
	} {
		sanitized, op := sanitizeCallPath("POST", "/nfm/api/v1/"+path)
		if strings.Contains(sanitized+op, "Example") || op != want {
			t.Fatal(sanitized, op)
		}
	}
}
