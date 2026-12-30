package server

import (
	"context"
	"errors"
	"net/http"
	"path"
	"slices"
	"time"

	"github.com/a01lu01/nas-file-manager-server/internal/config"
	"github.com/a01lu01/nas-file-manager-server/internal/files"
	"github.com/a01lu01/nas-file-manager-server/internal/monitor"
	"github.com/a01lu01/nas-file-manager-server/internal/store"
)

type fileShareInput struct {
	Root     string          `json:"root_id"`
	Kind     string          `json:"kind"`
	Path     string          `json:"path"`
	Version  string          `json:"version,omitempty"`
	VideoID  string          `json:"video_id,omitempty"`
	Revision int64           `json:"mapping_revision,omitempty"`
	CheckID  string          `json:"encoding_check_id,omitempty"`
	Rules    *fileShareRules `json:"rules,omitempty"`
	NewLink  *bool           `json:"new_link,omitempty"`
}

type fileShareChoice struct {
	VideoID       string          `json:"video_id"`
	Path          string          `json:"path"`
	Revision      int64           `json:"mapping_revision"`
	SourceReady   bool            `json:"source_ready"`
	Current       bool            `json:"current"`
	Bound         bool            `json:"bound"`
	Published     bool            `json:"published"`
	CheckID       string          `json:"encoding_check_id,omitempty"`
	UsingEncoding bool            `json:"using_encoding,omitempty"`
	Share         *videoShareView `json:"share,omitempty"`
}

type fileShareOptions struct {
	Kind    string            `json:"kind"`
	Choices []fileShareChoice `json:"choices,omitempty"`
	Share   *videoShareView   `json:"share,omitempty"`
}

type fileShareResult struct {
	videoShareView
	Kind     string `json:"kind"`
	VideoID  string `json:"video_id,omitempty"`
	Revision int64  `json:"mapping_revision,omitempty"`
	Reused   bool   `json:"reused"`
}

func readObject(info files.Info) store.ReadObject {
	return store.ReadObject{Identity: info.Identity, Version: info.Version}
}

func mappingBindings(ctx context.Context, db *store.Store, root *files.Root, list []files.Info) (map[store.ReadObject]store.VideoBinding, error) {
	objects := make([]store.ReadObject, 0, len(list))
	for _, info := range list {
		if !info.Directory && config.RecordingExtension(info.Name) != "" {
			objects = append(objects, readObject(info))
		}
	}
	return db.VideoBindings(ctx, root.Config.ID, root.Revision, objects)
}

// On-demand scopes obtain metadata through the caller's authorized root.
func (s *Server) currentShareObject(root *files.Root, item store.MonitorCandidate) (files.Info, error) {
	if !s.monitor.OnDemand(item.RootID) {
		return s.monitor.Current(item)
	}
	state, ok := s.monitor.Status(item.RootID)
	if !ok {
		return files.Info{}, files.ErrChanged
	}
	if item.Revision != state.Revision || root.Config.ID != item.RootID || !sharePathAllowed(item.Path) {
		return files.Info{}, files.ErrChanged
	}
	name, err := files.Path(item.Path, true)
	if err != nil {
		return files.Info{}, err
	}
	return root.Stat(name)
}

// NAS sessions reuse the application principal kind for file permissions.
func (auth requestAuth) usesApplicationKey() bool {
	return auth.token == "" && auth.principal.Kind == "application"
}

func (s *Server) fileSharingAccess(w http.ResponseWriter, r *http.Request, id string) (requestAuth, store.MonitorState, bool) {
	auth, state, ok := s.monitorAccess(w, r, id)
	if !ok {
		return auth, state, false
	}
	if !s.videoSharingEnabled(id) {
		fail(w, r, "capability_unavailable")
		return auth, state, false
	}
	if !s.videoSharingActive(auth, id) {
		fail(w, r, "permission_denied")
		return auth, state, false
	}
	return auth, state, true
}

func (s *Server) fileShareOptions(w http.ResponseWriter, r *http.Request) {
	values := r.URL.Query()
	id, kind := values.Get("root"), values.Get("kind")
	if !isManagedShareKind(kind) {
		fail(w, r, "invalid_request")
		return
	}
	auth, state, ok := s.fileSharingAccess(w, r, id)
	if !ok {
		return
	}
	name, ok := requestPath(w, r, kind == "folder")
	if !ok || !sharePathAllowed(name) || s.invalidMountPath(id, name) {
		if ok {
			fail(w, r, "invalid_path")
		}
		return
	}
	ctx, cancel := files.Deadline(r.Context())
	defer cancel()
	root, release, err := s.openRoot(ctx, auth.principal, id)
	if err != nil {
		fail(w, r, files.Code(err))
		return
	}
	defer release()
	if kind == "folder" {
		s.folderShareOptions(w, r, ctx, auth, state, root, name, values.Get("version"))
		return
	}
	if kind != "video" {
		s.handleDirectFileShare(w, r, ctx, auth, root, name, values.Get("version"), kind, time.Now(), 0, store.ShareCreation{})
		return
	}
	file, info, err := root.OpenRegular(name)
	if err != nil {
		fail(w, r, files.Code(err))
		return
	}
	file.Close()
	if config.RecordingExtension(name) == "" {
		fail(w, r, "video_format_required")
		return
	}
	if info.Version != values.Get("version") {
		fail(w, r, "precondition_failed")
		return
	}
	if !s.videoManagementActive(auth, id) {
		options := fileShareOptions{Kind: kind}
		object := readObject(info)
		bindings, err := s.store.VideoBindings(ctx, id, root.Revision, []store.ReadObject{object})
		if err != nil {
			fail(w, r, "storage_failure")
			return
		}
		if bound := bindings[object]; bound.Current {
			share, err := s.store.ActiveVideoShare(ctx, auth.principal.ID, id, bound.VideoID, time.Now().UnixMilli())
			if err != nil && !errors.Is(err, store.ErrNotFound) {
				fail(w, r, "storage_failure")
				return
			}
			if err == nil {
				view := s.shareView(ctx, share)
				options.Share = &view
			}
		}
		send(w, http.StatusOK, options)
		return
	}
	parent, err := videoParent(root, path.Dir(name))
	if err != nil {
		fail(w, r, files.Code(err))
		return
	}
	options, code := s.videoShareChoices(ctx, auth, state, root, name, info, parent)
	if code != "" {
		fail(w, r, code)
		return
	}
	if !s.videoSharingActive(auth, id) || !s.videoManagementActive(auth, id) {
		fail(w, r, "permission_denied")
		return
	}
	send(w, http.StatusOK, fileShareOptions{Kind: kind, Choices: options})
}

func (s *Server) videoShareChoices(ctx context.Context, auth requestAuth, state store.MonitorState, root *files.Root, name string, info, parent files.Info) ([]fileShareChoice, string) {
	bindings, err := mappingBindings(ctx, s.store, root, []files.Info{info})
	if err != nil {
		return nil, "storage_failure"
	}
	bound := bindings[readObject(info)]
	var choices []store.Video
	var reservedVideoID string
	if bound.VideoID != "" {
		v, err := s.store.GetVideo(ctx, state.RootID, bound.VideoID)
		if err != nil {
			return nil, videoErrorCode(err)
		}
		choices = append(choices, v)
	} else if config.RecordingExtension(name) == ".mp4" {
		var code string
		choices, reservedVideoID, code = s.mp4ShareChoices(ctx, state, root, name, info, parent)
		if code != "" {
			return nil, code
		}
	}
	items := make([]fileShareChoice, 0, len(choices))
	for _, v := range choices {
		if v.Asset.RootRevision != state.Revision {
			continue
		}
		asset, permitted, code := s.locateVideo(ctx, auth, root, v)
		reserved := reservedVideoID == v.ID
		if bound.VideoID == "" && !reserved && !s.matchesRecordingSource(state.RootID, name, asset.Path) {
			continue
		}
		if !replacementSourceVisible(permitted, code) && !(reserved && permitted && code == "video_source_mismatch") {
			if reserved {
				return nil, "video_location_unavailable"
			}
			continue
		}
		choice := fileShareChoice{VideoID: v.ID, Path: asset.Path, Revision: v.MappingRevision, SourceReady: code == "",
			Current: bound.Current && bound.VideoID == v.ID, Bound: bound.VideoID == v.ID || reserved, Published: v.PublishedAssetID != ""}
		share, err := s.store.ActiveVideoShare(ctx, auth.principal.ID, state.RootID, v.ID, time.Now().UnixMilli())
		if err == nil {
			view := s.shareView(ctx, share)
			choice.Share = &view
		} else if !errors.Is(err, store.ErrNotFound) {
			return nil, "storage_failure"
		}
		if choice.Current && s.mediaOutput != nil {
			if choice.Published {
				publication, err := s.store.GetVideoPublication(ctx, v.PublishedAssetID, v.ID, state.RootID)
				if err != nil {
					return nil, "storage_failure"
				}
				choice.UsingEncoding = publication.CheckID != ""
				if publication.Actor == auth.principal.ID && choice.UsingEncoding {
					choice.CheckID = publication.CheckID
				}
			}
			if !choice.UsingEncoding {
				check, _, err := s.store.PublicationCandidate(ctx, auth.principal.ID, v)
				if err == nil {
					choice.CheckID = check.ID
				}
			}
		}
		items = append(items, choice)
	}
	return items, ""
}

func (s *Server) mp4ShareChoices(ctx context.Context, state store.MonitorState, root *files.Root, name string, info, parent files.Info) (choices []store.Video, reservedVideoID, code string) {
	location := store.MonitorCandidate{RootID: state.RootID, Revision: state.Revision, Path: name}
	evidence, code := s.inspectShareLocation(ctx, root, location, info)
	if code != "" {
		return nil, "", code
	}
	reservation, err := s.store.FileVideoReservation(ctx, evidence.binding(root, location, info))
	if err == nil {
		video, err := s.store.GetVideo(ctx, state.RootID, reservation.VideoID)
		if err != nil {
			return nil, "", videoErrorCode(err)
		}
		if video.Asset.RootRevision != state.Revision || video.Asset.ReadRevision != root.Revision || video.CurrentAssetID != reservation.SourceAssetID {
			return nil, "", "video_mapping_changed"
		}
		return []store.Video{video}, video.ID, ""
	}
	if !errors.Is(err, store.ErrNotFound) {
		return nil, "", "storage_failure"
	}

	choices, code = s.recordingShareChoices(ctx, root, state, name, parent)
	return choices, "", code
}

func (s *Server) recordingRules(root string) *config.VideoRegistration {
	if rules := s.config.FileMonitoring.VideoRegistrationFor(root); rules != nil {
		return rules
	}
	return &config.VideoRegistration{}
}

func (s *Server) matchesRecordingSource(root, output, source string) bool {
	ext := config.RecordingExtension(source)
	return ext != "" && slices.Contains(s.recordingRules(root).SourceStems(output), source[:len(source)-len(ext)])
}

func (s *Server) recordingShareChoices(ctx context.Context, root *files.Root, state store.MonitorState, name string, outputParent files.Info) ([]store.Video, string) {
	stems := s.recordingRules(state.RootID).SourceStems(name)
	directories := []string{}
	byDirectory := make(map[string][]string)
	for _, stem := range stems {
		directory := path.Dir(stem)
		if _, exists := byDirectory[directory]; !exists {
			directories = append(directories, directory)
		}
		byDirectory[directory] = append(byDirectory[directory], stem)
	}
	var choices []store.Video
	seen := make(map[string]bool)
	for _, directory := range directories {
		authorized := outputParent
		if directory != path.Dir(name) {
			var err error
			authorized, err = videoParent(root, directory)
			if err != nil {
				code := files.Code(err)
				if code == "not_found" || code == "permission_denied" || code == "unsupported_file_type" {
					continue
				}
				return nil, code
			}
		}
		parent := store.MonitorCandidate{RootID: state.RootID, Revision: state.Revision, Path: directory}
		identities := []string{authorized.Identity}
		if local, err := s.monitor.Current(parent); err == nil && local.Directory && local.Identity != authorized.Identity {
			identities = append(identities, local.Identity)
		}
		items, err := s.store.FileVideoChoices(ctx, state.RootID, state.Revision, identities, byDirectory[directory])
		if err != nil {
			return nil, "storage_failure"
		}
		for _, video := range items {
			if !seen[video.ID] {
				choices = append(choices, video)
				seen[video.ID] = true
			}
		}
	}
	return choices, ""
}

func (s *Server) shareFile(w http.ResponseWriter, r *http.Request) {
	var input fileShareInput
	if !decode(w, r, &input) {
		return
	}
	isFolder := input.Kind == "folder"
	hasTarget := input.VideoID != ""
	if !isManagedShareKind(input.Kind) ||
		hasTarget != (input.Revision > 0) || (hasTarget && !validVideoToken(input.VideoID, 32)) ||
		(input.Revision < 0) || (input.CheckID != "" && (!hasTarget || !validVideoToken(input.CheckID, 32))) ||
		(input.Kind != "video" && hasTarget) || (!isFolder && !validVideoToken(input.Version, 64)) ||
		(isFolder && input.Version != "" && !validVideoToken(input.Version, 64)) {
		fail(w, r, "invalid_request")
		return
	}
	name, err := files.Path(input.Path, isFolder)
	if err != nil || !sharePathAllowed(name) || s.invalidMountPath(input.Root, name) {
		fail(w, r, "invalid_path")
		return
	}
	auth, state, ok := s.fileSharingAccess(w, r, input.Root)
	if !ok {
		return
	}
	application := auth.usesApplicationKey()
	canPublish := !application && s.videoManagementActive(auth, input.Root)
	if !canPublish && hasTarget {
		fail(w, r, "permission_denied")
		return
	}
	ctx, cancel := files.Deadline(r.Context())
	defer cancel()
	now := time.Now()
	creation, expires, code := s.shareCreation(r, input, now)
	if code != "" {
		fail(w, r, code)
		return
	}
	if application && input.Rules != nil {
		creation.AcceptReuse = s.reuseValidator(*input.Rules)
	}
	creation.ReuseExisting = auth.token != "" && input.NewLink == nil || input.NewLink != nil && !*input.NewLink
	if input.Kind == "video" {
		unlock, err := s.publicationSlot(ctx, input.Root)
		if err != nil {
			fail(w, r, files.Code(err))
			return
		}
		defer unlock()
	}
	root, release, err := s.openRoot(ctx, auth.principal, input.Root)
	if err != nil {
		fail(w, r, files.Code(err))
		return
	}
	defer release()
	if s.priorFileShare(w, r, ctx, root, name, auth.principal.ID, input, creation, now.UnixMilli()) {
		return
	}
	if isFolder {
		s.shareFolder(w, r, ctx, auth, state, root, name, input.Version, now, expires, creation)
		return
	}
	if input.Kind != "video" {
		s.handleDirectFileShare(w, r, ctx, auth, root, name, input.Version, input.Kind, now, expires, creation)
		return
	}

	selected, code := s.checkShareSelection(ctx, auth, state, root, name, input)
	if code != "" {
		fail(w, r, code)
		return
	}
	if !s.videoSharingActive(auth, input.Root) || (hasTarget && !s.videoManagementActive(auth, input.Root)) {
		fail(w, r, "permission_denied")
		return
	}
	// An application can publish an exact file for the first time. Subsequent
	// links follow the current publication of that same readable source.
	selected.KeepPublication = !canPublish || !hasTarget
	selected.Creation = creation
	result, changed, err := s.store.ShareVideoFile(ctx, auth.principal.ID, selected, now.UnixMilli(), expires)
	if err != nil {
		publicationFailure(w, r, err)
		return
	}
	status := http.StatusOK
	if changed {
		status = http.StatusCreated
	}
	s.sendFileShare(w, r, status, fileShareResult{videoShareView: s.shareView(ctx, result.Share), Kind: "video", VideoID: result.VideoID, Revision: result.MappingRevision, Reused: !result.LinkCreated}, creation)
}

func (s *Server) checkShareSelection(ctx context.Context, auth requestAuth, state store.MonitorState, root *files.Root, name string, input fileShareInput) (store.VideoShareSelection, string) {
	result := store.VideoShareSelection{VideoID: input.VideoID, MappingRevision: input.Revision, CheckID: input.CheckID}
	var replacementSource string
	if input.VideoID != "" {
		v, err := s.store.GetVideo(ctx, state.RootID, input.VideoID)
		if err != nil {
			return result, videoErrorCode(err)
		}
		if v.Asset.RootRevision != state.Revision || v.Asset.ReadRevision != root.Revision {
			return result, "video_location_unavailable"
		}
		located, permitted, code := s.locateVideo(ctx, auth, root, v)
		replacementSource = located.Path
		if !replacementSourceVisible(permitted, code) {
			if !permitted || code != "video_source_mismatch" || input.CheckID != "" {
				return result, "video_location_unavailable"
			}
			result.RequireReservation = true
		}
		if input.CheckID != "" {
			check, out, err := s.store.ShareEncoding(ctx, auth.principal.ID, v, input.CheckID)
			if err != nil {
				if errors.Is(err, store.ErrNotFound) || errors.Is(err, store.ErrVideoPublicationUnavailable) {
					return result, "video_publication_unavailable"
				}
				return result, "storage_failure"
			}
			file, code := s.openVerifiedVideoOutput(check.ID, check.AttemptID, out)
			if code != "" {
				return result, code
			}
			file.Close()
			result.Asset, result.Output = v.Asset, out
			return result, ""
		}
	}
	var code string
	result.Asset, result.RecordingID, code = s.checkShareVideoFile(ctx, state, root, name, input.Version)
	if code != "" || replacementSource == "" || path.Dir(replacementSource) == path.Dir(name) ||
		s.matchesRecordingSource(state.RootID, name, replacementSource) {
		return result, code
	}
	// Recheck a cross-directory rule at submission, even if the options were
	// opened before a configuration change. Saved bindings are exact objects.
	object := store.ReadObject{Identity: result.Asset.ReadIdentity, Version: result.Asset.ReadVersion}
	bindings, err := s.store.VideoBindings(ctx, state.RootID, root.Revision, []store.ReadObject{object})
	if err != nil {
		return result, "storage_failure"
	}
	if bindings[object].VideoID != input.VideoID {
		result.RequireReservation = true
	}
	return result, ""
}

func (s *Server) checkShareVideoFile(ctx context.Context, state store.MonitorState, root *files.Root, name, version string) (store.VideoAsset, string, string) {
	mediaType := config.RecordingMediaType(name)
	if mediaType == "" {
		return store.VideoAsset{}, "", "video_format_required"
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	parentPath := path.Dir(name)
	readParent, err := videoParent(root, parentPath)
	if err != nil {
		return store.VideoAsset{}, "", files.Code(err)
	}
	location := store.MonitorCandidate{RootID: state.RootID, Revision: state.Revision, Path: name}
	file, info, err := root.OpenRegular(name)
	if err != nil {
		return store.VideoAsset{}, "", files.Code(err)
	}
	defer file.Close()
	if info.Version != version {
		return store.VideoAsset{}, "", "precondition_failed"
	}
	if info.Size <= 0 {
		return store.VideoAsset{}, "", "upload_incomplete"
	}
	evidence, code := s.inspectShareLocation(ctx, root, location, info)
	if code != "" {
		return store.VideoAsset{}, "", code
	}
	local, observed := evidence.current, evidence.observed
	stat := s.currentShareObject
	if evidence.useWatch {
		stat = func(_ *files.Root, item store.MonitorCandidate) (files.Info, error) {
			return s.monitor.Current(item)
		}
	}
	parentLocation := store.MonitorCandidate{RootID: state.RootID, Revision: state.Revision, Path: parentPath}
	localParent := readParent
	if !s.monitor.OnDemand(state.RootID) || evidence.useWatch {
		localParent, err = stat(root, parentLocation)
		if err != nil || !localParent.Directory {
			return store.VideoAsset{}, "", "source_changed"
		}
	}
	commits := s.monitor.Commits(state.RootID)
	observationID := monitor.CandidateID(state.RootID, state.Revision, observed.Identity)
	candidate, err := s.store.GetMonitorCandidate(ctx, state.RootID, state.Revision, observationID)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		return store.VideoAsset{}, "", "storage_failure"
	}
	recordingID, err := s.recordingForShare(ctx, location, observed, candidate, commits)
	if err != nil {
		return store.VideoAsset{}, "", "storage_failure"
	}
	current, err := root.Stat(name)
	if err != nil {
		return store.VideoAsset{}, "", files.Code(err)
	}
	held, err := file.Stat()
	if err != nil {
		return store.VideoAsset{}, "", files.Code(err)
	}
	finalLocal := current
	if !s.monitor.OnDemand(state.RootID) || evidence.useWatch {
		finalLocal, err = stat(root, location)
	}
	if err != nil || finalLocal.Identity != local.Identity || finalLocal.Version != local.Version ||
		current.Identity != info.Identity || current.Version != info.Version || files.Describe(held).Version != info.Version {
		return store.VideoAsset{}, "", "source_changed"
	}
	if ctx.Err() != nil {
		return store.VideoAsset{}, "", files.Code(ctx.Err())
	}
	return store.VideoAsset{
		RootID: state.RootID, RootRevision: state.Revision, ParentIdentity: localParent.Identity, Path: name, Name: path.Base(name),
		Identity: local.Identity, Version: local.Version, ReadRevision: root.Revision, ReadParentIdentity: readParent.Identity,
		ReadIdentity: info.Identity, ReadVersion: info.Version, SizeBytes: info.Size, ModifiedMS: info.ModifiedMS,
		MediaType: mediaType,
	}, recordingID, ""
}

// A share made just after a write may be ahead of the watcher transaction.
// Give a known writer's next exact observation time to reach the catalog.
func (s *Server) recordingForShare(ctx context.Context, location store.MonitorCandidate, observed files.Info, candidate store.MonitorCandidate, commits <-chan struct{}) (string, error) {
	if candidate.Recording == nil || candidate.State == "missing" || candidate.Path != location.Path || candidate.Identity != observed.Identity {
		return "", nil
	}
	id := candidate.Recording.ID
	if candidate.Version == observed.Version {
		return id, nil
	}
	state, ok := s.monitor.Status(location.RootID)
	if !ok || !s.monitor.Scoped(location.RootID) || candidate.State != "writing" || commits == nil ||
		state.RunID != candidate.Recording.RunID || state.GapCount != candidate.Recording.GapCount {
		return "", nil
	}
	wait := 2500 * time.Millisecond
	if deadline, ok := ctx.Deadline(); ok {
		wait = min(wait, time.Until(deadline)-250*time.Millisecond)
	}
	if wait <= 0 {
		return "", nil
	}
	waitCtx, cancel := context.WithTimeout(ctx, wait)
	defer cancel()
	for {
		select {
		case <-waitCtx.Done():
			return "", nil
		case <-commits:
			commits = s.monitor.Commits(location.RootID)
			current, err := s.store.GetMonitorCandidate(waitCtx, location.RootID, location.Revision, candidate.ID)
			if errors.Is(err, store.ErrNotFound) || waitCtx.Err() != nil {
				return "", nil
			}
			if err != nil {
				return "", err
			}
			if current.Recording == nil || current.Recording.ID != id || current.State == "missing" ||
				current.Path != location.Path || current.Identity != observed.Identity {
				return "", nil
			}
			if current.Version == observed.Version {
				return id, nil
			}
		}
	}
}

type shareLocationEvidence struct {
	current  files.Info
	observed files.Info
	useWatch bool
}

func (e shareLocationEvidence) binding(root *files.Root, location store.MonitorCandidate, readable files.Info) store.VideoAsset {
	return store.VideoAsset{RootID: location.RootID, RootRevision: location.Revision,
		Identity: e.current.Identity, Version: e.current.Version,
		ReadRevision: root.Revision, ReadIdentity: readable.Identity, ReadVersion: readable.Version}
}

func (s *Server) inspectShareLocation(ctx context.Context, root *files.Root, location store.MonitorCandidate, readable files.Info) (shareLocationEvidence, string) {
	var evidence shareLocationEvidence
	local, err := s.currentShareObject(root, location)
	if err != nil || local.Directory || local.Size != readable.Size || local.ModifiedMS != readable.ModifiedMS {
		return evidence, "source_changed"
	}
	evidence.current, evidence.observed = local, local
	if !s.monitor.Scoped(location.RootID) {
		return evidence, ""
	}
	watched, err := s.monitor.Current(location)
	if err != nil || watched.Directory || watched.Size != readable.Size || watched.ModifiedMS != readable.ModifiedMS {
		return evidence, ""
	}
	evidence.observed = watched
	if watched.Identity == local.Identity && watched.Version == local.Version {
		return evidence, ""
	}
	observed := shareLocationEvidence{current: watched}
	inUse, err := s.store.HasLocalShareBinding(ctx, observed.binding(root, location, readable))
	if err != nil {
		return evidence, "storage_failure"
	}
	if inUse || s.recordingRules(location.RootID).Managed(location.Path) {
		evidence.current, evidence.useWatch = watched, true
	}
	return evidence, ""
}
