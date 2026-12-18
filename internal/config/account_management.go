package config

import (
	"errors"
	"net"
	"net/mail"
	"net/url"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

// AccountOperations 定义 NAS 账号管理模块支持的全部操作权限。
var AccountOperations = []string{"read", "create", "groups", "permissions", "profile", "credentials", "state"}

// ValidAccountOperation 判断单个账号管理操作名是否合法。
func ValidAccountOperation(operation string) bool {
	return slices.Contains(AccountOperations, operation)
}

// ValidAccountOperations 校验账号管理操作列表是否去重且均在允许集合内。
func ValidAccountOperations(operations []string) bool {
	if len(operations) > len(AccountOperations) {
		return false
	}
	seen := map[string]bool{}
	for _, operation := range operations {
		if !ValidAccountOperation(operation) || seen[operation] {
			return false
		}
		seen[operation] = true
	}
	return true
}

type AccountManagement struct {
	DSMURL         string              `json:"dsm_url"`
	Username       string              `json:"username"`
	PasswordFile   string              `json:"password_file"`
	CAFile         string              `json:"ca_file,omitempty"`
	UsersPrefix    string              `json:"user_prefix,omitempty"`
	ProtectedUsers []string            `json:"protected_users,omitempty"`
	Groups         []string            `json:"groups,omitempty"`
	Shares         []string            `json:"shares,omitempty"`
	ACLRoots       map[string]string   `json:"acl_roots,omitempty"`
	Applications   map[string][]string `json:"applications,omitempty"`
	WelcomeMail    *WelcomeMail        `json:"welcome_mail,omitempty"`
}

type WelcomeMail struct {
	Address      string `json:"address"`
	From         string `json:"from"`
	Username     string `json:"username,omitempty"`
	PasswordFile string `json:"password_file,omitempty"`
	CAFile       string `json:"ca_file,omitempty"`
	ImplicitTLS  bool   `json:"implicit_tls,omitempty"`
	ShowPassword bool   `json:"show_password,omitempty"`
	Website      string `json:"website"`
}

var managedAccountName = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._-]{0,63}$`)

// AllowsUser 判断用户名是否符合账号命名规则、可选前缀约束与受保护名单拦截。
func (m AccountManagement) AllowsUser(name string) bool {
	if !managedAccountName.MatchString(name) {
		return false
	}
	if m.UsersPrefix != "" && !strings.HasPrefix(strings.ToLower(name), strings.ToLower(m.UsersPrefix)) {
		return false
	}
	if strings.EqualFold(name, m.Username) ||
		strings.EqualFold(name, "admin") ||
		strings.EqualFold(name, "guest") ||
		strings.EqualFold(name, "root") {
		return false
	}
	for _, protected := range m.ProtectedUsers {
		if strings.EqualFold(name, protected) {
			return false
		}
	}
	return true
}

func httpsAddress(text string) (*url.URL, bool) {
	u, err := url.Parse(text)
	return u, err == nil && u.Scheme == "https" && u.Hostname() != "" && u.User == nil &&
		u.RawQuery == "" && u.Fragment == "" && u.RawPath == "" && !strings.ContainsAny(text, "\r\n")
}

func validManagementFile(name string, optional bool) bool {
	return optional && name == "" || filepath.IsAbs(name) && filepath.Clean(name) != "/" && !strings.ContainsAny(name, "\r\n\x00")
}

func (m AccountManagement) Validate() error {
	invalid := errors.New("config_invalid_account_management")
	u, ok := httpsAddress(m.DSMURL)
	if !ok || u.Path != "" && u.Path != "/" || m.Username == "" || strings.ContainsAny(m.Username, "\x00\r\n") ||
		!validManagementFile(m.PasswordFile, false) || !validManagementFile(m.CAFile, true) ||
		(m.UsersPrefix != "" && (!managedAccountName.MatchString(m.UsersPrefix) || len(m.UsersPrefix) > 32)) ||
		len(m.ProtectedUsers) > 256 || len(m.Groups) > 64 || len(m.Shares) > 64 || len(m.Applications) > 64 {
		return invalid
	}
	seenProtected := map[string]bool{}
	for _, value := range m.ProtectedUsers {
		key := strings.ToLower(value)
		if value == "" || len(value) > 64 || strings.TrimSpace(value) != value || strings.ContainsAny(value, "/\\\x00\n\r") || seenProtected[key] {
			return invalid
		}
		seenProtected[key] = true
	}
	for _, list := range [][]string{m.Groups, m.Shares} {
		seen := map[string]bool{}
		for _, value := range list {
			key := strings.ToLower(value)
			if value == "" || len(value) > 256 || strings.TrimSpace(value) != value || strings.ContainsAny(value, "/\\\x00\n\r") || seen[key] {
				return invalid
			}
			seen[key] = true
		}
	}
	for _, group := range m.Groups {
		if strings.EqualFold(group, "administrators") || strings.EqualFold(group, "root") {
			return invalid
		}
	}
	for id, operations := range m.Applications {
		if !ValidID(id) || len(operations) == 0 || !ValidAccountOperations(operations) {
			return invalid
		}
	}
	if mailConfig := m.WelcomeMail; mailConfig != nil {
		host, port, err := net.SplitHostPort(mailConfig.Address)
		_, websiteOK := httpsAddress(mailConfig.Website)
		address, mailErr := mail.ParseAddress(mailConfig.From)
		if err != nil || host == "" || port == "" || !websiteOK || mailErr != nil ||
			address.Address != mailConfig.From || strings.ContainsAny(mailConfig.From, "\r\n") ||
			!validManagementFile(mailConfig.CAFile, true) ||
			!validManagementFile(mailConfig.PasswordFile, mailConfig.Username == "") ||
			(mailConfig.Username == "") != (mailConfig.PasswordFile == "") {
			return invalid
		}
	}
	return nil
}
