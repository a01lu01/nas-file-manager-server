package server

import (
	"context"
	"encoding/json"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/a01lu01/nas-file-manager-server/internal/config"
	"github.com/a01lu01/nas-file-manager-server/internal/nas"
	"github.com/a01lu01/nas-file-manager-server/internal/store"
)

// OA supplies rendered text only. There is intentionally no recipient, sender,
// HTML, URL fetch or template expansion surface in this request.
type accountNotice struct {
	Send            *bool  `json:"send"`
	Subject         string `json:"subject,omitempty"`
	Body            string `json:"body,omitempty"`
	IncludePassword bool   `json:"include_initial_password,omitempty"`
}

// The request fingerprint also covers the password opt-in. The message
// digest deliberately excludes it so retries can only reproduce the text.
func (n *accountNotice) digest() string {
	if n == nil {
		return ""
	}
	copy := *n
	copy.IncludePassword = false
	b, _ := json.Marshal(copy)
	return config.KeyHash(string(b))
}

func (n *accountNotice) validRetry(digest string) bool {
	return n.digest() == digest && (n == nil || n.Send != nil && *n.Send && !n.IncludePassword)
}

func (s *Server) validateNotice(n *accountNotice, opening bool, email, password string) string {
	if n == nil {
		return ""
	}
	if n.Send == nil {
		return "invalid_request"
	}
	if !*n.Send {
		if n.Subject != "" || n.Body != "" || n.IncludePassword {
			return "invalid_request"
		}
		return ""
	}
	if opening && !nas.WelcomeRecipient(email) || !opening && n.IncludePassword {
		return "invalid_request"
	}
	if !opening || n.Subject != "" || n.Body != "" {
		if strings.TrimSpace(n.Subject) == "" || strings.TrimSpace(n.Body) == "" || utf8.RuneCountInString(n.Subject) > 120 || utf8.RuneCountInString(n.Body) > 8000 ||
			strings.IndexFunc(n.Subject, unicode.IsControl) >= 0 || strings.IndexFunc(strings.ReplaceAll(n.Body, "\r\n", "\n"), func(r rune) bool { return unicode.IsControl(r) && r != '\n' && r != '\t' }) >= 0 {
			return "invalid_request"
		}
		if password != "" && (strings.Contains(n.Subject, password) || strings.Contains(n.Body, password)) {
			return "invalid_request"
		}
	}
	mail := s.config.WelcomeMailSettings()
	if mail == nil {
		return "capability_unavailable"
	}
	if n.IncludePassword && !mail.ShowPassword {
		return "permission_denied"
	}
	return ""
}

func (s *Server) noticeMail(n *accountNotice, first bool) *config.WelcomeMail {
	mail := s.config.WelcomeMailSettings()
	if mail == nil || n != nil && (n.Send == nil || !*n.Send) {
		return nil
	}
	mail.ShowPassword = first && mail.ShowPassword && (n == nil || n.IncludePassword)
	if n != nil && n.Body != "" {
		mail.Title = n.Subject
		mail.Body = n.Body
	}
	return mail
}

// Read the current local DSM identity and mailbox through the existing
// administrator session. Never redirect a pending notice to a changed email.
func (s *Server) accountMailbox(ctx context.Context, session *nas.AdminSession, cfg *config.AccountManagement, account nasAccount, expected string, allowDisabled bool) (string, error) {
	current, err := s.accountIdentity(cfg, account.Name)
	if err != nil || current.ID != account.ID {
		return "", store.ErrConflict
	}
	if err := s.ensureNotDSMAdministrator(ctx, session, account.Name); err != nil {
		return "", err
	}
	var got struct {
		Users []struct{ Name, Email, Expired string } `json:"users"`
	}
	if err := session.Call(ctx, "SYNO.Core.User", "get", map[string]any{"name": account.Name, "type": "local", "additional": []string{"email", "expired"}}, &got); err != nil {
		return "", err
	}
	if len(got.Users) != 1 {
		return "", store.ErrConflict
	}
	u := got.Users[0]
	if u.Name != account.Name || !nas.WelcomeRecipient(u.Email) || expected != "" && expected != u.Email || u.Expired == "" || !allowDisabled && !activeForMail(u.Expired) {
		return "", store.ErrConflict
	}
	if account.State != "" && displayNASAccountState(u.Expired) != account.State {
		return "", store.ErrConflict
	}
	return u.Email, nil
}

func (s *Server) deliverOpening(ctx context.Context, session *nas.AdminSession, cfg *config.AccountManagement, account nasAccount, email, password string, mail *config.WelcomeMail, notice *accountNotice) string {
	if notice != nil || mail.ShowPassword {
		if _, err := s.accountMailbox(ctx, session, cfg, account, email, false); err != nil {
			return "failed"
		}
	}
	if !mail.ShowPassword {
		password = ""
	}
	state, _ := nas.MailResult(s.sendWelcome(ctx, *mail, email, account.Name, password, account.Groups))
	return state
}
