package server

import (
	"context"
	"encoding/hex"
	"errors"
	"net/http"
	"os"
	"path"
	"strconv"
	"strings"
	"syscall"

	"github.com/a01lu01/nas-file-manager-server/internal/config"
	"github.com/a01lu01/nas-file-manager-server/internal/files"
	"github.com/a01lu01/nas-file-manager-server/internal/store"
)

type videoView struct {
	ID                   string `json:"id"`
	AssetID              string `json:"asset_id"`
	RootID               string `json:"root_id"`
	Path                 string `json:"path,omitempty"`
	State                string `json:"state"`
	Reason               string `json:"reason,omitempty"`
	MappingRevision      int64  `json:"mapping_revision"`
	SizeBytes            int64  `json:"size_bytes,omitempty"`
	MediaType            string `json:"media_type,omitempty"`
	CreatedMS            int64  `json:"created_ms"`
	UpdatedMS            int64  `json:"updated_ms"`
	MediaVerification    string `json:"media_verification"`
	Published            bool   `json:"published"`
	CanVerify            bool   `json:"can_verify"`
	CanManageReplacement bool   `json:"can_manage_replacement,omitempty"`
	CanManagePublication bool   `json:"can_manage_publication,omitempty"`
}

func videoResponse(video store.Video) videoView {
	verification := "unverified"
	if video.Asset.HeaderCheckedMS > 0 {
		verification = "header_only"
	}
	return videoView{ID: video.ID, AssetID: video.CurrentAssetID, RootID: video.Asset.RootID, State: video.Asset.State, Reason: video.Asset.Reason,
		MappingRevision: video.MappingRevision, CreatedMS: video.CreatedMS, UpdatedMS: video.UpdatedMS, MediaVerification: verification, Published: video.PublishedAssetID != ""}
}

func validVideoToken(value string, length int) bool {
	_, err := hex.DecodeString(value)
	return err == nil && len(value) == length
}

func (s *Server) videoAccess(w http.ResponseWriter, r *http.Request, root string) (requestAuth, store.MonitorState, bool) {
	auth, state, ok := s.monitorAccess(w, r, root)
	if !ok {
		return requestAuth{}, store.MonitorState{}, false
	}
	if !permitted(auth.principal, root, "list") {
		fail(w, r, "permission_denied")
		return requestAuth{}, store.MonitorState{}, false
	}
	return auth, state, true
}

func (s *Server) videoCandidate(ctx context.Context, auth requestAuth, state store.MonitorState, id, version string) (store.MonitorCandidate, store.VideoAsset, string) {
	empty := store.MonitorCandidate{}
	asset := store.VideoAsset{}
	if !validVideoToken(id, 64) || !validVideoToken(version, 64) {
		return empty, asset, "invalid_request"
	}
	item, err := s.store.GetMonitorCandidate(ctx, state.RootID, state.Revision, id)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return empty, asset, "not_found"
		}
		return empty, asset, "storage_failure"
	}
	local, err := s.monitor.Current(item)
	if err != nil || local.Directory || local.Identity != item.Identity || local.Version != item.Version {
		return empty, asset, "source_changed"
	}
	root, release, err := s.openRoot(ctx, auth.principal, state.RootID)
	if err != nil {
		return empty, asset, files.Code(err)
	}
	defer release()
	file, readable, err := root.OpenRegular(item.Path)
	if err != nil {
		return empty, asset, files.Code(err)
	}
	defer file.Close()
	if readable.Version != version {
		return empty, asset, "precondition_failed"
	}
	if !inspectionReady(item, local, readable) {
		return empty, asset, "candidate_not_ready"
	}
	parentPath := path.Dir(item.Path)
	parentItem := item
	parentItem.Path = parentPath
	parent, err := s.monitor.Current(parentItem)
	if err != nil || !parent.Directory {
		return empty, asset, "source_changed"
	}
	if current, ok := s.monitor.Directory(state.RootID, state.Revision, parent.Identity); !ok || current != parentPath {
		return empty, asset, "video_location_unavailable"
	}
	readParent, err := videoParent(root, parentPath)
	if err != nil {
		return empty, asset, files.Code(err)
	}
	after, err := s.monitor.Current(item)
	if err != nil || after.Identity != local.Identity || after.Version != local.Version {
		return empty, asset, "source_changed"
	}
	current, err := root.Stat(item.Path)
	if err != nil {
		return empty, asset, files.Code(err)
	}
	held, err := file.Stat()
	if err != nil {
		return empty, asset, files.Code(err)
	}
	parentAfter, err := s.monitor.Current(parentItem)
	if err != nil || parentAfter.Identity != parent.Identity || current.Identity != readable.Identity || current.Version != readable.Version || files.Describe(held).Version != readable.Version {
		return empty, asset, "source_changed"
	}
	if ctx.Err() != nil {
		return empty, asset, files.Code(ctx.Err())
	}
	if !s.active(auth, state.RootID, "read") || !s.active(auth, state.RootID, "list") {
		return empty, asset, "permission_denied"
	}
	asset = store.VideoAsset{RootID: state.RootID, RootRevision: state.Revision, ParentIdentity: parent.Identity, Name: path.Base(item.Path), Path: item.Path,
		Identity: local.Identity, Version: local.Version, ReadRevision: root.Revision, ReadParentIdentity: readParent.Identity, ReadIdentity: readable.Identity, ReadVersion: readable.Version,
		SizeBytes: local.Size, ModifiedMS: local.ModifiedMS, MediaType: config.RecordingMediaType(item.Path)}
	item.ReadVersion = readable.Version
	return item, asset, ""
}

func videoParent(root *files.Root, name string) (files.Info, error) {
	if err := root.Check(name); err != nil {
		return files.Info{}, err
	}
	file, err := root.FS.OpenFile(name, os.O_RDONLY|syscall.O_DIRECTORY|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return files.Info{}, err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return files.Info{}, err
	}
	if !info.IsDir() {
		return files.Info{}, files.ErrUnsupported
	}
	return files.Describe(info), nil
}

func (s *Server) registerVideo(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Root      string `json:"root_id"`
		Candidate string `json:"candidate_id"`
		Version   string `json:"version"`
	}
	if !decode(w, r, &input) {
		return
	}
	auth, state, ok := s.videoAccess(w, r, input.Root)
	if !ok {
		return
	}
	ctx, cancel := files.Deadline(r.Context())
	defer cancel()
	item, asset, code := s.videoCandidate(ctx, auth, state, input.Candidate, input.Version)
	if code != "" {
		fail(w, r, code)
		return
	}
	if asset.MediaType == "" {
		fail(w, r, "video_format_required")
		return
	}
	video, created, err := s.store.RegisterVideo(ctx, auth.principal.ID, item, asset)
	if err != nil {
		videoStoreFailure(w, r, err)
		return
	}
	status := http.StatusOK
	if created {
		status = http.StatusCreated
	}
	send(w, status, map[string]any{"video_id": video.ID, "asset_id": video.CurrentAssetID, "created": created, "mapping_revision": video.MappingRevision, "state": video.Asset.State})
}

func videoStoreFailure(w http.ResponseWriter, r *http.Request, err error) {
	fail(w, r, videoErrorCode(err))
}

func videoErrorCode(err error) string {
	switch {
	case errors.Is(err, store.ErrConflict):
		return "video_mapping_changed"
	case errors.Is(err, store.ErrNotFound):
		return "not_found"
	case errors.Is(err, store.ErrVideoOutputInUse):
		return "video_replacement_output_in_use"
	case errors.Is(err, store.ErrVideoPending):
		return "video_replacement_pending"
	case errors.Is(err, store.ErrVideoKept):
		return "video_replacement_kept"
	case errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded):
		return files.Code(err)
	default:
		return "storage_failure"
	}
}

func (s *Server) readBoundVideo(asset store.VideoAsset) bool {
	return s.monitor.OnDemand(asset.RootID) && asset.Identity == asset.ReadIdentity && asset.Version == asset.ReadVersion
}

func (s *Server) currentVideoObject(root *files.Root, asset store.VideoAsset, name string) (files.Info, error) {
	item := store.MonitorCandidate{RootID: asset.RootID, Revision: asset.RootRevision, Path: name}
	if s.readBoundVideo(asset) {
		return s.currentShareObject(root, item)
	}
	return s.monitor.Current(item)
}

// locateVideo resolves a saved parent identity before opening the leaf through
// the caller's NAS session. Parent enumeration authorizes missing-file metadata.
func (s *Server) locateVideo(ctx context.Context, auth requestAuth, root *files.Root, video store.Video) (store.VideoAsset, bool, string) {
	asset := video.Asset
	if strings.HasPrefix(asset.ReadIdentity, "watch:") && s.recordingRules(asset.RootID).Managed(asset.Path) {
		st := s.watchState(asset.RootID)
		info, err := root.Stat(asset.Path)
		if err != nil {
			return asset, false, files.Code(err)
		}
		live, _, code := s.checkShareVideoFile(ctx, st, root, asset.Path, info.Version)
		if code != "" {
			return asset, false, code
		}
		if live.Identity != asset.Identity || live.Version != asset.Version || live.RootRevision != asset.RootRevision {
			return asset, false, "video_source_mismatch"
		}
		if err := s.store.ConfirmWatchRead(ctx, video, live); err != nil {
			return asset, false, videoErrorCode(err)
		}
		asset.ReadIdentity, asset.ReadVersion, asset.ReadRevision, asset.ReadParentIdentity = live.ReadIdentity, live.ReadVersion, live.ReadRevision, live.ReadParentIdentity
	}
	if root.Revision != asset.ReadRevision {
		return asset, false, "root_mapping_changed"
	}
	parentPath, ok := s.monitor.Directory(asset.RootID, asset.RootRevision, asset.ParentIdentity)
	if !ok {
		if !s.monitor.OnDemand(asset.RootID) {
			return asset, false, "video_location_unavailable"
		}
		parentPath = path.Dir(asset.Path)
		if !s.readBoundVideo(asset) {
			localParent, err := s.currentVideoObject(root, asset, parentPath)
			if err != nil || !localParent.Directory || localParent.Identity != asset.ParentIdentity {
				return asset, false, "video_location_unavailable"
			}
		}
	}
	name := path.Join(parentPath, asset.Name)
	asset.Path = name
	parent, err := videoParent(root, parentPath)
	if err != nil {
		return asset, false, files.Code(err)
	}
	readBound := s.readBoundVideo(asset)
	if parent.Identity != asset.ReadParentIdentity && asset.State != "location_pending" {
		if readBound {
			return asset, false, "video_location_unavailable"
		}
		return asset, true, "video_source_mismatch"
	}
	asset.ReadParentIdentity = parent.Identity
	if readBound {
		asset.ParentIdentity = parent.Identity
	}
	file, readable, err := root.OpenRegular(name)
	if err != nil {
		if files.Code(err) == "not_found" {
			return asset, true, "video_location_unavailable"
		}
		return asset, false, files.Code(err)
	}
	defer file.Close()
	local, err := s.currentVideoObject(root, asset, name)
	if err != nil {
		return asset, true, "video_location_unavailable"
	}
	if local.Directory || local.Identity != asset.Identity || local.Version != asset.Version || readable.Identity != asset.ReadIdentity || readable.Version != asset.ReadVersion ||
		readable.Size != asset.SizeBytes || readable.ModifiedMS != asset.ModifiedMS {
		return asset, true, "video_source_mismatch"
	}
	after, err := root.Stat(name)
	if err != nil {
		if files.Code(err) == "not_found" {
			return asset, true, "video_location_unavailable"
		}
		return asset, true, files.Code(err)
	}
	held, err := file.Stat()
	if err != nil {
		return asset, false, files.Code(err)
	}
	if after.Identity != asset.ReadIdentity || after.Version != asset.ReadVersion || files.Describe(held).Version != asset.ReadVersion {
		return asset, true, "video_source_mismatch"
	}
	if ctx.Err() != nil {
		return asset, false, files.Code(ctx.Err())
	}
	if !s.active(auth, asset.RootID, "read") || !s.active(auth, asset.RootID, "list") {
		return asset, false, "permission_denied"
	}
	return asset, true, ""
}

func (s *Server) visibleVideo(ctx context.Context, auth requestAuth, root *files.Root, video store.Video) (videoView, bool, string) {
	view := videoResponse(video)
	asset, authorized, code := s.locateVideo(ctx, auth, root, video)
	if code == "permission_denied" || code == "unsupported_file_type" {
		return videoView{}, false, ""
	}
	if code != "" && code != "video_source_mismatch" && code != "video_location_unavailable" && code != "root_mapping_changed" && code != "not_found" {
		return videoView{}, false, code
	}
	unavailableState, unavailableReason := "needs_verification", code
	if code == "video_location_unavailable" && video.Asset.State == "missing" {
		unavailableState, unavailableReason = "missing", "source_missing"
		if strings.HasPrefix(video.Asset.Reason, "watch_") {
			unavailableReason = video.Asset.Reason
		}
	}
	if !authorized {
		if video.Creator != auth.principal.ID {
			return videoView{}, false, ""
		}
		view.State, view.Reason = unavailableState, unavailableReason
		return view, true, ""
	}
	view.Path, view.SizeBytes, view.MediaType = asset.Path, asset.SizeBytes, asset.MediaType
	if code != "" {
		if code == "video_source_mismatch" && (video.Asset.State == "tracked" || video.Asset.State == "location_pending") {
			marked, err := s.store.MarkVideoState(ctx, video, "needs_verification", code)
			if errors.Is(err, store.ErrConflict) {
				return videoView{}, false, "video_mapping_changed"
			}
			if err != nil {
				return videoView{}, false, "storage_failure"
			}
			view = videoResponse(marked)
			view.Path, view.SizeBytes, view.MediaType = asset.Path, asset.SizeBytes, asset.MediaType
		}
		view.State, view.Reason = unavailableState, unavailableReason
		view.CanManageReplacement = replacementSourceVisible(authorized, code) && s.videoManagementActive(auth, asset.RootID)
		return view, true, ""
	}
	view.CanVerify = true
	confirmed, err := s.store.ConfirmVideoLocation(ctx, video, asset, false)
	if errors.Is(err, store.ErrConflict) {
		return videoView{}, false, "video_mapping_changed"
	}
	if err != nil {
		return videoView{}, false, "storage_failure"
	}
	view = videoResponse(confirmed)
	view.Path, view.SizeBytes, view.MediaType, view.CanVerify = asset.Path, asset.SizeBytes, asset.MediaType, true
	view.CanManageReplacement = s.videoManagementActive(auth, asset.RootID)
	view.CanManagePublication = s.videoSharingEnabled(asset.RootID) && (view.CanManageReplacement || s.videoSharingActive(auth, asset.RootID))
	return view, true, ""
}

func (s *Server) getVideo(w http.ResponseWriter, r *http.Request) {
	auth, _, ok := s.videoAccess(w, r, r.URL.Query().Get("root"))
	if !ok {
		return
	}
	if !validVideoToken(r.PathValue("id"), 32) {
		fail(w, r, "invalid_request")
		return
	}
	ctx, cancel := files.Deadline(r.Context())
	defer cancel()
	video, err := s.store.GetVideo(ctx, r.URL.Query().Get("root"), r.PathValue("id"))
	if err != nil {
		videoStoreFailure(w, r, err)
		return
	}
	root, release, err := s.openRoot(ctx, auth.principal, video.Asset.RootID)
	if err != nil {
		fail(w, r, files.Code(err))
		return
	}
	defer release()
	view, visible, code := s.visibleVideo(ctx, auth, root, video)
	if code != "" {
		fail(w, r, code)
		return
	}
	if !visible {
		fail(w, r, "not_found")
		return
	}
	send(w, http.StatusOK, view)
}

func (s *Server) listVideos(w http.ResponseWriter, r *http.Request) {
	auth, state, ok := s.videoAccess(w, r, r.URL.Query().Get("root"))
	if !ok {
		return
	}
	before, id := int64(0), ""
	if value := r.URL.Query().Get("before"); value != "" {
		parts := strings.Split(value, ":")
		if len(parts) != 2 || !validVideoToken(parts[1], 32) {
			fail(w, r, "invalid_request")
			return
		}
		var err error
		before, err = strconv.ParseInt(parts[0], 10, 64)
		if err != nil || before < 1 {
			fail(w, r, "invalid_request")
			return
		}
		id = parts[1]
	}
	ctx, cancel := files.Deadline(r.Context())
	defer cancel()
	filter, ok := recordFilter(w, r)
	if !ok {
		return
	}
	items, err := s.store.FilterVideos(ctx, state.RootID, before, id, 100, filter)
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
	visible := []videoView{}
	next := ""
	more := false
	for index, item := range items {
		next = strconv.FormatInt(item.CreatedMS, 10) + ":" + item.ID
		view, allowed, code := s.visibleVideo(ctx, auth, root, item)
		if code != "" {
			fail(w, r, code)
			return
		}
		if allowed && visibleRecordMatches(filter, view.State, view.Path) {
			visible = append(visible, view)
		}
		if len(visible) == 20 {
			more = index+1 < len(items) || len(items) == 100
			break
		}
	}
	more = more || len(items) == 100
	if !more {
		next = ""
	}
	send(w, http.StatusOK, map[string]any{"videos": visible, "next_before": next, "more": more})
}

func (s *Server) verifyVideo(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Root     string `json:"root_id"`
		Revision int64  `json:"mapping_revision"`
	}
	if !decode(w, r, &input) {
		return
	}
	auth, _, ok := s.videoAccess(w, r, input.Root)
	if !ok {
		return
	}
	if !validVideoToken(r.PathValue("id"), 32) || input.Revision < 1 {
		fail(w, r, "invalid_request")
		return
	}
	ctx, cancel := files.Deadline(r.Context())
	defer cancel()
	video, err := s.store.GetVideo(ctx, input.Root, r.PathValue("id"))
	if err != nil {
		videoStoreFailure(w, r, err)
		return
	}
	if video.MappingRevision != input.Revision {
		fail(w, r, "video_mapping_changed")
		return
	}
	root, release, err := s.openRoot(ctx, auth.principal, input.Root)
	if err != nil {
		fail(w, r, files.Code(err))
		return
	}
	defer release()
	asset, authorized, code := s.locateVideo(ctx, auth, root, video)
	if code != "" {
		fail(w, r, code)
		return
	}
	if !authorized {
		fail(w, r, "permission_denied")
		return
	}
	confirmed, err := s.store.ConfirmVideoLocation(ctx, video, asset, true)
	if err != nil {
		videoStoreFailure(w, r, err)
		return
	}
	view := videoResponse(confirmed)
	view.Path, view.SizeBytes, view.MediaType, view.CanVerify = asset.Path, asset.SizeBytes, asset.MediaType, true
	view.CanManageReplacement = s.videoManagementActive(auth, asset.RootID)
	send(w, http.StatusOK, view)
}

func (s *Server) relocateVideo(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Root      string `json:"root_id"`
		Candidate string `json:"candidate_id"`
		Version   string `json:"version"`
		Revision  int64  `json:"mapping_revision"`
	}
	if !decode(w, r, &input) {
		return
	}
	auth, state, ok := s.videoAccess(w, r, input.Root)
	if !ok {
		return
	}
	if !validVideoToken(r.PathValue("id"), 32) || input.Revision < 1 {
		fail(w, r, "invalid_request")
		return
	}
	ctx, cancel := files.Deadline(r.Context())
	defer cancel()
	video, err := s.store.GetVideo(ctx, input.Root, r.PathValue("id"))
	if err != nil {
		videoStoreFailure(w, r, err)
		return
	}
	if video.MappingRevision != input.Revision {
		fail(w, r, "video_mapping_changed")
		return
	}
	_, asset, code := s.videoCandidate(ctx, auth, state, input.Candidate, input.Version)
	if code != "" {
		fail(w, r, code)
		return
	}
	if asset.Identity != video.Asset.Identity || asset.Version != video.Asset.Version || asset.ReadIdentity != video.Asset.ReadIdentity || asset.ReadVersion != video.Asset.ReadVersion ||
		asset.RootRevision != video.Asset.RootRevision || asset.ReadRevision != video.Asset.ReadRevision {
		fail(w, r, "video_source_mismatch")
		return
	}
	confirmed, err := s.store.ConfirmVideoLocation(ctx, video, asset, true)
	if err != nil {
		videoStoreFailure(w, r, err)
		return
	}
	view := videoResponse(confirmed)
	view.Path, view.SizeBytes, view.MediaType, view.CanVerify = asset.Path, asset.SizeBytes, confirmed.Asset.MediaType, true
	view.CanManageReplacement = s.videoManagementActive(auth, asset.RootID)
	send(w, http.StatusOK, view)
}
