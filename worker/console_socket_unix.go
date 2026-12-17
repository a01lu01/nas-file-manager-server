//go:build unix

package main

import (
	"errors"
	"io/fs"
	"net"
	"os"
	"path/filepath"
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
