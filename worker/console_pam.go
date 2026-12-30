package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"
)

// The unprivileged Worker can authenticate its own account using Linux PAM.
// Never let a browser supply the PAM service, helper path or target OS account.
type consoleLinuxLogin struct {
	account    string
	helper     string
	mu         sync.Mutex
	retryAfter time.Time
}

func newConsoleLinuxLogin(helper string) (*consoleLinuxLogin, error) {
	if runtime.GOOS != "linux" || os.Getuid() == 0 || os.Getuid() != os.Geteuid() || !filepath.IsAbs(helper) {
		return nil, fault("console_pam_unavailable")
	}
	fi, err := os.Lstat(helper)
	if err != nil || !fi.Mode().IsRegular() || fi.Mode()&(os.ModeSetuid|os.ModeSetgid|0022) != 0 || fi.Mode()&0111 == 0 {
		return nil, fault("console_pam_unavailable")
	}
	u, err := user.Current()
	if err != nil || u.Username == "" || u.Username == "root" || strings.HasPrefix(u.Username, "-") {
		return nil, fault("console_pam_unavailable")
	}
	return &consoleLinuxLogin{account: u.Username, helper: helper}, nil
}

// One password over stdin, never in argv, the environment, or Worker diagnostics.
// Account management also rejects locked or expired accounts and password changes.
func (l *consoleLinuxLogin) verify(ctx context.Context, password string) error {
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, l.helper, "nfm-media-worker", l.account, "authenticate(PAM_DISALLOW_NULL_AUTHTOK)", "acct_mgmt")
	cmd.Env = []string{"PATH=/usr/sbin:/usr/bin:/sbin:/bin", "LC_ALL=C"}
	cmd.Stdin = io.MultiReader(strings.NewReader(password), strings.NewReader("\n"))
	err := cmd.Run()
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return err
}

func (l *consoleLinuxLogin) authenticate(w http.ResponseWriter, r *http.Request) bool {
	if r.TLS == nil || r.Header.Get("Authorization") != "" || r.Header.Get("Content-Type") != "application/json" {
		deny(w, 401, "invalid_credentials")
		return false
	}
	var form struct {
		Username string `json:"username"`
		Password string `json:"password"`
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
	dec.DisallowUnknownFields()
	if dec.Decode(&form) != nil || dec.Decode(&struct{}{}) != io.EOF ||
		form.Username != l.account || len(form.Password) == 0 || len(form.Password) > 512 ||
		strings.ContainsAny(form.Password, "\x00\r\n") {
		deny(w, 401, "invalid_credentials")
		return false
	}
	if !l.mu.TryLock() {
		deny(w, 429, "login_busy")
		return false
	}
	defer l.mu.Unlock()
	if time.Now().Before(l.retryAfter) {
		deny(w, 429, "login_busy")
		return false
	}
	if err := l.verify(r.Context(), form.Password); err != nil {
		l.retryAfter = time.Now().Add(time.Second)
		var failure *exec.ExitError
		if errors.As(err, &failure) && failure.ExitCode() == 1 {
			deny(w, 401, "invalid_credentials")
		} else {
			deny(w, 503, "login_unavailable")
		}
		return false
	}
	return true
}
