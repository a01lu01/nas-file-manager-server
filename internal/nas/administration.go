package nas

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/a01lu01/nas-file-manager-server/internal/config"
)

var ErrManagementRejected = errors.New("nas_management_rejected")

type DSMAdministration struct {
	config config.AccountManagement
	client *http.Client
}

type AdminSession struct {
	manager *DSMAdministration
	sid     string
	token   string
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

func readManagementSecret(filename string) (string, error) {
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
	if err != nil {
		return nil, ErrUnavailable
	}
	tlsConfig, err := ManagementTLS(cfg.CAFile, base.Hostname())
	if err != nil {
		return nil, err
	}
	client := &http.Client{Timeout: 8 * time.Second, Transport: &http.Transport{
		TLSClientConfig: tlsConfig, MaxIdleConns: 2, MaxIdleConnsPerHost: 2, IdleConnTimeout: 25 * time.Second,
	}, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	return &DSMAdministration{config: cfg, client: client}, nil
}

func (a *DSMAdministration) Login(ctx context.Context) (*AdminSession, error) {
	password, err := readManagementSecret(a.config.PasswordFile)
	if err != nil {
		return nil, err
	}
	session := &AdminSession{manager: a}
	form := url.Values{"account": {a.config.Username}, "passwd": {password}, "session": {"NFMAccountManagement"},
		"format": {"sid"}, "enable_syno_token": {"yes"}}
	var result struct {
		SID   string `json:"sid"`
		Token string `json:"synotoken"`
	}
	if err := session.request(ctx, "SYNO.API.Auth", "login", "6", form, &result); err != nil {
		return nil, err
	}
	if result.SID == "" || len(result.SID) > 1024 || len(result.Token) > 1024 ||
		strings.ContainsAny(result.Token, "\x00\r\n") {
		return nil, ErrUnavailable
	}
	session.sid, session.token = result.SID, result.Token
	return session, nil
}

func (a *DSMAdministration) Close() { a.client.CloseIdleConnections() }

func (s *AdminSession) Close() {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	_ = s.request(ctx, "SYNO.API.Auth", "logout", "6", url.Values{"session": {"NFMAccountManagement"}}, nil)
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
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(s.manager.config.DSMURL, "/")+"/webapi/entry.cgi", strings.NewReader(values.Encode()))
	if err != nil {
		return ErrUnavailable
	}
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	if s.token != "" {
		request.Header.Set("X-SYNO-TOKEN", s.token)
	}
	response, err := s.manager.client.Do(request)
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
