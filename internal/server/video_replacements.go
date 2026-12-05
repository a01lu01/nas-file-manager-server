package server

import (
	"context"
	"errors"
	"net/http"

	"github.com/a01lu01/nas-file-manager-server/internal/config"
	"github.com/a01lu01/nas-file-manager-server/internal/files"
	"github.com/a01lu01/nas-file-manager-server/internal/media"
	"github.com/a01lu01/nas-file-manager-server/internal/store"
)

type replacementContext struct {
	video        store.Video
	path         string
	root         *files.Root
	checkedAsset store.VideoAsset
	sourceReady  bool
}

type videoReplacementView struct {
	ID           string `json:"id"`
	State        string `json:"state"`
	StaleMapping bool   `json:"stale_mapping"`
	OutputPath   string `json:"output_path,omitempty"`
	OutputSize   int64  `json:"output_size_bytes,omitempty"`
	CreatedMS    int64  `json:"created_ms"`
	DecidedMS    int64  `json:"decided_ms,omitempty"`
	CanReopen    bool   `json:"can_reopen,omitempty"`
}

type replacementDetail struct {
	MappingRevision int64                 `json:"mapping_revision"`
	SourcePath      string                `json:"source_path"`
	SourceReady     bool                  `json:"source_ready"`
	Replacement     *videoReplacementView `json:"replacement"`
}

func (s *Server) videoManagementActive(auth requestAuth, root string) bool {
	return (auth.token != "" || auth.principal.Kind == "administrator") && s.active(auth, root, config.VideoManage) &&
		s.active(auth, root, "list") && s.active(auth, root, "read")
}

func (s *Server) replacementAccess(w http.ResponseWriter, r *http.Request, root string) (requestAuth, store.MonitorState, bool) {
	auth, state, ok := s.videoAccess(w, r, root)
	if !ok {
		return auth, state, false
	}
	if !s.videoManagementActive(auth, root) {
		fail(w, r, "permission_denied")
		return auth, state, false
	}
	if !validVideoToken(r.PathValue("id"), 32) {
		fail(w, r, "invalid_request")
		return auth, state, false
	}
	return auth, state, true
}

func replacementSourceVisible(authorized bool, code string) bool {
	return authorized && (code == "" || code == "video_location_unavailable")
}

func (s *Server) loadReplacementContext(ctx context.Context, auth requestAuth, state store.MonitorState, id string, revision int64) (replacementContext, func(), string) {
	video, err := s.store.GetVideo(ctx, state.RootID, id)
	if err != nil {
		return replacementContext{}, nil, videoErrorCode(err)
	}
	if video.Asset.RootRevision != state.Revision {
		return replacementContext{}, nil, "video_location_unavailable"
	}
	root, release, err := s.openRoot(ctx, auth.principal, state.RootID)
	if err != nil {
		return replacementContext{}, nil, files.Code(err)
	}
	asset, authorized, code := s.locateVideo(ctx, auth, root, video)
	if !replacementSourceVisible(authorized, code) {
		release()
		if code == "" || code == "permission_denied" || code == "unsupported_file_type" {
			code = "not_found"
		}
		return replacementContext{}, nil, code
	}
	if revision != 0 && revision != video.MappingRevision {
		release()
		return replacementContext{}, nil, "video_mapping_changed"
	}
	return replacementContext{video: video, path: asset.Path, root: root, checkedAsset: asset, sourceReady: code == ""}, release, ""
}

func replacementResponse(source replacementContext, result store.VideoReplacement, outputPath string) replacementDetail {
	detail := replacementDetail{
		MappingRevision: source.video.MappingRevision, SourcePath: source.path, SourceReady: source.sourceReady,
	}
	if result.ID != "" {
		replacement := &videoReplacementView{ID: result.ID, State: result.State, CreatedMS: result.CreatedMS, DecidedMS: result.DecidedMS,
			StaleMapping: result.MappingRevision != source.video.MappingRevision || result.SourceAssetID != source.video.CurrentAssetID ||
				result.PublishedAssetID != source.video.PublishedAssetID}
		if outputPath != "" {
			replacement.OutputPath, replacement.OutputSize = outputPath, result.Output.SizeBytes
			replacement.CanReopen = result.State == store.VideoReplacementKept && result.SourceAssetID == source.video.CurrentAssetID &&
				result.PublishedAssetID == source.video.PublishedAssetID
		}
		detail.Replacement = replacement
	}
	return detail
}

func (s *Server) checkedReplacementOutput(ctx context.Context, auth requestAuth, source replacementContext, result store.VideoReplacement) (store.VideoAsset, string) {
	if result.ID == "" {
		return store.VideoAsset{}, ""
	}
	asset, authorized, code := s.locateVideo(ctx, auth, source.root, store.Video{Asset: result.Output})
	switch code {
	case "":
		if authorized {
			return asset, ""
		}
	case "permission_denied", "not_found", "unsupported_file_type", "video_location_unavailable", "video_source_mismatch", "root_mapping_changed":
	default:
		return store.VideoAsset{}, code
	}
	return store.VideoAsset{}, "video_replacement_output_unavailable"
}

func (s *Server) getVideoReplacement(w http.ResponseWriter, r *http.Request) {
	auth, state, ok := s.replacementAccess(w, r, r.URL.Query().Get("root"))
	if !ok {
		return
	}
	ctx, cancel := files.Deadline(r.Context())
	defer cancel()
	source, release, code := s.loadReplacementContext(ctx, auth, state, r.PathValue("id"), 0)
	if code != "" {
		fail(w, r, code)
		return
	}
	defer release()
	result, err := s.store.LatestVideoReplacement(ctx, state.RootID, source.video.ID)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		videoStoreFailure(w, r, err)
		return
	}
	output, code := s.checkedReplacementOutput(ctx, auth, source, result)
	if code != "" && code != "video_replacement_output_unavailable" {
		fail(w, r, code)
		return
	}
	if !s.videoManagementActive(auth, state.RootID) {
		fail(w, r, "permission_denied")
		return
	}
	send(w, http.StatusOK, replacementResponse(source, result, output.Path))
}

func (s *Server) proposeVideoReplacement(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Root      string `json:"root_id"`
		Candidate string `json:"candidate_id"`
		Version   string `json:"version"`
		Revision  int64  `json:"mapping_revision"`
		Confirmed bool   `json:"confirmed"`
	}
	if !decode(w, r, &input) {
		return
	}
	auth, state, ok := s.replacementAccess(w, r, input.Root)
	if !ok {
		return
	}
	if input.Revision < 1 || !input.Confirmed || !validVideoToken(input.Candidate, 64) || !validVideoToken(input.Version, 64) {
		fail(w, r, "invalid_request")
		return
	}
	ctx, cancel := files.Deadline(r.Context())
	defer cancel()
	source, release, code := s.loadReplacementContext(ctx, auth, state, r.PathValue("id"), input.Revision)
	if code != "" {
		fail(w, r, code)
		return
	}
	release()
	item, output, code := s.videoCandidate(ctx, auth, state, input.Candidate, input.Version)
	if code != "" {
		fail(w, r, code)
		return
	}
	if !media.IsMP4Candidate(output.Path, output.MediaType) {
		fail(w, r, "video_replacement_mp4_required")
		return
	}
	if !s.videoManagementActive(auth, state.RootID) {
		fail(w, r, "permission_denied")
		return
	}
	result, created, err := s.store.ProposeVideoReplacement(ctx, auth.principal.ID, source.video, item, output)
	if err != nil {
		videoStoreFailure(w, r, err)
		return
	}
	status := http.StatusOK
	if created {
		status = http.StatusCreated
	}
	outputPath := ""
	if result.Output.Path == output.Path {
		outputPath = output.Path
	}
	send(w, status, replacementResponse(source, result, outputPath))
}

func (s *Server) keepVideoVersion(w http.ResponseWriter, r *http.Request) {
	s.decideVideoReplacement(w, r, false)
}

func (s *Server) reopenVideoReplacement(w http.ResponseWriter, r *http.Request) {
	s.decideVideoReplacement(w, r, true)
}

func (s *Server) decideVideoReplacement(w http.ResponseWriter, r *http.Request, reopen bool) {
	var input struct {
		Root        string `json:"root_id"`
		Replacement string `json:"replacement_id"`
		Revision    int64  `json:"mapping_revision"`
	}
	if !decode(w, r, &input) {
		return
	}
	auth, state, ok := s.replacementAccess(w, r, input.Root)
	if !ok {
		return
	}
	if input.Revision < 1 || !validVideoToken(input.Replacement, 32) {
		fail(w, r, "invalid_request")
		return
	}
	ctx, cancel := files.Deadline(r.Context())
	defer cancel()
	source, release, code := s.loadReplacementContext(ctx, auth, state, r.PathValue("id"), input.Revision)
	if code != "" {
		fail(w, r, code)
		return
	}
	defer release()
	if !s.videoManagementActive(auth, state.RootID) {
		fail(w, r, "permission_denied")
		return
	}
	if reopen {
		s.reopenCheckedCandidate(w, r, ctx, auth, source, input.Replacement)
		return
	}
	result, err := s.store.KeepVideoVersion(ctx, auth.principal.ID, source.video, input.Replacement)
	if err != nil {
		videoStoreFailure(w, r, err)
		return
	}
	output, _ := s.checkedReplacementOutput(ctx, auth, source, result)
	if !s.videoManagementActive(auth, state.RootID) {
		fail(w, r, "permission_denied")
		return
	}
	send(w, http.StatusOK, replacementResponse(source, result, output.Path))
}

func (s *Server) reopenCheckedCandidate(w http.ResponseWriter, r *http.Request, ctx context.Context, auth requestAuth, source replacementContext, keptID string) {
	root := source.video.Asset.RootID
	latest, err := s.store.LatestVideoReplacement(ctx, root, source.video.ID)
	if err != nil {
		videoStoreFailure(w, r, err)
		return
	}
	if latest.State == store.VideoReplacementKept && latest.ID != keptID {
		fail(w, r, "video_mapping_changed")
		return
	}
	output, code := s.checkedReplacementOutput(ctx, auth, source, latest)
	if code != "" {
		fail(w, r, code)
		return
	}
	if !s.videoManagementActive(auth, root) {
		fail(w, r, "permission_denied")
		return
	}
	reopened, err := s.store.ReopenVideoReplacement(ctx, auth.principal.ID, source.video, keptID, latest.ID, output)
	if err != nil {
		videoStoreFailure(w, r, err)
		return
	}
	send(w, http.StatusOK, replacementResponse(source, reopened, output.Path))
}
