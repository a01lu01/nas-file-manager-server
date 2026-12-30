package server

import (
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/a01lu01/nas-file-manager-server/internal/config"
)

func systemWatchLimit() int {
	raw, err := os.ReadFile("/proc/sys/fs/inotify/max_user_watches")
	if err != nil {
		return 0
	}
	n, err := strconv.Atoi(strings.TrimSpace(string(raw)))
	if err != nil || n < 1 {
		return 0
	}
	return n
}

func (s *Server) canRaiseWatchLimit(current int) bool {
	if current <= 0 || current >= config.RecommendedSystemWatches || !s.restartAvailable() ||
		!slices.ContainsFunc(s.storageWatches, func(w watchStatus) bool { return w.Media }) {
		return false
	}
	// The read-only control mount is managed exclusively by the host helper.
	mode, err := os.ReadFile(filepath.Join(s.restartDir, "watch-limit-v1"))
	return err == nil && (string(mode) == "available\n" || string(mode) == "enabled\n")
}

func (s *Server) watchPolicy() map[string]any {
	active := s.watchStatuses()
	var linked int
	seen := map[string]bool{}
	for _, w := range active {
		if w.Media && !seen[w.ResolvedID] {
			linked += w.WatchCount
			seen[w.ResolvedID] = true
		}
	}
	result := map[string]any{"active": active, "can_authorize": s.accessAvailable()}
	if p := s.config.FileMonitoring; p != nil {
		system := systemWatchLimit()
		result["quota"] = map[string]any{
			"other": max(0, int(s.monitor.Total())-linked), "root_limit": p.MaxDirectories, "registered": s.monitor.Total(), "limit": p.MaxTotalDirectories, "system_limit": system,
			"recommended": config.RecommendedSystemWatches, "can_raise": s.canRaiseWatchLimit(system),
		}
	}
	return result
}
