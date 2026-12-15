package main

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

func consoleSocket(name string) (net.Listener, error) {
	parent := filepath.Dir(name)
	resolved, err := filepath.EvalSymlinks(parent)
	if err != nil || !filepath.IsAbs(name) || filepath.Clean(name) != name || resolved != parent {
		return nil, fault("console_directory")
	}
	dir, err := os.Stat(parent)
	if err != nil || !dir.IsDir() || !private(dir, 0700) {
		return nil, fault("console_directory")
	}
	if old, err := os.Lstat(name); err == nil {
		if old.Mode()&os.ModeSocket == 0 || !private(old, 0600) {
			return nil, fault("console_in_use")
		}
		conn, probe := net.DialTimeout("unix", name, time.Second)
		if probe == nil {
			conn.Close()
			return nil, fault("console_in_use")
		}
		if !errors.Is(probe, syscall.ECONNREFUSED) {
			return nil, fault("console_in_use")
		}
		// A killed process may have left its socket behind. Never remove other files.
		again, err := os.Lstat(name)
		if err != nil || !os.SameFile(old, again) || os.Remove(name) != nil {
			return nil, fault("console_in_use")
		}
	} else if !errors.Is(err, fs.ErrNotExist) {
		return nil, fault("console_directory")
	}
	listener, err := net.Listen("unix", name)
	if err != nil {
		return nil, fault("console_unavailable")
	}
	if err := os.Chmod(name, 0600); err != nil {
		listener.Close()
		return nil, fault("console_permissions")
	}
	return listener, nil
}
func privateEndpoint(addr, origin string) bool {
	ip, err := netip.ParseAddrPort(addr)
	if err != nil || ip.Port() == 0 || !ip.Addr().IsPrivate() {
		return false
	}
	u, err := url.Parse(origin)
	return err == nil && u.Scheme == "https" && u.Hostname() != "" && u.User == nil && origin == "https://"+u.Host
}
func (c *mediaConsole) listen(apiKey string) (net.Listener, error) {
	socket := os.Getenv("NFM_MEDIA_CONSOLE_SOCKET")
	addr := os.Getenv("NFM_MEDIA_CONSOLE_ADDR")
	helper := os.Getenv("NFM_MEDIA_CONSOLE_PAMTESTER")
	if socket != "" && addr == "" && helper == "" {
		if strings.HasPrefix(socket, c.work.c.Directory+"/") {
			return nil, fault("console_directory")
		}
		return consoleSocket(socket)
	}
	origin := os.Getenv("NFM_MEDIA_CONSOLE_ORIGIN")
	if socket != "" || !privateEndpoint(addr, origin) {
		return nil, fault("console_endpoint")
	}
	if helper != "" {
		if os.Getenv("NFM_MEDIA_CONSOLE_KEY_FILE") != "" {
			return nil, fault("console_auth_conflict")
		}
		login, err := newConsoleLinuxLogin(helper)
		if err != nil {
			return nil, err
		}
		c.linux = login
	} else {
		key, err := readWorkerKey(os.Getenv("NFM_MEDIA_CONSOLE_KEY_FILE"))
		if err != nil || len(key) < 32 || len(key) > 256 || strings.ContainsAny(key, " \t\r\n") || key == apiKey {
			return nil, fault("console_key_invalid")
		}
		if name := os.Getenv("NFM_RESOURCE_KEY_FILE"); name != "" {
			if k, e := readWorkerKey(name); e != nil || key == k {
				return nil, fault("console_key_invalid")
			}
		}
		c.secret = sha256.Sum256([]byte(key))
	}
	pair, err := tls.LoadX509KeyPair(os.Getenv("NFM_MEDIA_CONSOLE_CERT"), os.Getenv("NFM_MEDIA_CONSOLE_TLS_KEY"))
	if err != nil {
		return nil, fault("console_certificate")
	}
	c.origin = origin
	ln, err := tls.Listen("tcp", addr, &tls.Config{Certificates: []tls.Certificate{pair}, MinVersion: tls.VersionTLS12})
	if err != nil {
		return nil, fault("console_unavailable")
	}
	return ln, nil
}

func (w *workArea) serveConsole(ctx context.Context, api *apiClient, assets fs.FS) func() {
	if os.Getenv("NFM_MEDIA_CONSOLE_SOCKET") == "" && os.Getenv("NFM_MEDIA_CONSOLE_ADDR") == "" {
		return func() {}
	}
	c := newConsole(w, api.base, assets)
	listener, err := c.listen(api.key)
	if err != nil {
		// An optional UI must never take processing or recovery down with it.
		fmt.Fprintln(os.Stderr, "media_console_disabled", safeReason(err))
		return func() {}
	}
	c.encoders = w.node.tools
	server := &http.Server{Handler: c, ReadHeaderTimeout: 4 * time.Second, ReadTimeout: 10 * time.Second, WriteTimeout: 15 * time.Second, IdleTimeout: 30 * time.Second, MaxHeaderBytes: 12 << 10}
	finished := make(chan struct{})
	go func() {
		defer close(finished)
		if err := server.Serve(listener); err != nil && !errors.Is(err, http.ErrServerClosed) {
			fmt.Fprintln(os.Stderr, "media_console_stopped")
		}
	}()
	return func() {
		shutdown, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if server.Shutdown(shutdown) != nil {
			_ = server.Close()
		}
		<-finished
	}
}
