package server

import (
	"context"
	"errors"
	"io/fs"
	"path"
	"slices"
	"time"

	"github.com/a01lu01/nas-file-manager-server/internal/config"
	"github.com/a01lu01/nas-file-manager-server/internal/files"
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
		if rules == nil || len(rules.AutomaticReplacements) == 0 {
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
			s.applyAutomaticReplacements(ctx, state, rules)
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
