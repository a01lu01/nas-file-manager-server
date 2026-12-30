package nas

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/a01lu01/nas-file-manager-server/internal/config"
)

var ErrManagementRejected = errors.New("nas_management_rejected")

type DSMAdministration struct {
	config   config.AccountManagement
	client   *http.Client
	endpoint *url.URL
}

type AdminSession struct {
	endpoint    *url.URL
	client      *http.Client
	authVersion string
	sid         string
	token       string
}

func ManagementTLS(ca, hostname string) (*tls.Config, error) {
	settings := &tls.Config{MinVersion: tls.VersionTLS12, ServerName: hostname}
	if ca != "" {
		raw, err := os.ReadFile(ca)
		if err != nil || len(raw) > 1<<20 {
			return nil, ErrUnavailable
		}
		settings.RootCAs = x509.NewCertPool()
		if !settings.RootCAs.AppendCertsFromPEM(raw) {
			return nil, ErrUnavailable
		}
	}
	return settings, nil
}

func ReadPrivateSecret(filename string) (string, error) {
	reader, err := os.Open(filename)
	if err != nil {
		return "", ErrUnavailable
	}
	defer reader.Close()
	info, err := reader.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 || info.Size() > 4096 {
		return "", ErrUnavailable
	}
	value, err := io.ReadAll(io.LimitReader(reader, 4097))
	secret := strings.TrimRight(string(value), "\r\n")
	if err != nil || len(value) > 4096 || secret == "" || strings.ContainsAny(secret, "\x00\r\n") {
		return "", ErrUnavailable
	}
	return secret, nil
}

func NewDSMAdministration(cfg config.AccountManagement) (*DSMAdministration, error) {
	base, err := url.Parse(cfg.DSMURL)
	if err != nil || base.Scheme != "https" || base.Hostname() == "" || base.User != nil || base.RawQuery != "" || base.Fragment != "" {
		return nil, ErrUnavailable
	}
	tlsConfig, err := ManagementTLS(cfg.CAFile, base.Hostname())
	if err != nil {
		return nil, err
	}
	client := &http.Client{Timeout: 8 * time.Second, Transport: &http.Transport{
		TLSClientConfig: tlsConfig, MaxIdleConns: 2, MaxIdleConnsPerHost: 2, IdleConnTimeout: 25 * time.Second,
	}, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	base.Path = "/webapi/entry.cgi"
	return &DSMAdministration{config: cfg, client: client, endpoint: base}, nil
}

func (a *DSMAdministration) Login(ctx context.Context) (*AdminSession, error) {
	return a.login(ctx, false)
}

// LoginForAccountCreation negotiates the DSM management session before any
// changes. A rejected write must never trigger a second login or another write.
func (a *DSMAdministration) LoginForAccountCreation(ctx context.Context) (*AdminSession, error) {
	return a.login(ctx, true)
}

func (a *DSMAdministration) login(ctx context.Context, opening bool) (*AdminSession, error) {
	password, err := ReadPrivateSecret(a.config.PasswordFile)
	if err != nil {
		return nil, err
	}
	jar, err := cookiejar.New(nil)
	if err != nil {
		return nil, ErrUnavailable
	}
	client := *a.client
	client.Jar = jar
	session := &AdminSession{endpoint: a.endpoint, client: &client, authVersion: "6"}
	form := url.Values{"account": {a.config.Username}, "passwd": {password}, "session": {"NFMAccountManagement"},
		"format": {"cookie"}, "enable_syno_token": {"yes"}}
	var verifyReply func(string) error
	if opening {
		verifyReply, err = session.prepareOpeningLogin(ctx, form)
		if err != nil {
			return nil, err
		}
	}
	var result struct {
		SID   string `json:"sid"`
		Token string `json:"synotoken"`
		Reply string `json:"ik_message"`
	}
	if err := session.request(ctx, "SYNO.API.Auth", "login", session.authVersion, form, &result); err != nil {
		return nil, err
	}
	// Some legacy DSM versions return a SID without setting an id cookie.
	if session.cookie("id") == "" {
		if result.SID == "" || len(result.SID) > 1024 || strings.ContainsAny(result.SID, "\x00\r\n") {
			return nil, ErrUnavailable
		}
		session.sid = result.SID
	}
	if len(result.Token) > 1024 || strings.ContainsAny(result.Token, "\x00\r\n") {
		session.Close()
		return nil, ErrUnavailable
	}
	session.token = result.Token
	if verifyReply != nil && (session.sid != "" || session.token == "" || verifyReply(result.Reply) != nil) {
		session.Close()
		return nil, ErrUnavailable
	}
	return session, nil
}

func (s *AdminSession) cookie(name string) string {
	for _, cookie := range s.client.Jar.Cookies(s.endpoint) {
		if cookie.Name == name {
			return cookie.Value
		}
	}
	return ""
}

func (a *DSMAdministration) Close() { a.client.CloseIdleConnections() }

func (s *AdminSession) Close() {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	_ = s.request(ctx, "SYNO.API.Auth", "logout", s.authVersion, url.Values{"session": {"NFMAccountManagement"}}, nil)
}

func (s *AdminSession) CreateLocalAccount(ctx context.Context, name, password, email, description string) error {
	return s.Call(ctx, "SYNO.Core.User", "create", map[string]any{
		"name": name, "password": password, "email": email, "description": description,
		"expired": "normal", "cannot_chg_passwd": false, "notify_by_email": false,
	}, nil)
}

func (s *AdminSession) Call(ctx context.Context, api, method string, fields map[string]any, target any) error {
	form := url.Values{}
	for name, value := range fields {
		encoded, err := json.Marshal(value)
		if err != nil {
			return ErrUnavailable
		}
		form.Set(name, string(encoded))
	}
	return s.request(ctx, api, method, "1", form, target)
}

func (s *AdminSession) request(ctx context.Context, api, method, version string, values url.Values, target any) error {
	values.Set("api", api)
	values.Set("method", method)
	values.Set("version", version)
	if s.sid != "" {
		values.Set("_sid", s.sid)
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, s.endpoint.String(), strings.NewReader(values.Encode()))
	if err != nil {
		return ErrUnavailable
	}
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	if s.token != "" {
		request.Header.Set("X-SYNO-TOKEN", s.token)
	}
	response, err := s.client.Do(request)
	if err != nil {
		return ErrUnavailable
	}
	defer response.Body.Close()
	if response.StatusCode == http.StatusUnauthorized || response.StatusCode == http.StatusForbidden {
		return ErrUnauthorized
	}
	if response.StatusCode != http.StatusOK {
		return ErrUnavailable
	}
	body, err := io.ReadAll(io.LimitReader(response.Body, (2<<20)+1))
	if err != nil || len(body) > 2<<20 {
		return ErrUnavailable
	}
	var result struct {
		Success bool            `json:"success"`
		Data    json.RawMessage `json:"data"`
		Error   struct {
			Code int `json:"code"`
		} `json:"error"`
	}
	if json.Unmarshal(body, &result) != nil {
		return ErrUnavailable
	}
	if !result.Success {
		if api == "SYNO.Core.User" && method == "create" {
			slog.Warn("nas_account_create_rejected", "dsm_code", result.Error.Code)
		}
		switch result.Error.Code {
		case 105, 106, 107, 119:
			return ErrUnauthorized
		case 102, 103, 104:
			return ErrUnavailable
		default:
			return ErrManagementRejected
		}
	}
	if target != nil && json.Unmarshal(result.Data, target) != nil {
		return ErrUnavailable
	}
	return nil
}
