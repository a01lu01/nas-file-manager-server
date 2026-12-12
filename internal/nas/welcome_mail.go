package nas

import (
	"context"
	"crypto/tls"
	"encoding/base64"
	"fmt"
	"mime"
	"net"
	"net/mail"
	"net/smtp"
	"strings"
	"time"

	"github.com/a01lu01/nas-file-manager-server/internal/config"
)

func WelcomeRecipient(value string) bool {
	address, err := mail.ParseAddress(value)
	return err == nil && address.Address == value && len(value) <= 254 && !strings.ContainsAny(value, "\x00\r\n")
}

func SendWelcome(ctx context.Context, cfg config.WelcomeMail, recipient, user, password string, groups []string) error {
	text := "NAS 账号已开通\r\n\r\n账户名 " + user + "\r\n权限组 " + strings.Join(groups, "、") + "\r\n"
	if cfg.ShowPassword {
		text += "初始密码 " + password + "\r\n"
	}
	text += "\r\n打开 NAS 文件管理器，输入管理员提供的 NAS 地址，并使用上述账号登录。\r\nNFM 官网 " + cfg.Website + "\r\n"
	return sendPlainMail(ctx, cfg, recipient, "NAS 账号已开通", text)
}

func SendMediaReview(ctx context.Context, cfg config.WelcomeMail, recipient, serverURL string) error {
	text := "有一份压缩成品已核验，等你复核。请登录 NFM Server 打开任务页查看。\r\n\r\n" + serverURL + "\r\n"
	return sendPlainMail(ctx, cfg, recipient, "NFM Server：压缩成品待核查", text)
}

func sendPlainMail(ctx context.Context, cfg config.WelcomeMail, recipient, subject, text string) error {
	if !WelcomeRecipient(recipient) {
		return ErrManagementRejected
	}
	host, _, err := net.SplitHostPort(cfg.Address)
	if err != nil {
		return ErrUnavailable
	}
	tlsConfig, err := ManagementTLS(cfg.CAFile, host)
	if err != nil {
		return err
	}
	dial := net.Dialer{Timeout: 6 * time.Second}
	conn, err := dial.DialContext(ctx, "tcp", cfg.Address)
	if err != nil {
		return ErrUnavailable
	}
	defer conn.Close()
	deadline := time.Now().Add(12 * time.Second)
	if limit, ok := ctx.Deadline(); ok && limit.Before(deadline) {
		deadline = limit
	}
	_ = conn.SetDeadline(deadline)
	if cfg.ImplicitTLS {
		conn = tls.Client(conn, tlsConfig)
	}
	client, err := smtp.NewClient(conn, host)
	if err != nil {
		return ErrUnavailable
	}
	defer client.Close()
	if !cfg.ImplicitTLS && client.StartTLS(tlsConfig) != nil {
		return ErrUnavailable
	}
	if cfg.Username != "" {
		secret, err := ReadPrivateSecret(cfg.PasswordFile)
		if err != nil || client.Auth(smtp.PlainAuth("", cfg.Username, secret, host)) != nil {
			return ErrUnavailable
		}
	}
	if client.Mail(cfg.From) != nil || client.Rcpt(recipient) != nil {
		return ErrUnavailable
	}
	writer, err := client.Data()
	if err != nil {
		return ErrUnavailable
	}
	encoded := base64.StdEncoding.EncodeToString([]byte(text))
	header := "From: " + cfg.From + "\r\nTo: " + recipient +
		"\r\nSubject: " + mime.BEncoding.Encode("UTF-8", subject) +
		"\r\nMIME-Version: 1.0\r\nContent-Type: text/plain; charset=UTF-8\r\nContent-Transfer-Encoding: base64\r\n\r\n"
	if _, err := fmt.Fprint(writer, header); err != nil {
		return ErrUnavailable
	}
	for len(encoded) > 76 {
		if _, err := fmt.Fprint(writer, encoded[:76]+"\r\n"); err != nil {
			return ErrUnavailable
		}
		encoded = encoded[76:]
	}
	if _, err := fmt.Fprint(writer, encoded+"\r\n"); err != nil || writer.Close() != nil {
		return ErrUnavailable
	}
	return nil
}
