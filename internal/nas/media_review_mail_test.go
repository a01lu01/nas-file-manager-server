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
	for _, implicit := range []bool{true, false} {
		t.Run(map[bool]string{true: "implicit", false: "starttls"}[implicit], func(t *testing.T) {
			listener, err := net.Listen("tcp", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			defer listener.Close()
			cfg := config.WelcomeMail{CAFile: ca, Address: listener.Addr().String(), From: "sender@example.invalid", ImplicitTLS: implicit, ShowPassword: true, Website: "https://welcome.invalid/"}
			const target = "review@example.invalid"
			const site = "https://server.example.invalid/nfm/"
			if err := SendMediaReview(t.Context(), cfg, "bad\r\nCc: "+target, site); !errors.Is(err, ErrManagementRejected) {
				t.Fatal("recipient not rejected")
			}
			sent := make(chan error, 1)
			go func() { sent <- SendMediaReview(t.Context(), cfg, target, site) }()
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
			if implicit {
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
			if !implicit {
				reply("250-localhost")
				reply("250 STARTTLS")
				expect("STARTTLS")
				reply("220 start TLS")
				smtp = textproto.NewConn(wrap())
				expect("EHLO ")
			}
			reply("250 localhost")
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
			if err != nil || subject != "NFM Server：压缩成品待核查" || msg.Header.Get("To") != target {
				t.Fatal("wrong review envelope")
			}
			body, err := io.ReadAll(base64.NewDecoder(base64.StdEncoding, msg.Body))
			if err != nil || !strings.Contains(string(body), site) || strings.Contains(string(body), cfg.Website) || strings.Contains(string(body), "密码") {
				t.Fatal("review mail mixed with welcome mail")
			}
			reply("250 accepted")
			if err := <-sent; err != nil {
				t.Fatal(err)
			}
		})
	}
}
