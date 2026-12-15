package server

import (
	"bufio"
	"context"
	"fmt"
	"net"
	"path/filepath"
	"strings"
	"time"

	"github.com/a01lu01/nas-file-manager-server/internal/config"
	"github.com/a01lu01/nas-file-manager-server/internal/files"
	"github.com/a01lu01/nas-file-manager-server/internal/nas"
	"github.com/a01lu01/nas-file-manager-server/internal/store"
)

type playbackHandle struct {
	files.File
	version string
}

func (s *Server) watchState(root string) store.MonitorState {
	state, _ := s.monitor.Status(root)
	return state
}

func (s *Server) videoOwner(id, root string) (config.Principal, bool) {
	owner, ok := s.shareOwner(id, root)
	if ok || s.config.NAS == nil || !strings.HasPrefix(id, "nas-") || !s.videoSharingEnabled(root) ||
		s.recordingRules(root).ManagedPrefix == "" || !s.restartAvailable() {
		return owner, ok
	}
	owner, ok = nas.ResolveOwner(s.config.NAS.IdentityDirectory, id, s.config.NAS.Rules)
	return owner, ok && permitted(owner, root, "read")
}

func (s *Server) shareVisitorAllowed(ctx context.Context, id, owner, root string) bool {
	if _, ok := s.shareOwner(owner, root); ok {
		return true
	}
	v, err := s.store.GetVideoShare(ctx, id, time.Now().UnixMilli())
	if err != nil || v.Owner != owner || v.RootID != root {
		return false
	}
	_, ok := s.videoOwner(owner, root)
	return ok
}

// Only fixed IDs cross the socket. The peer independently resolves a live
// share, its current asset and the mount, and checks a read as the real UID.
// A disconnected actor receives no SMB lease and no general filesystem grant.
func (s *Server) watchReadAllowed(ctx context.Context, share, publication, key string) bool {
	if !validReceipt(share) || !validReceipt(publication) || !validReceipt(key) || !s.restartAvailable() {
		return false
	}
	work, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	conn, err := (&net.Dialer{}).DialContext(work, "unix", filepath.Join(s.restartDir, "control.sock"))
	if err != nil {
		return false
	}
	defer conn.Close()
	deadline, _ := work.Deadline()
	if conn.SetDeadline(deadline) != nil {
		return false
	}
	if _, err = fmt.Fprintf(conn, "playback %s %s %s\n", share, publication, key); err != nil {
		return false
	}
	line, err := bufio.NewReaderSize(conn, 32).ReadSlice('\n')
	return err == nil && string(line) == "allowed\n"
}

func (s *Server) openWatchedPlayback(ctx context.Context, share store.VideoShare, v store.Video, p store.VideoPublication) (files.File, func(), string) {
	a := v.Asset
	st := s.watchState(share.RootID)
	if !strings.HasPrefix(share.Owner, "nas-") || !s.recordingRules(share.RootID).Managed(a.Path) || !sharePathAllowed(a.Path) ||
		st.Revision != a.RootRevision || st.State != "watching" || st.ReconciliationPending || a.Identity == a.ReadIdentity ||
		(a.State != "tracked" && a.State != "location_pending" && a.Reason != "restart_gap") ||
		(p.CheckID == "" && (p.SizeBytes != a.SizeBytes || (p.Version != a.Version && p.Version != a.ReadVersion))) {
		return nil, nil, "source_changed"
	}
	key := ""
	for _, w := range s.storageWatches {
		if w.ActiveMedia && w.ResolvedID == share.RootID {
			key = filepath.Base(w.target)
			break
		}
	}
	if !s.watchReadAllowed(ctx, share.ID, p.ID, key) {
		return nil, nil, "permission_denied"
	}
	item := store.MonitorCandidate{RootID: share.RootID, Revision: a.RootRevision, Path: a.Path, Identity: a.Identity, Version: a.Version, SizeBytes: a.SizeBytes}
	file, err := s.monitor.OpenVersion(item)
	if err != nil {
		return nil, nil, "source_changed"
	}
	if p.CheckID != "" {
		file.Close()
		ready, code := s.openPlaybackOutput(ctx, p)
		return ready, func() {}, code
	}
	return playbackHandle{file, a.Version}, func() {}, ""
}
