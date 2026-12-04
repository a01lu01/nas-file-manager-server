package server

import (
	"net/http"
	"os"
	"strconv"
	"syscall"

	"github.com/a01lu01/nas-file-manager-server/internal/config"
	"github.com/a01lu01/nas-file-manager-server/internal/files"
)

type monitorChangeView struct {
	Sequence   int64  `json:"sequence"`
	Kind       string `json:"kind"`
	Directory  bool   `json:"directory"`
	OldPath    string `json:"old_path,omitempty"`
	NewPath    string `json:"new_path,omitempty"`
	ObservedMS int64  `json:"observed_ms"`
	Reason     string `json:"reason,omitempty"`
}

func (s *Server) monitoringChanges(w http.ResponseWriter, r *http.Request) {
	auth, state, ok := s.monitorAccess(w, r, r.URL.Query().Get("root"))
	if !ok {
		return
	}
	if !permitted(auth.principal, state.RootID, "list") {
		fail(w, r, "permission_denied")
		return
	}
	before := int64(0)
	if value := r.URL.Query().Get("before"); value != "" {
		var err error
		before, err = strconv.ParseInt(value, 10, 64)
		if err != nil || before < 0 {
			fail(w, r, "invalid_request")
			return
		}
	}
	filter, ok := recordFilter(w, r)
	if !ok {
		return
	}
	maximum, days, _ := s.monitor.HistoryPolicy(state.RootID)
	ctx, cancel := files.Deadline(r.Context())
	defer cancel()
	page, err := s.store.FilterMonitorChanges(ctx, state.RootID, state.Revision, before, 100, config.FileMonitoring{MaxChanges: maximum, ChangeRetentionDays: days}, filter)
	if err != nil {
		fail(w, r, "storage_failure")
		return
	}
	root, release, err := s.openRoot(ctx, auth.principal, state.RootID)
	if err != nil {
		fail(w, r, files.Code(err))
		return
	}
	defer release()
	parents := map[string]bool{}
	readable := func(identity string) (bool, error) {
		if cached, exists := parents[identity]; exists {
			return cached, nil
		}
		parents[identity] = false
		name, exists := s.monitor.Directory(state.RootID, state.Revision, identity)
		if !exists {
			return false, nil
		}
		if err := root.Check(name); err != nil {
			return false, err
		}
		file, err := root.FS.OpenFile(name, os.O_RDONLY|syscall.O_DIRECTORY|syscall.O_NOFOLLOW, 0)
		if err != nil {
			return false, err
		}
		info, err := file.Stat()
		file.Close()
		if err != nil {
			return false, err
		}
		parents[identity] = info.IsDir()
		return info.IsDir(), nil
	}
	visible := []monitorChangeView{}
	next := int64(0)
	more := false
	for index, change := range page.Changes {
		if !s.active(auth, state.RootID, "read") || !s.active(auth, state.RootID, "list") {
			fail(w, r, "permission_denied")
			return
		}
		if ctx.Err() != nil {
			fail(w, r, files.Code(ctx.Err()))
			return
		}
		next = change.Sequence
		allowed := true
		for _, location := range []struct{ name, identity string }{{change.OldPath, change.OldParentIdentity}, {change.NewPath, change.NewParentIdentity}} {
			if location.name == "" {
				continue
			}
			if _, err := files.Path(location.name, false); err != nil {
				allowed = false
				break
			}
			ok, err := readable(location.identity)
			if err != nil {
				code := files.Code(err)
				if code != "not_found" && code != "permission_denied" && code != "unsupported_file_type" {
					fail(w, r, code)
					return
				}
			}
			if !ok {
				allowed = false
				break
			}
		}
		if !allowed {
			continue
		}
		visible = append(visible, monitorChangeView{Sequence: change.Sequence, Kind: change.Kind, Directory: change.Directory, OldPath: change.OldPath, NewPath: change.NewPath, ObservedMS: change.ObservedMS, Reason: change.Reason})
		if len(visible) == 20 {
			more = index+1 < len(page.Changes) || len(page.Changes) == 100
			break
		}
	}
	if len(page.Changes) == 100 {
		more = true
	}
	if !more {
		next = 0
	}
	send(w, http.StatusOK, map[string]any{"changes": visible, "more": more, "next_before": next, "removed_count": page.Removed, "retention_days": days, "max_records": maximum})
}
