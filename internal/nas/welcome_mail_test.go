package nas

import (
	"github.com/a01lu01/nas-file-manager-server/internal/config"
	"testing"
)

func TestCustomAccountMailIsPlainText(t *testing.T) {
	cfg := config.WelcomeMail{Body: "Hello\nworld\r\nNext"}
	const expected = "Hello\r\nworld\r\nNext\r\n"
	if got := accountMailBody(cfg, "name", "secret", nil); got != expected {
		t.Fatal("unexpected default data")
	}
	cfg.ShowPassword = true
	if got := accountMailBody(cfg, "name", "secret", nil); got != expected+"\r\n初始密码 secret\r\n" {
		t.Fatal("missing transient password")
	}
	if got := accountMailBody(cfg, "name", "", nil); got != expected {
		t.Fatal("empty retry password")
	}
}
