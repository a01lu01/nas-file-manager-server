package config

import (
	"errors"
	"net/url"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

// AccountOperations 定义 NAS 账号管理模块支持的全部操作权限。
var AccountOperations = []string{"read", "create", "groups", "permissions", "profile", "credentials", "state", "profile_read", "access_read", "mail_send", "mail_read", "history_read", "expiration_read", "expiration_write", "login_read", "group_manage", "batch_notify", "temporary_grants"}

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
	GroupsSource   string              `json:"groups_source,omitempty"`
	Groups         []string            `json:"groups,omitempty"`
	ExcludedGroups []string            `json:"excluded_groups,omitempty"`
	Shares         []string            `json:"shares,omitempty"`
	ACLRoots       map[string]string   `json:"acl_roots,omitempty"`
	Applications   map[string][]string `json:"applications,omitempty"`
	WelcomeMail    *WelcomeMail        `json:"welcome_mail,omitempty"`
}

// hardExcludedGroups 定义永久禁止纳入管理范围的 DSM 内置群组（大小写不敏感）。
var hardExcludedGroups = []string{"administrators", "users", "http", "root"}

// EffectiveGroupsSource 返回生效的群组来源模式（默认 "static"，配置为 "dsm" 时返回 "dsm"）。
func (m AccountManagement) EffectiveGroupsSource() string {
	if m.GroupsSource == "dsm" {
		return "dsm"
	}
	return "static"
}

// UsesDSMGroups 判断是否启用了实时读取 DSM 本地群组的模式。
func (m AccountManagement) UsesDSMGroups() bool {
	return m.GroupsSource == "dsm"
}

// AllowsGroupName 判断群组名是否合法且未被永久硬排除列表与 excluded_groups 屏蔽。
func (m AccountManagement) AllowsGroupName(name string) bool {
	if name == "" || len(name) > 256 || strings.TrimSpace(name) != name || strings.ContainsAny(name, "/\\\x00\n\r") {
		return false
	}
	for _, blocked := range hardExcludedGroups {
		if strings.EqualFold(name, blocked) {
			return false
		}
	}
	for _, excluded := range m.ExcludedGroups {
		if strings.EqualFold(name, excluded) {
			return false
		}
	}
	return true
}

type WelcomeMail struct {
	// Request-only plain text. Never included in deployment or task JSON.
	Body         string `json:"-"`
	Address      string `json:"address"`
	From         string `json:"from"`
	Username     string `json:"username,omitempty"`
	PasswordFile string `json:"password_file,omitempty"`
	CAFile       string `json:"ca_file,omitempty"`
	ImplicitTLS  bool   `json:"implicit_tls,omitempty"`
	ShowPassword bool   `json:"show_password,omitempty"`
	Website      string `json:"website"`
	Title        string `json:"title,omitempty"`
}

const DefaultWelcomeMailTitle = "NAS 账号已开通"

// EffectiveTitle 返回欢迎邮件的主题与正文首句；未配置时回退默认文案。
func (m WelcomeMail) EffectiveTitle() string {
	if trimmed := strings.TrimSpace(m.Title); trimmed != "" {
		return trimmed
	}
	return DefaultWelcomeMailTitle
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
		(m.GroupsSource != "" && m.GroupsSource != "static" && m.GroupsSource != "dsm") ||
		(m.GroupsSource == "dsm" && len(m.Groups) > 0) ||
		len(m.ProtectedUsers) > 256 || len(m.Groups) > 64 || len(m.ExcludedGroups) > 64 || len(m.Shares) > 64 || len(m.Applications) > 64 {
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
	for _, list := range [][]string{m.Groups, m.ExcludedGroups, m.Shares} {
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
		_, websiteOK := httpsAddress(mailConfig.Website)
		transport := mailConfig.Transport()
		title := mailConfig.Title
		titleTrimmed := strings.TrimSpace(title)
		titleOK := title == "" || (titleTrimmed != "" && len([]rune(titleTrimmed)) <= 120 && !strings.ContainsAny(title, "\x00\r\n"))
		if !websiteOK || !titleOK || (transport != (SMTP{}) && transport.validate() != nil) {
			return invalid
		}
	}
	return nil
}
