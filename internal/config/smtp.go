package config

import (
	"errors"
	"net"
	"net/mail"
	"strings"
)

type SMTP struct {
	Address      string `json:"address"`
	From         string `json:"from"`
	Username     string `json:"username,omitempty"`
	PasswordFile string `json:"password_file,omitempty"`
	CAFile       string `json:"ca_file,omitempty"`
	ImplicitTLS  bool   `json:"implicit_tls,omitempty"`
}

func (s SMTP) validate() error {
	host, port, err := net.SplitHostPort(s.Address)
	from, mailErr := mail.ParseAddress(s.From)
	if err != nil || host == "" || port == "" || strings.ContainsAny(s.Address, "\x00\r\n") ||
		mailErr != nil || from.Address != s.From || strings.ContainsAny(s.From+s.Username, "\x00\r\n") ||
		!validManagementFile(s.CAFile, true) || !validManagementFile(s.PasswordFile, s.Username == "") ||
		(s.Username == "") != (s.PasswordFile == "") {
		return errors.New("config_invalid_smtp")
	}
	return nil
}

func (m WelcomeMail) Transport() SMTP {
	return SMTP{Address: m.Address, From: m.From, Username: m.Username, PasswordFile: m.PasswordFile, CAFile: m.CAFile, ImplicitTLS: m.ImplicitTLS}
}

// SMTPSettings keeps the nested welcome_mail transport available to older deployments.
func (c Config) SMTPSettings() *SMTP {
	if c.SMTP != nil {
		return c.SMTP
	}
	if c.Administration != nil && c.Administration.Accounts != nil {
		if welcome := c.Administration.Accounts.WelcomeMail; welcome != nil && welcome.Address != "" {
			return new(welcome.Transport())
		}
	}
	return nil
}

func (c Config) WelcomeMailSettings() *WelcomeMail {
	if c.Administration == nil || c.Administration.Accounts == nil || c.Administration.Accounts.WelcomeMail == nil {
		return nil
	}
	m := *c.Administration.Accounts.WelcomeMail
	if c.SMTP != nil {
		m.Address, m.From, m.Username = c.SMTP.Address, c.SMTP.From, c.SMTP.Username
		m.PasswordFile, m.CAFile, m.ImplicitTLS = c.SMTP.PasswordFile, c.SMTP.CAFile, c.SMTP.ImplicitTLS
	}
	return &m
}
