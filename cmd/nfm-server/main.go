package main

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/a01lu01/nas-file-manager-server/internal/config"
	"github.com/a01lu01/nas-file-manager-server/internal/nas"
	"github.com/a01lu01/nas-file-manager-server/internal/server"
)

func main() {
	if err := run(); err != nil {
		slog.Error("server_stopped", "code", err.Error())
		os.Exit(1)
	}
}

func run() error {
	if len(os.Args) > 1 && os.Args[1] == "version" {
		fmt.Println(server.Version, server.BuildNumber, server.BuildRevision)
		return nil
	}
	if len(os.Args) > 1 && os.Args[1] == "healthcheck" {
		endpoint := "http://127.0.0.1:8787/readyz"
		if len(os.Args) == 3 {
			endpoint = os.Args[2]
		}
		client := &http.Client{Timeout: 5 * time.Second}
		response, err := client.Get(endpoint)
		if err != nil {
			return fmt.Errorf("healthcheck_failed")
		}
		defer response.Body.Close()
		if response.StatusCode != http.StatusOK {
			return fmt.Errorf("healthcheck_failed")
		}
		return nil
	}
	if len(os.Args) > 1 && os.Args[1] == "keygen" {
		if len(os.Args) != 3 || !config.ValidID(os.Args[2]) {
			return fmt.Errorf("keygen_requires_principal_id")
		}
		var secret [32]byte
		if _, err := rand.Read(secret[:]); err != nil {
			return fmt.Errorf("random_unavailable")
		}
		key := "nfm." + os.Args[2] + "." + base64.RawURLEncoding.EncodeToString(secret[:])
		return json.NewEncoder(os.Stdout).Encode(map[string]string{"principal_id": os.Args[2], "api_key": key, "key_sha256": config.KeyHash(key)})
	}
	if len(os.Args) > 1 && os.Args[1] == "repair-media-outputs" {
		return server.RunMediaOutputRepair(context.Background(), os.Args[2:])
	}
	if len(os.Args) > 1 && os.Args[1] == "test-mail" {
		return testMail(os.Args[2:])
	}
	flags := flag.NewFlagSet("nfm-server", flag.ContinueOnError)
	path := flags.String("config", "/etc/nfm/config.json", "configuration file")
	check := flags.Bool("check-config", false, "validate configuration and exit")
	if err := flags.Parse(os.Args[1:]); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return fmt.Errorf("invalid_arguments")
	}
	c, err := config.Load(*path)
	if err != nil {
		return err
	}
	if *check {
		fmt.Println("configuration_valid")
		return nil
	}
	app, err := server.New(c, *path)
	if err != nil {
		return err
	}
	defer app.Close()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	httpServer := &http.Server{Addr: c.ListenAddress, Handler: app, ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout: 30 * time.Second, IdleTimeout: 60 * time.Second, MaxHeaderBytes: 32 << 10, BaseContext: nil}
	done := make(chan error, 1)
	go func() { done <- httpServer.ListenAndServe() }()
	slog.Info("server_started", "version", server.Version, "build", server.BuildNumber)
	select {
	case err := <-done:
		if err != http.ErrServerClosed {
			return fmt.Errorf("http_listener_failed")
		}
	case <-ctx.Done():
		shutdown, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := httpServer.Shutdown(shutdown); err != nil {
			httpServer.Close()
		}
	}
	return nil
}

func testMail(args []string) error {
	flags := flag.NewFlagSet("test-mail", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	path := flags.String("config", "/etc/nfm/config.json", "configuration file")
	to := flags.String("to", "", "explicit test recipient")
	if err := flags.Parse(args); err != nil || flags.NArg() != 0 || !nas.WelcomeRecipient(*to) {
		return errors.New("test_mail_requires_recipient")
	}
	cfg, err := config.Load(*path)
	if err != nil {
		return err
	}
	mail := cfg.SMTPSettings()
	if mail == nil {
		return errors.New("smtp_not_configured")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 18*time.Second)
	defer cancel()
	if err := nas.SendTestMail(ctx, *mail, *to); err != nil {
		_, code := nas.MailResult(err)
		return errors.New(code)
	}
	fmt.Println("smtp_accepted")
	return nil
}
