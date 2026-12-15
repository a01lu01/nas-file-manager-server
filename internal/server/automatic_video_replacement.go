package server

import (
	"context"
	"errors"
	"io/fs"
	"path"
	"slices"
	"strconv"
	"syscall"
	"time"

	"github.com/a01lu01/nas-file-manager-server/internal/config"
	"github.com/a01lu01/nas-file-manager-server/internal/files"
	"github.com/a01lu01/nas-file-manager-server/internal/nas"
	"github.com/a01lu01/nas-file-manager-server/internal/store"
)

func (s *Server) startAutomaticVideoReplacements() {
	if s.config.FileMonitoring == nil {
		return
	}
	s.autoVideoWake = make(map[string]chan struct{})
	s.autoVideoSlot = make(chan struct{}, 1)
	for _, root := range s.config.FileMonitoring.Roots {
		rules := root.VideoRegistration
		if !rules.Automatic() {
			continue
		}
		wake := make(chan struct{}, 1)
		s.autoVideoWake[root.RootID] = wake
		s.jobWorkers.Go(func() { s.automaticReplacementLoop(s.jobContext, root.RootID, rules, wake) })
	}
}

func (s *Server) wakeAutomaticVideoReplacements() {
	for _, wake := range s.autoVideoWake {
		select {
		case wake <- struct{}{}:
		default:
		}
	}
}

func (s *Server) automaticReplacementLoop(ctx context.Context, root string, rules *config.VideoRegistration, wake <-chan struct{}) {
	for ctx.Err() == nil {
		commits := s.monitor.Commits(root)
		state, ok := s.monitor.Status(root)
		if ok && state.State == "watching" && !state.ReconciliationPending {
			if rules.ManagedPrefix != "" {
				s.applyWatchReplacements(ctx, state, rules)
			} else {
				s.applyAutomaticReplacements(ctx, state, rules)
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-commits:
		case <-wake:
		}
	}
}

func (s *Server) applyAutomaticReplacements(ctx context.Context, state store.MonitorState, rules *config.VideoRegistration) {
	for after := ""; ctx.Err() == nil; {
		batch, err := s.store.AutomaticRemovals(ctx, state.RootID, state.Revision, after, time.Now().UnixMilli())
		if err != nil || len(batch) == 0 {
			return
		}
		for _, job := range batch {
			work, cancel := files.Deadline(ctx)
			s.tryAutomaticReplacement(work, state, rules, job)
			cancel()
		}
		after = batch[len(batch)-1].VideoID
	}
}

func (s *Server) tryAutomaticReplacement(ctx context.Context, state store.MonitorState, rules *config.VideoRegistration, job store.AutomaticRemoval) {
	unlock, err := s.publicationSlot(ctx, job.RootID)
	if err != nil {
		return
	}
	defer unlock()
	candidate, err := s.store.AutomaticReplacementCandidate(ctx, job, rules)
	if err != nil || !sharePathAllowed(job.Path) || !sharePathAllowed(candidate.Path) {
		return
	}
	local, err := s.monitor.Current(candidate)
	if err != nil || local.Directory || local.Identity != candidate.Identity || local.Version != candidate.Version {
		return
	}
	video, err := s.store.GetVideo(ctx, job.RootID, job.VideoID)
	if err != nil || video.CurrentAssetID != job.AssetID || video.PublishedAssetID != job.PublicationID || video.Asset.Path != job.Path {
		return
	}
	publication, err := s.store.GetVideoPublication(ctx, job.PublicationID, job.VideoID, job.RootID)
	if err != nil {
		return
	}
	actor, ok := s.shareOwner(publication.Actor, job.RootID)
	if !ok || !permitted(actor, job.RootID, config.VideoManage) {
		return
	}
	select {
	case <-ctx.Done():
		return
	case s.autoVideoSlot <- struct{}{}:
		defer func() { <-s.autoVideoSlot }()
	}
	root, release, err := s.openRoot(ctx, actor, job.RootID)
	if err != nil {
		return
	}
	defer release()
	if root.Revision != video.Asset.ReadRevision || !s.automaticSourceMissing(ctx, root, job, video.Asset) {
		return
	}
	readable, err := root.Stat(candidate.Path)
	if err != nil || readable.Directory || readable.Size != candidate.SizeBytes || readable.ModifiedMS != candidate.ModifiedMS {
		return
	}
	asset, _, code := s.checkShareVideoFile(ctx, state, root, candidate.Path, readable.Version)
	if code != "" {
		return
	}
	current, err := s.monitor.Current(candidate)
	if err != nil || current.Identity != candidate.Identity || current.Version != candidate.Version ||
		asset.SizeBytes != candidate.SizeBytes || asset.ModifiedMS != candidate.ModifiedMS {
		return
	}
	// Recheck the old path and the publishing grant immediately before the
	// transaction. Playback also checks the new version on every open.
	if !s.automaticSourceMissing(ctx, root, job, video.Asset) || !s.onlyAutomaticCandidate(job, candidate, rules) {
		return
	}
	latest, ok := s.shareOwner(publication.Actor, job.RootID)
	if !ok || !permitted(latest, job.RootID, config.VideoManage) {
		return
	}
	_ = s.store.AutomaticallyReplaceVideo(ctx, job, video, publication.Actor, candidate, asset, rules, time.Now().UnixMilli())
}

// A just-copied file can already be on disk before the monitor commits its
// observation. Check only the possible names for this rule, with no directory scan.
func (s *Server) onlyAutomaticCandidate(job store.AutomaticRemoval, selected store.MonitorCandidate, rules *config.VideoRegistration) bool {
	preferred, mapped := rules.AutomaticOutputStems(job.Path)
	stems := preferred
	if path.Dir(selected.Path) != path.Dir(job.Path) {
		stems = slices.Concat(preferred, mapped)
	}
	for _, stem := range stems {
		for _, extension := range []string{".mp4", ".Mp4", ".mP4", ".MP4"} {
			name := stem + extension
			if name == selected.Path || name == job.Path {
				continue
			}
			_, err := s.monitor.Current(store.MonitorCandidate{RootID: job.RootID, Revision: job.Revision, Path: name})
			if !errors.Is(err, fs.ErrNotExist) {
				return false
			}
		}
	}
	return true
}

func (s *Server) automaticSourceMissing(ctx context.Context, root *files.Root, job store.AutomaticRemoval, asset store.VideoAsset) bool {
	parent, err := videoParent(root, path.Dir(job.Path))
	if err != nil || parent.Identity != asset.ReadParentIdentity {
		return false
	}
	_, err = root.Stat(job.Path)
	if err == nil {
		// A restored original or another file now occupies the old name.
		_ = s.store.ForgetAutomaticRemoval(ctx, job)
		return false
	}
	if !errors.Is(err, fs.ErrNotExist) {
		return false
	}
	_, err = s.monitor.Current(store.MonitorCandidate{RootID: job.RootID, Revision: job.Revision, Path: job.Path})
	return errors.Is(err, fs.ErrNotExist)
}

func (s *Server) applyWatchReplacements(ctx context.Context, state store.MonitorState, rules *config.VideoRegistration) {
	for after := ""; ctx.Err() == nil; {
		batch, err := s.store.WatchRemovals(ctx, state, after)
		if err != nil || len(batch) == 0 {
			return
		}
		for _, job := range batch {
			work, cancel := files.Deadline(ctx)
			reason := s.tryWatchReplacement(work, state, rules, job)
			if reason != "" && work.Err() == nil {
				_ = s.store.WatchReview(work, job, reason)
			}
			cancel()
		}
		after = batch[len(batch)-1].EventID
	}
}

// A filename can suggest an output, but does not authorize replacing a
// recording. Require the owner of the closed, opened object to be an
// explicitly named administrator. Worker receipts use a separate path.
func (s *Server) trustedWatchOutput(item store.MonitorCandidate) bool {
	if s.config.NAS == nil || s.config.Administration == nil {
		return false
	}
	file, err := s.monitor.OpenVersion(item)
	if err != nil {
		return false
	}
	defer file.Close()
	raw, err := file.Stat()
	if err != nil {
		return false
	}
	stat, ok := raw.Sys().(*syscall.Stat_t)
	if !ok || stat.Nlink != 1 || files.Describe(raw).Version != item.Version {
		return false
	}
	uid := strconv.FormatUint(uint64(stat.Uid), 10)
	for _, name := range s.config.Administration.Users {
		identity, err := nas.ReadIdentity(s.config.NAS.IdentityDirectory, name)
		if err == nil && identity.UID == uid {
			return true
		}
	}
	return false
}

func (s *Server) tryWatchReplacement(ctx context.Context, st store.MonitorState, rules *config.VideoRegistration, j store.WatchRemoval) string {
	if !rules.Managed(j.Path) || !sharePathAllowed(j.Path) || j.Source.Recording == nil {
		return "watch_scope_changed"
	}
	// A late, unrelated upload must not revive an old deletion.
	if time.Now().UnixMilli()-j.ObservedMS > (5 * time.Minute).Milliseconds() {
		return "watch_candidate_unconfirmed"
	}
	candidate, err := s.store.AutomaticReplacementCandidate(ctx, j.AutomaticRemoval, rules)
	if errors.Is(err, store.ErrNotFound) {
		return ""
	}
	if err != nil || !rules.Managed(candidate.Path) || !sharePathAllowed(candidate.Path) {
		return "watch_candidate_conflict"
	}
	if candidate.Recording == nil || candidate.Recording.RunID != st.RunID || candidate.Recording.GapCount != st.GapCount {
		return "watch_history_gap"
	}
	unlock, err := s.publicationSlot(ctx, j.RootID)
	if err != nil {
		return ""
	}
	defer unlock()
	select {
	case <-ctx.Done():
		return ""
	case s.autoVideoSlot <- struct{}{}:
		defer func() { <-s.autoVideoSlot }()
	}
	if !s.trustedWatchOutput(candidate) {
		return "watch_writer_unconfirmed"
	}
	probe := func(name string) (files.Info, error) {
		return s.monitor.Current(store.MonitorCandidate{RootID: j.RootID, Revision: j.Revision, Path: name})
	}
	parent, err := probe(path.Dir(j.Path))
	if err != nil || !parent.Directory || parent.Identity != j.Parent {
		return "watch_source_changed"
	}
	target, err := probe(path.Dir(candidate.Path))
	if err != nil || !target.Directory {
		return "watch_scope_changed"
	}
	if !s.onlyAutomaticCandidate(j.AutomaticRemoval, candidate, rules) {
		return "watch_candidate_conflict"
	}
	if _, err = probe(j.Path); !errors.Is(err, fs.ErrNotExist) {
		return "watch_source_changed"
	}
	current, err := probe(candidate.Path)
	if err != nil || current.Identity != candidate.Identity || current.Version != candidate.Version {
		return "watch_candidate_changed"
	}
	live, ok := s.monitor.Status(j.RootID)
	if !ok || live.State != "watching" || live.ReconciliationPending || live.RunID != st.RunID || live.GapCount != st.GapCount {
		return "watch_history_gap"
	}
	if err = s.store.AdoptWatchOutput(ctx, j, candidate, target.Identity, rules, time.Now().UnixMilli()); err != nil {
		return "watch_candidate_conflict"
	}
	return ""
}
