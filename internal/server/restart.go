package server

import (
	"bufio"
	"context"
	"encoding/hex"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/a01lu01/nas-file-manager-server/internal/config"
)

func validReceipt(token string) bool {
	return len(token) == 32 && strings.Trim(token, "0123456789abcdef") == ""
}

func (s *Server) restartAvailable() bool {
	if s.restartDir == "" {
		return false
	}
	f, err := os.Lstat(filepath.Join(s.restartDir, "control.sock"))
	return err == nil && f.Mode()&os.ModeSocket != 0
}

// A successful restart and the coverage of a monitor are separate facts.
func (s *Server) incompleteStorage(saved config.Settings) bool {
	if len(saved.StorageWatches) != len(s.storageWatches) {
		return true
	}
	return s.mountSyncNeeded(saved)
}

func (s *Server) mountSyncNeeded(saved config.Settings) bool {
	if s.baseConfig.Administration == nil || s.baseConfig.Administration.StorageWatches == nil {
		return false
	}
	plans, err := s.watchPlans(saved, s.volumeCatalog(), false)
	if err != nil {
		return false
	} // Unavailable source requires correcting the mapping.
	actual, known := watchBindings()
	if !known {
		return false
	}
	return bindingsDiffer(plans, actual)
}

func bindingsDiffer(plans []watchPlan, actual map[string]bool) bool {
	n := 0
	for _, p := range plans {
		if !p.Finalize && !p.Media {
			continue
		}
		n++
		if rw, ok := actual[p.target]; !ok || rw != p.Finalize {
			return true
		}
	}
	return n != len(actual)
}

func (s *Server) restartSettings(w http.ResponseWriter, r *http.Request) {
	auth, ok := s.settingsAuth(w, r)
	if !ok {
		return
	}
	// This operation is deliberately unavailable to API keys and native clients.
	if auth.token == "" || auth.clientID != "" || !s.settingsUser(auth.name) {
		fail(w, r, "permission_denied")
		return
	}
	s.submitRestart(w, r)
}

func (s *Server) accessAvailable() bool {
	if !s.restartAvailable() {
		return false
	}
	raw, err := os.ReadFile(filepath.Join(s.restartDir, "watch-access-v1"))
	return err == nil && string(raw) == "available\n"
}

func (s *Server) submitRestart(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Revision        string `json:"revision"`
		Receipt         string `json:"receipt"`
		Authorize       []int  `json:"authorize_watches,omitempty"`
		RaiseWatchLimit bool   `json:"raise_watch_limit,omitempty"`
	}
	if !decode(w, r, &input) {
		return
	}
	if !validReceipt(input.Receipt) {
		fail(w, r, "invalid_request")
		return
	}
	raw, err := s.store.ReadSettings(r.Context())
	if err != nil {
		fail(w, r, "storage_failure")
		return
	}
	revision := config.KeyHash(raw)
	if input.Revision != revision {
		fail(w, r, "precondition_failed")
		return
	}
	if !s.restartAvailable() {
		fail(w, r, "restart_unavailable")
		return
	}
	verb := "restart"
	if input.Authorize != nil {
		var saved config.Settings
		if input.RaiseWatchLimit || len(input.Authorize) == 0 || len(input.Authorize) > 128 || !s.accessAvailable() || json.Unmarshal([]byte(raw), &saved) != nil {
			fail(w, r, "precondition_failed")
			return
		}
		var mask [16]byte
		for _, i := range input.Authorize {
			if i < 0 || i >= len(saved.StorageWatches) || i >= 128 || mask[15-i/8]&(1<<(i%8)) != 0 {
				fail(w, r, "invalid_request")
				return
			}
			row := saved.StorageWatches[i]
			if !row.Finalize && !row.Media {
				fail(w, r, "invalid_request")
				return
			}
			mask[15-i/8] |= 1 << (i % 8)
		}
		verb = "access-" + hex.EncodeToString(mask[:])
	}
	if input.RaiseWatchLimit {
		if !s.canRaiseWatchLimit(systemWatchLimit()) || s.settingsRevision != revision {
			fail(w, r, "precondition_failed")
			return
		}
		verb = "watch-limit"
	}
	conn, err := net.DialTimeout("unix", filepath.Join(s.restartDir, "control.sock"), 2*time.Second)
	if err != nil {
		fail(w, r, "restart_unavailable")
		return
	}
	defer conn.Close()
	if err = conn.SetDeadline(time.Now().Add(10 * time.Second)); err != nil {
		fail(w, r, "restart_unavailable")
		return
	}
	// Send only fixed-size hashes and optional saved row bits. The server cannot specify a host path,
	// a container, a command line or a mount through the control channel.
	if _, err = io.WriteString(conn, verb+" "+config.KeyHash(input.Receipt)+" "+revision+"\n"); err != nil {
		fail(w, r, "restart_unavailable")
		return
	}
	reply, err := bufio.NewReader(io.LimitReader(conn, 32)).ReadString('\n')
	if err != nil {
		fail(w, r, "restart_unconfirmed")
		return
	}
	switch reply {
	case "accepted\n":
		send(w, http.StatusAccepted, map[string]bool{"accepted": true})
	case "busy\n":
		fail(w, r, "restart_busy")
	default:
		fail(w, r, "restart_unavailable")
	}
}

// NAS web sessions are memory-only. A short-lived opaque receipt lets a browser
// confirm its own restart after the old process (and its session) have gone.
func (s *Server) restartResult(ctx context.Context, token string) string {
	if s.restartDir == "" || !validReceipt(token) {
		return "unknown"
	}
	f, err := os.Open(filepath.Join(s.restartDir, "receipt.json"))
	if err != nil {
		return "unknown"
	}
	defer f.Close()
	var result struct {
		Ticket   string `json:"ticket"`
		Revision string `json:"revision"`
		State    string `json:"state"`
		Updated  int64  `json:"updated"`
	}
	if json.NewDecoder(io.LimitReader(f, 1024)).Decode(&result) != nil || result.Ticket != config.KeyHash(token) {
		return "unknown"
	}
	if age := time.Now().Unix() - result.Updated; age < -10 || age > 600 {
		return "unknown"
	}
	switch result.State {
	case "ready":
		if result.Revision != s.settingsRevision {
			return "revision_changed"
		}
		saved, raw, err := readConfiguredSettings(ctx, s.store)
		if err != nil {
			return "failed"
		}
		if config.KeyHash(raw) != result.Revision {
			return "revision_changed"
		}
		if s.incompleteStorage(saved) {
			return "partial"
		}
		return "ready"
	case "checking", "restarting", "active_transfer", "revision_changed", "invalid_directory", "restored", "failed", "deployment_changed":
		return result.State
	default:
		return "unknown"
	}
}
