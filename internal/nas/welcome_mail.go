package nas

import (
	"context"
	"crypto/tls"
	"encoding/base64"
	"errors"
	"fmt"
	"mime"
	"net"
	"net/mail"
	"net/smtp"
	"net/textproto"
	"strings"
	"time"

	"github.com/a01lu01/nas-file-manager-server/internal/config"
)

func WelcomeRecipient(value string) bool {
	address, err := mail.ParseAddress(value)
	return err == nil && address.Address == value && len(value) <= 254 && !strings.ContainsAny(value, "\x00\r\n")
}

func SendWelcome(ctx context.Context, cfg config.WelcomeMail, recipient, user, password string, groups []string) error {
	return sendPlainMail(ctx, cfg.Transport(), recipient, cfg.EffectiveTitle(), accountMailBody(cfg, user, password, groups))
}

func accountMailBody(cfg config.WelcomeMail, user, password string, groups []string) string {
	if cfg.Body != "" {
		text := strings.ReplaceAll(strings.ReplaceAll(cfg.Body, "\r\n", "\n"), "\n", "\r\n") + "\r\n"
		if cfg.ShowPassword && password != "" {
			text += "\r\n初始密码 " + password + "\r\n"
		}
		return text
	}
	text := cfg.EffectiveTitle() + "\r\n\r\n账户名 " + user + "\r\n权限组 " + strings.Join(groups, "、") + "\r\n"
	if cfg.ShowPassword && password != "" {
		text += "初始密码 " + password + "\r\n"
	}
	text += "\r\n打开 NAS 文件管理器，输入管理员提供的 NAS 地址，并使用上述账号登录。\r\nNFM 官网 " + cfg.Website + "\r\n"
	return text
}

func SendMediaReview(ctx context.Context, cfg config.SMTP, recipient, serverURL string) error {
	text := "有一份压缩成品已核验，等你复核。请登录 NFM Server 打开任务页查看。\r\n\r\n" + serverURL + "\r\n"
	return sendPlainMail(ctx, cfg, recipient, "NFM Server：压缩成品待核查", text)
}

func SendTestMail(ctx context.Context, cfg config.SMTP, recipient string) error {
	return sendPlainMail(ctx, cfg, recipient, "NFM Server SMTP 测试信", "这是一封 NFM Server SMTP 配置验收邮件。\r\n")
}

type smtpError string

func (e smtpError) Error() string { return string(e) }

const smtpResultUncertain smtpError = "smtp_result_uncertain"

// No raw SMTP replies or credentials are included in transport errors.
func MailResult(err error) (state, code string) {
	if err == nil {
		return "sent", ""
	}
	if errors.Is(err, ErrManagementRejected) {
		return "failed", "smtp_recipient_invalid"
	}
	var fault smtpError
	if errors.As(err, &fault) && fault != smtpResultUncertain {
		return "failed", fault.Error()
	}
	return "needs_verification", smtpResultUncertain.Error()
}

func sendPlainMail(ctx context.Context, cfg config.SMTP, recipient, subject, text string) error {
	if !WelcomeRecipient(recipient) {
		return ErrManagementRejected
	}
	host, _, err := net.SplitHostPort(cfg.Address)
	if err != nil {
		return smtpError("smtp_connect_failed")
	}
	tlsConfig, err := ManagementTLS(cfg.CAFile, host)
	if err != nil {
		return smtpError("smtp_tls_failed")
	}
	dial := net.Dialer{Timeout: 6 * time.Second}
	conn, err := dial.DialContext(ctx, "tcp", cfg.Address)
	if err != nil {
		return smtpError("smtp_connect_failed")
	}
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	defer stop()
	deadline := time.Now().Add(12 * time.Second)
	if limit, ok := ctx.Deadline(); ok && limit.Before(deadline) {
		deadline = limit
	}
	_ = conn.SetDeadline(deadline)
	var socket net.Conn = conn
	if cfg.ImplicitTLS {
		secured := tls.Client(conn, tlsConfig)
		if err := secured.HandshakeContext(ctx); err != nil {
			return smtpError("smtp_tls_failed")
		}
		socket = secured
	}
	client, err := smtp.NewClient(socket, host)
	if err != nil {
		return smtpError("smtp_connect_failed")
	}
	defer client.Close()
	if !cfg.ImplicitTLS && client.StartTLS(tlsConfig) != nil {
		return smtpError("smtp_tls_failed")
	}
	if cfg.Username != "" {
		secret, err := ReadPrivateSecret(cfg.PasswordFile)
		if err != nil {
			return smtpError("smtp_secret_unavailable")
		}
		if client.Auth(smtp.PlainAuth("", cfg.Username, secret, host)) != nil {
			return smtpError("smtp_auth_failed")
		}
	}
	if client.Mail(cfg.From) != nil {
		return smtpError("smtp_sender_rejected")
	}
	if client.Rcpt(recipient) != nil {
		return smtpError("smtp_recipient_rejected")
	}
	writer, err := client.Data()
	if err != nil {
		return smtpError("smtp_data_failed")
	}
	encoded := base64.StdEncoding.EncodeToString([]byte(text))
	header := "From: " + cfg.From + "\r\nTo: " + recipient + "\r\nDate: " + time.Now().UTC().Format(time.RFC1123Z) +
		"\r\nSubject: " + mime.BEncoding.Encode("UTF-8", subject) +
		"\r\nMIME-Version: 1.0\r\nContent-Type: text/plain; charset=UTF-8\r\nContent-Transfer-Encoding: base64\r\n\r\n"
	if _, err := fmt.Fprint(writer, header); err != nil {
		return smtpError("smtp_data_failed")
	}
	for len(encoded) > 76 {
		if _, err := fmt.Fprint(writer, encoded[:76]+"\r\n"); err != nil {
			return smtpError("smtp_data_failed")
		}
		encoded = encoded[76:]
	}
	if _, err := fmt.Fprint(writer, encoded+"\r\n"); err != nil {
		return smtpError("smtp_data_failed")
	}
	if err := writer.Close(); err != nil {
		var reply *textproto.Error
		if errors.As(err, &reply) && reply.Code >= 400 && reply.Code < 600 {
			return smtpError("smtp_data_rejected")
		}
		return smtpResultUncertain
	}
	return nil
}
