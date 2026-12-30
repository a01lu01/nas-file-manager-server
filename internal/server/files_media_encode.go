package server

import (
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/a01lu01/nas-file-manager-server/internal/files"
	"github.com/a01lu01/nas-file-manager-server/internal/store"
)

// fileMediaEncodeOptions 返回当前用户在文件浏览页发起视频压缩派发所需的预设列表与可用目录范围。
func (s *Server) fileMediaEncodeOptions(w http.ResponseWriter, r *http.Request) {
	auth, ok := s.authenticate(w, r)
	if !ok {
		return
	}
	roots := []string{}
	for _, root := range s.config.Roots {
		if s.videoManagementActive(auth, root.ID) && s.mediaRootConfigured(root.ID) {
			roots = append(roots, root.ID)
		}
	}
	slices.Sort(roots)
	presets := []nodePreset{}
	if reg := s.fleet.registry.Load(); reg != nil {
		presets = slices.Clone(reg.Presets)
	}
	var nodes = []dispatchNode{}
	id := r.URL.Query().Get("root")
	folder := strings.TrimSuffix(r.URL.Query().Get("directory"), "/")
	probe := "file"
	if folder != "" && folder != "." {
		probe = folder + "/file"
	}
	video := slices.Contains(roots, id) && s.mediaOperation(id, probe, "encoding")
	heif := s.settingsAllowed(auth) && s.mediaOperation(id, probe, "heif") && s.mediaFileWriteAllowed(auth.principal, id)
	if video || heif {
		nodes = s.dispatchNodes(id)
	}
	send(w, http.StatusOK, map[string]any{"nodes": nodes, "heif_allowed": heif, "video_allowed": video,
		"output_enabled": s.mediaOutput != nil,
		"presets":        presets,
		"roots":          roots,
	})
}

// queueFileMediaEncoding 按文件路径派发视频压缩任务：未登记的视频会自动登记稳定视频 ID，再复用既有编码入队逻辑。
func (s *Server) queueFileMediaEncoding(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Targets []string                   `json:"target_nodes,omitempty"`
		RootID  string                     `json:"root_id"`
		Path    string                     `json:"path"`
		Version string                     `json:"version"`
		Profile store.MediaEncodingProfile `json:"profile"`
	}
	if !decode(w, r, &input) {
		return
	}
	auth, state, ok := s.mediaManagerAccess(w, r, input.RootID)
	if !ok {
		return
	}
	if !s.mediaOperation(input.RootID, input.Path, "encoding") {
		fail(w, r, "permission_denied")
		return
	}
	if !s.validDispatch(input.RootID, input.Targets, "encoding", input.Profile) {
		failField(w, r, "invalid_request", "target_nodes", "ineligible")
		return
	}
	if s.mediaOutput == nil {
		fail(w, r, "capability_unavailable")
		return
	}
	key := r.Header.Get("Idempotency-Key")
	if len(key) < 8 || len(key) > 128 || strings.ContainsAny(key, "\r\n\x00") || !validVideoToken(input.Version, 64) || !input.Profile.Valid() {
		fail(w, r, "invalid_request")
		return
	}
	name, err := files.Path(input.Path, false)
	if err != nil || s.invalidMountPath(input.RootID, name) {
		fail(w, r, "invalid_path")
		return
	}
	ctx, cancel := files.Deadline(r.Context())
	defer cancel()
	root, release, err := s.openRoot(ctx, auth.principal, input.RootID)
	if err != nil {
		fail(w, r, files.Code(err))
		return
	}
	defer release()

	asset, recordingID, code := s.checkShareVideoFile(ctx, state, root, name, input.Version)
	if code != "" {
		fail(w, r, code)
		return
	}
	if !s.mediaPathsAllowed(input.RootID, asset.Path) || !s.videoManagementActive(auth, input.RootID) {
		fail(w, r, "permission_denied")
		return
	}

	now := time.Now().UnixMilli()
	video, _, err := s.store.EnsureVideoForFile(ctx, auth.principal.ID, asset, recordingID, now)
	if err != nil {
		videoStoreFailure(w, r, err)
		return
	}
	checked := video.Asset
	checked.Path = asset.Path
	checked.ReadParentIdentity = asset.ReadParentIdentity
	if file, openCode := s.openMediaInput(ctx, root, checked); openCode != "" {
		fail(w, r, openCode)
		return
	} else {
		file.Close()
	}

	check, created, err := s.store.QueueMediaEncoding(ctx, auth.principal.ID, key, video, checked, input.Profile, now, input.Targets...)
	if err != nil {
		mediaCheckFailure(w, r, err)
		return
	}
	status := http.StatusOK
	if created {
		status = http.StatusCreated
	}
	send(w, status, mediaCheckResponse(check))
}
