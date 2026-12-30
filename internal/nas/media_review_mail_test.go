package nas

import (
	"crypto/tls"
	"encoding/base64"
	"encoding/pem"
	"errors"
	"io"
	"mime"
	"net"
	"net/http/httptest"
	"net/mail"
	"net/textproto"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/a01lu01/nas-file-manager-server/internal/config"
)

// The SMTP sink lives on loopback. It has no forwarding or delivery path.
func TestMediaReviewMailOverTLS(t *testing.T) {
	cert := httptest.NewTLSServer(nil)
	defer cert.Close()
	ca := filepath.Join(t.TempDir(), "test-ca.pem")
	if err := os.WriteFile(ca, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: cert.Certificate().Raw}), 0600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, finalReply, state, code string
		implicit, welcome             bool
	}{
		{name: "implicit", finalReply: "250 accepted", state: "sent", implicit: true},
		{name: "starttls", finalReply: "250 accepted", state: "sent"},
		{name: "rejected", finalReply: "550 provider internal detail", state: "failed", code: "smtp_data_rejected", implicit: true},
		{name: "lost final reply", state: "needs_verification", code: "smtp_result_uncertain", implicit: true},
		{name: "welcome with auth", finalReply: "250 accepted", state: "sent", implicit: true, welcome: true},
		{name: "welcome custom title", finalReply: "250 accepted", state: "sent", implicit: true, welcome: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			listener, err := net.Listen("tcp", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			defer listener.Close()
			cfg := config.WelcomeMail{CAFile: ca, Address: listener.Addr().String(), From: "sender@example.invalid", ImplicitTLS: tc.implicit, Website: "https://welcome.invalid/"}
			expectedTitle := config.DefaultWelcomeMailTitle
			if tc.name == "welcome custom title" {
				cfg.Title = "示例云账号已开通"
				expectedTitle = cfg.Title
			}
			if tc.welcome {
				cfg.Username = cfg.From
				cfg.PasswordFile = filepath.Join(t.TempDir(), "test-smtp-password")
				if err := os.WriteFile(cfg.PasswordFile, []byte("fixture-smtp-password\n"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			const target = "review@example.invalid"
			const site = "https://server.example.invalid/nfm/"
			if err := SendMediaReview(t.Context(), cfg.Transport(), "bad\r\nCc: "+target, site); !errors.Is(err, ErrManagementRejected) {
				t.Fatal("recipient not rejected")
			}
			sent := make(chan error, 1)
			go func() {
				if tc.welcome {
					sent <- SendWelcome(t.Context(), cfg, target, "test-account", "test-initial-password", []string{"staff"})
					return
				}
				sent <- SendMediaReview(t.Context(), cfg.Transport(), target, site)
			}()
			if err := listener.(*net.TCPListener).SetDeadline(time.Now().Add(5 * time.Second)); err != nil {
				t.Fatal(err)
			}
			conn, err := listener.Accept()
			if err != nil {
				t.Fatal(err)
			}
			defer conn.Close()
			if err := conn.SetDeadline(time.Now().Add(5 * time.Second)); err != nil {
				t.Fatal(err)
			}
			wrap := func() net.Conn {
				return tls.Server(conn, &tls.Config{Certificates: cert.TLS.Certificates, MinVersion: tls.VersionTLS12})
			}
			if tc.implicit {
				conn = wrap()
			}
			smtp := textproto.NewConn(conn)
			reply := func(code string) {
				t.Helper()
				if err := smtp.PrintfLine("%s", code); err != nil {
					t.Fatal(err)
				}
			}
			expect := func(prefix string) {
				t.Helper()
				if line, err := smtp.ReadLine(); err != nil || !strings.HasPrefix(line, prefix) {
					t.Fatalf("expected %s, err=%v", prefix, err)
				}
			}
			reply("220 localhost ready")
			expect("EHLO ")
			if !tc.implicit {
				reply("250-localhost")
				reply("250 STARTTLS")
				expect("STARTTLS")
				reply("220 start TLS")
				smtp = textproto.NewConn(wrap())
				expect("EHLO ")
			}
			if tc.welcome {
				reply("250-localhost")
				reply("250 AUTH PLAIN")
				expect("AUTH PLAIN " + base64.StdEncoding.EncodeToString([]byte("\x00"+cfg.From+"\x00fixture-smtp-password")))
				reply("235 authenticated")
			} else {
				reply("250 localhost")
			}
			expect("MAIL FROM:<" + cfg.From + ">")
			reply("250 ok")
			expect("RCPT TO:<" + target + ">")
			reply("250 ok")
			expect("DATA")
			reply("354 send")
			msg, err := mail.ReadMessage(smtp.DotReader())
			if err != nil {
				t.Fatal(err)
			}
			subject, err := new(mime.WordDecoder).DecodeHeader(msg.Header.Get("Subject"))
			if err != nil || msg.Header.Get("To") != target || msg.Header.Get("Date") == "" {
				t.Fatal("wrong envelope")
			}
			body, err := io.ReadAll(base64.NewDecoder(base64.StdEncoding, msg.Body))
			if err != nil {
				t.Fatal(err)
			}
			bodyText := string(body)
			if tc.welcome {
				if subject != expectedTitle || !strings.HasPrefix(bodyText, expectedTitle+"\r\n\r\n") || !strings.Contains(bodyText, "test-account") || !strings.Contains(bodyText, "staff") ||
					!strings.Contains(bodyText, cfg.Website) || strings.Contains(bodyText, "test-initial-password") || strings.Contains(bodyText, site) {
					t.Fatal("wrong welcome content")
				}
			} else if subject != "NFM Server：压缩成品待核查" || !strings.Contains(bodyText, site) || strings.Contains(bodyText, cfg.Website) || strings.Contains(bodyText, "密码") {
				t.Fatal("wrong review content")
			}
			if tc.finalReply != "" {
				reply(tc.finalReply)
			} else {
				conn.Close()
			}
			sendErr := <-sent
			if state, code := MailResult(sendErr); state != tc.state || code != tc.code || (sendErr != nil && sendErr.Error() != tc.code) {
				t.Fatalf("state=%s, code=%s, err=%v", state, code, sendErr)
			}
		})
	}
}
