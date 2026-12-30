package config

import "testing"

func TestWelcomeAndSharedSMTP(t *testing.T) {
	welcome := &WelcomeMail{Address: "legacy.example.invalid:465", From: "legacy@example.invalid", Website: "https://nfm.example.invalid/"}
	accounts := &AccountManagement{DSMURL: "https://nas.example.invalid/", Username: "fixture", PasswordFile: "/secrets/dsm", WelcomeMail: welcome}
	if err := accounts.Validate(); err != nil {
		t.Fatal(err)
	}
	cfg := Config{Administration: &Administration{Accounts: accounts}}
	if cfg.SMTPSettings().From != welcome.From || cfg.WelcomeMailSettings().Address != welcome.Address {
		t.Fatal("legacy transport unavailable")
	}
	cfg.SMTP = &SMTP{Address: "new.example.invalid:465", From: "new@example.invalid", Username: "new@example.invalid", PasswordFile: "/secrets/smtp", ImplicitTLS: true}
	resolved := cfg.WelcomeMailSettings()
	if resolved.Transport() != *cfg.SMTP || resolved.Website != welcome.Website || resolved.ShowPassword {
		t.Fatal("shared transport or welcome policy lost")
	}
	accounts.WelcomeMail = &WelcomeMail{Website: welcome.Website}
	if accounts.Validate() != nil || cfg.WelcomeMailSettings().Transport() != *cfg.SMTP {
		t.Fatal("policy-only welcome config rejected")
	}
	if cfg.WelcomeMailSettings().EffectiveTitle() != DefaultWelcomeMailTitle {
		t.Fatal("unexpected default welcome mail title")
	}
	accounts.WelcomeMail = &WelcomeMail{Website: welcome.Website, Title: "  示例云账号已开通  "}
	if accounts.Validate() != nil || cfg.WelcomeMailSettings().EffectiveTitle() != "示例云账号已开通" {
		t.Fatal("custom welcome mail title rejected")
	}
	for _, badTitle := range []string{"   ", "bad\r\ntitle", "bad\x00title", string(make([]rune, 121))} {
		accounts.WelcomeMail = &WelcomeMail{Website: welcome.Website, Title: badTitle}
		if accounts.Validate() == nil {
			t.Fatalf("accepted invalid welcome mail title %q", badTitle)
		}
	}
	accounts.WelcomeMail = nil
	if cfg.WelcomeMailSettings() != nil || cfg.SMTPSettings() == nil {
		t.Fatal("transport enabled welcome mail implicitly")
	}
	for _, config := range []SMTP{
		{Address: "smtp.example.invalid", From: "sender@example.invalid"},
		{Address: "smtp.example.invalid:465", From: "name <sender@example.invalid>"},
		{Address: "smtp.example.invalid:465", From: "sender@example.invalid", Username: "sender@example.invalid"},
		{Address: "smtp.example.invalid:465", From: "sender@example.invalid", Username: "sender@example.invalid", PasswordFile: "relative"},
	} {
		if config.validate() == nil {
			t.Fatal("accepted malformed SMTP config")
		}
	}
}
