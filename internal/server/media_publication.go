package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"time"

	"github.com/a01lu01/nas-file-manager-server/internal/config"
	"github.com/a01lu01/nas-file-manager-server/internal/files"
	"github.com/a01lu01/nas-file-manager-server/internal/store"
)

var errMediaCleanupWaiting = errors.New("media_cleanup_waiting")

func (s *Server) publicationSlot(ctx context.Context, root string) (func(), error) {
	slot := s.publicationSlots[root]
	select {
	case slot <- struct{}{}:
		return func() { <-slot }, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func mediaPlacementReceipt(job store.Job) (jobRequest, jobResult, bool) {
	var args jobRequest
	var result jobResult
	ok := job.Kind == "media_place" && job.State == "succeeded" &&
		json.Unmarshal(job.Request, &args) == nil && json.Unmarshal(job.Result, &result) == nil &&
		result.TargetPath != "" && result.TargetIdentity != "" && result.TargetVersion != ""
	return args, result, ok
}

func (s *Server) publishMediaPlacement(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Root      string `json:"root_id"`
		Placement string `json:"placement_id"`
		Keep      bool   `json:"keep_source,omitempty"`
	}
	if !decode(w, r, &input) {
		return
	}
	ctx, stop := files.Deadline(r.Context())
	defer stop()
	auth, check, output, _, ok := s.reviewedMediaAccess(w, r, ctx, input.Root)
	if !ok {
		return
	}
	if !check.AutomaticReview() {
		fail(w, r, "capability_unavailable")
		return
	}
	review, err := s.store.ReadMediaReview(ctx, check.ID)
	if err != nil || review.Decision != "approved" || review.OutputVersion != output.Version {
		fail(w, r, "media_output_not_ready")
		return
	}
	placement, err := s.store.GetJob(ctx, input.Placement, auth.principal.ID)
	if errors.Is(err, store.ErrNotFound) {
		placement, err = s.store.GetJob(ctx, input.Placement, store.AutomaticPlacementOwner)
	}
	args, result, valid := mediaPlacementReceipt(placement)
	if err != nil || !valid || args.RootID != check.RootID || args.MediaID != check.ID || args.MediaVersion != output.Version {
		fail(w, r, "media_output_not_ready")
		return
	}
	if !s.mediaPathsAllowed(input.Root, args.Source, result.TargetPath) || !s.videoSharingEnabled(input.Root) || !s.videoSharingActive(auth, input.Root) {
		fail(w, r, "permission_denied")
		return
	}
	unlock, err := s.rootSlot(ctx, input.Root)
	if err != nil {
		fail(w, r, files.Code(err))
		return
	}
	defer unlock()
	publication, err := s.publicationSlot(ctx, input.Root)
	if err != nil {
		fail(w, r, files.Code(err))
		return
	}
	defer publication()
	root, release, err := s.openRoot(ctx, auth.principal, input.Root)
	if err != nil {
		fail(w, r, files.Code(err))
		return
	}
	defer release()
	sourceInfo, err := root.Stat(args.Source)
	if err != nil {
		fail(w, r, "source_changed")
		return
	}
	targetVersion, local, code := s.placementPublicationVersion(root, placement, args, result, sourceInfo)
	if code != "" {
		fail(w, r, code)
		return
	}
	state, ok := s.monitor.Status(input.Root)
	if !ok {
		fail(w, r, "capability_unavailable")
		return
	}
	asset, recording, code := s.checkShareVideoFile(ctx, state, root, result.TargetPath, targetVersion)
	if code != "" {
		fail(w, r, code)
		return
	}
	identity, version := asset.ReadIdentity, asset.ReadVersion
	if local {
		identity, version = asset.Identity, asset.Version
	}
	if identity != result.TargetIdentity || version != result.TargetVersion || asset.SizeBytes != output.SizeBytes {
		fail(w, r, "source_changed")
		return
	}
	object := store.ReadObject{Identity: sourceInfo.Identity, Version: sourceInfo.Version}
	bindings, err := s.store.VideoBindings(ctx, input.Root, root.Revision, []store.ReadObject{object})
	if err != nil {
		fail(w, r, "storage_failure")
		return
	}
	binding := bindings[object]
	if binding.VideoID == "" && check.VideoID != "" && check.Inputs.Assessment != nil {
		// A task may predate its first share. Do not discard the source's ID
		// or publish over a newer version of a previously bound recording.
		existing, lookup := s.store.GetVideo(ctx, input.Root, check.VideoID)
		if lookup == nil {
			if existing.Asset.Identity != check.Inputs.Source.Identity || existing.Asset.Version != check.Inputs.Source.Version {
				fail(w, r, "video_mapping_changed")
				return
			}
			binding.VideoID, binding.Revision, binding.Current = existing.ID, existing.MappingRevision, true
		} else if !errors.Is(lookup, store.ErrNotFound) {
			fail(w, r, "storage_failure")
			return
		}
		recording = check.VideoID
	}
	if binding.VideoID != "" && !binding.Current && binding.CurrentObject != (store.ReadObject{Identity: asset.ReadIdentity, Version: asset.ReadVersion}) {
		fail(w, r, "video_mapping_changed")
		return
	}
	if !s.videoManagementActive(auth, input.Root) {
		fail(w, r, "permission_denied")
		return
	}
	now := time.Now()
	video, err := s.store.PublishMediaPlacement(ctx, auth.principal.ID, store.VideoShareSelection{
		Asset: asset, RecordingID: recording, VideoID: binding.VideoID, MappingRevision: binding.Revision,
	}, now.UnixMilli())
	if err != nil {
		publicationFailure(w, r, err)
		return
	}
	response := map[string]any{"published": true, "video_id": video.ID, "target_path": asset.Path}
	if !input.Keep && args.RetainHours > 0 && s.canScheduleCleanup(ctx, args) && s.active(auth, input.Root, "delete") {
		intent := jobRequest{RootID: args.RootID, Source: args.Source, SourceVersion: args.SourceVersion,
			MediaPlacement: placement.ID, VideoID: video.ID, NotBeforeMS: now.Add(time.Duration(args.RetainHours) * time.Hour).UnixMilli()}
		body, _ := json.Marshal(intent)
		key := "media-cleanup-" + placement.ID
		job, _, err := s.store.Submit(ctx, store.Job{Owner: auth.principal.ID, Kind: "media_cleanup", Request: body, RootRevision: root.Revision},
			key, config.KeyHash(key+video.ID), s.config.MaxQueuedJobs)
		if err != nil {
			response["cleanup_error_code"] = "cleanup_pending"
		} else {
			response["cleanup_job_id"] = job.ID
		}
	}
	send(w, http.StatusOK, response)
}

func (s *Server) placementPublicationVersion(root *files.Root, placement store.Job, args jobRequest, result jobResult, source files.Info) (string, bool, string) {
	if placement.Owner != store.AutomaticPlacementOwner {
		if source.Version != args.SourceVersion || root.Revision != placement.RootRevision {
			return "", false, "source_changed"
		}
		return result.TargetVersion, false, ""
	}
	// Match the same local source used by the background save. The target
	// still has to be opened by the publishing NAS user.
	if !args.AutoSaveSource || args.MediaWatchRevision == "" {
		return "", true, "source_changed"
	}
	current, err := s.monitor.Current(store.MonitorCandidate{RootID: args.RootID, Revision: args.MediaWatchRevision, Path: args.Source})
	if err != nil || current.Version != args.SourceVersion || current.Size != source.Size || current.ModifiedMS != source.ModifiedMS {
		return "", true, "source_changed"
	}
	readable, err := root.Stat(result.TargetPath)
	if err != nil {
		return "", true, files.Code(err)
	}
	return readable.Version, true, ""
}

func (x *execution) cleanupMediaSource() error {
	s := x.server
	placement, err := s.store.GetJob(x.ctx, x.request.MediaPlacement, x.job.Owner)
	args, target, valid := mediaPlacementReceipt(placement)
	if err != nil || !valid || !s.canScheduleCleanup(x.ctx, args) || !s.mediaPathsAllowed(args.RootID, args.Source, target.TargetPath) || args.RootID != x.request.RootID || args.Source != x.request.Source ||
		args.SourceVersion != x.request.SourceVersion || args.RetainHours <= 0 || target.TargetPath == args.Source {
		return files.ErrChanged
	}
	check, err := s.store.AutomaticMediaCheck(x.ctx, args.RootID, args.MediaID)
	if err != nil {
		return err
	}
	review, err := s.store.ReadMediaReview(x.ctx, check.ID)
	if err != nil || review.Decision != "approved" || review.OutputVersion != args.MediaVersion {
		return files.ErrChanged
	}
	v, err := s.store.GetVideo(x.ctx, args.RootID, x.request.VideoID)
	if err != nil || v.Asset.Path != target.TargetPath || v.Asset.ReadIdentity != target.TargetIdentity ||
		v.Asset.ReadVersion != target.TargetVersion || v.Asset.ReadRevision != x.root.Revision {
		return files.ErrChanged
	}
	publication, err := s.store.GetVideoPublication(x.ctx, v.PublishedAssetID, v.ID, args.RootID)
	if err != nil || publication.CheckID != "" || publication.SourceAssetID != v.CurrentAssetID ||
		publication.Version != target.TargetVersion {
		return files.ErrChanged
	}
	destination, err := x.root.Stat(target.TargetPath)
	if err != nil || destination.Directory || destination.Identity != target.TargetIdentity ||
		destination.Version != target.TargetVersion {
		return files.ErrChanged
	}
	busy, err := s.store.HasMediaSourceReferences(x.ctx, args.RootID, args.Source, x.job.ID)
	if err != nil {
		return err
	}
	if busy || !s.playbackGate.TryLock() {
		return errMediaCleanupWaiting
	}
	defer s.playbackGate.Unlock()
	source, err := x.root.Stat(args.Source)
	if errors.Is(err, os.ErrNotExist) {
		x.result.Phase = "already_missing"
		return nil
	}
	if err != nil || source.Version != args.SourceVersion || source.Directory {
		return files.ErrChanged
	}
	// No file operation precedes the standard version-checked deletion job.
	if !s.canScheduleCleanup(x.ctx, args) {
		return files.ErrChanged
	}
	return x.delete()
}
