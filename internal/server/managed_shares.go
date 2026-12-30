package server

import (
	"context"
	"errors"
	"net/http"
	"path"
	"strconv"
	"strings"
	"time"

	"github.com/a01lu01/nas-file-manager-server/internal/files"
	"github.com/a01lu01/nas-file-manager-server/internal/store"
)

const managedSharePageSize = 24

type managedShareView struct {
	ID               string `json:"id"`
	RootID           string `json:"root_id"`
	Kind             string `json:"kind"`
	Status           string `json:"status"`
	VideoID          string `json:"video_id,omitempty"`
	Name             string `json:"name,omitempty"`
	Path             string `json:"path,omitempty"`
	URL              string `json:"url,omitempty"`
	CreatedMS        int64  `json:"created_ms"`
	ExpiresMS        int64  `json:"expires_ms"`
	AccessMode       string `json:"access_mode"`
	PasscodeRequired bool   `json:"passcode_required,omitempty"`
	AllowDownload    bool   `json:"allow_download,omitempty"`
}

type managedSharePage struct {
	Items     []managedShareView `json:"items"`
	NextAfter string             `json:"next_after,omitempty"`
}

func isManagedShareKind(kind string) bool {
	return kind == "video" || kind == "folder" || kind == "image" || kind == "office" || kind == "file"
}

func parseShareCursor(value string) (store.ShareCursor, bool) {
	if value == "" {
		return store.ShareCursor{}, true
	}
	if len(value) > 60 {
		return store.ShareCursor{}, false
	}
	parts := strings.Split(value, ".")
	if len(parts) != 3 || !isManagedShareKind(parts[2]) || !validVideoToken(parts[1], 32) {
		return store.ShareCursor{}, false
	}
	ms, err := strconv.ParseInt(parts[0], 10, 64)
	return store.ShareCursor{CreatedMS: ms, ID: parts[1], Kind: parts[2]}, err == nil && ms > 0
}

func (s *Server) listManagedShares(w http.ResponseWriter, r *http.Request) {
	auth, ok := s.authenticate(w, r)
	if !ok {
		return
	}
	if auth.principal.Kind == "worker" {
		fail(w, r, "permission_denied")
		return
	}
	query := r.URL.Query()
	kind, status := query.Get("kind"), query.Get("status")
	cursor, valid := parseShareCursor(query.Get("after"))
	if !valid || kind != "" && !isManagedShareKind(kind) ||
		status != "" && status != "active" && status != "expired" && status != "revoked" {
		fail(w, r, "invalid_request")
		return
	}
	roots := []string{}
	for _, root := range s.config.Roots {
		if s.videoSharingActive(auth, root.ID) {
			roots = append(roots, root.ID)
		}
	}
	if auth.usesApplicationKey() {
		for _, m := range s.applicationMounts {
			if s.videoSharingActive(auth, m.id) {
				roots = append(roots, m.id)
			}
		}
	}
	page := managedSharePage{Items: []managedShareView{}}
	if len(roots) == 0 {
		send(w, http.StatusOK, page)
		return
	}
	ctx, cancel := files.Deadline(r.Context())
	defer cancel()
	owner := auth.principal.ID
	if s.settingsAllowed(auth) {
		owner = ""
	}
	shared, err := s.store.ListManagedShares(ctx, owner, roots, store.ShareListFilter{
		Kind: kind, Status: status, After: cursor, Now: time.Now().UnixMilli(),
	}, managedSharePageSize+1)
	if err != nil {
		fail(w, r, "storage_failure")
		return
	}
	if len(shared) > managedSharePageSize {
		shared = shared[:managedSharePageSize]
		last := shared[len(shared)-1]
		page.NextAfter = strconv.FormatInt(last.CreatedMS, 10) + "." + last.ID + "." + last.Kind
	}

	// Hold one root connection at a time. Resolve only this page and reuse
	// metadata checks when different links refer to the same target.
	byRoot := make(map[string][]int)
	views := make([]managedShareView, len(shared))
	for index, row := range shared {
		views[index] = managedShareView{ID: row.ID, Kind: row.Kind, RootID: row.RootID, VideoID: row.VideoID,
			Status: row.Status, CreatedMS: row.CreatedMS, ExpiresMS: row.ExpiresMS}
		byRoot[row.RootID] = append(byRoot[row.RootID], index)
	}
	for rootID, indices := range byRoot {
		root, release, err := s.openRoot(ctx, auth.principal, rootID)
		if err != nil {
			continue
		}
		s.resolveManagedShares(ctx, auth.principal.ID, root, shared, views, indices)
		release()
	}
	if ctx.Err() != nil {
		fail(w, r, files.Code(ctx.Err()))
		return
	}
	for _, row := range views {
		if s.videoSharingActive(auth, row.RootID) {
			access, _, err := s.shareAccess(ctx, row.ID)
			if err != nil {
				fail(w, r, "storage_failure")
				return
			}
			row.AccessMode, row.PasscodeRequired, row.AllowDownload = access.Mode, access.CodeProof != "", access.Download
			page.Items = append(page.Items, row)
		}
	}
	send(w, http.StatusOK, page)
}

type shareTargetLabel struct {
	name, path string
}

func (s *Server) resolveManagedShares(ctx context.Context, owner string, root *files.Root, shared []store.ManagedShare, views []managedShareView, indices []int) {
	videos := make(map[string]shareTargetLabel)
	folders := make(map[store.SharedFolder]shareTargetLabel)
	images := make(map[store.SharedImage]shareTargetLabel)
	for _, index := range indices {
		if ctx.Err() != nil {
			return
		}
		row := shared[index]
		view := &views[index]
		var target shareTargetLabel
		var loaded bool
		switch row.Kind {
		case "video":
			target, loaded = videos[row.VideoID]
			if !loaded {
				target = s.managedVideoLabel(ctx, root, row.VideoID, owner)
				videos[row.VideoID] = target
			}
			if target.name != "" && row.Status == "active" {
				view.URL = s.shareURL(ctx, "share", row.ID)
			}
		case "folder":
			target, loaded = folders[row.Folder]
			if !loaded {
				if name, accessible := s.sharedFolderLocation(root, store.FolderShare{SharedFolder: row.Folder}); accessible {
					label := path.Base(name)
					if name == "." {
						label = root.Config.Label
						if label == "" {
							label = root.Config.ID
						}
					}
					target = shareTargetLabel{name: label, path: name}
				}
				folders[row.Folder] = target
			}
			if target.name != "" && row.Status == "active" {
				view.URL = s.shareURL(ctx, "folder-share", row.ID)
			}
		case "image", "office", "file":
			target, loaded = images[row.Image]
			if !loaded {
				if image, code := imageTarget(root, row.Image.Path, row.Image.Version, row.Kind); code == "" && image == row.Image {
					target = shareTargetLabel{name: path.Base(image.Path), path: image.Path}
				}
				images[row.Image] = target
			}
			if target.name != "" && row.Status == "active" {
				view.URL = s.shareURL(ctx, "image-share", row.ID)
			}
		}
		view.Name, view.Path = target.name, target.path
	}
}

func (s *Server) managedVideoLabel(ctx context.Context, root *files.Root, videoID, owner string) shareTargetLabel {
	video, err := s.store.GetVideo(ctx, root.Config.ID, videoID)
	if err != nil {
		return shareTargetLabel{}
	}
	publication, err := s.store.GetVideoPublication(ctx, video.PublishedAssetID, video.ID, root.Config.ID)
	if err != nil {
		return shareTargetLabel{}
	}
	file, code := s.openPlaybackSource(ctx, root, video, publication, owner)
	if code != "" {
		return shareTargetLabel{}
	}
	if file == nil {
		file, code = s.openPlaybackOutput(ctx, publication)
		if code != "" {
			return shareTargetLabel{}
		}
	}
	file.Close()
	label := shareTargetLabel{name: playbackFilename(video.Asset.Name, publication)}
	if publication.CheckID == "" {
		label.path = video.Asset.Path
		if parent, ok := s.monitor.Directory(video.Asset.RootID, video.Asset.RootRevision, video.Asset.ParentIdentity); ok {
			label.path = path.Join(parent, video.Asset.Name)
		}
	}
	return label
}

func (s *Server) canManageShare(auth requestAuth, owner, root string) bool {
	return s.videoSharingActive(auth, root) && (owner == auth.principal.ID || s.settingsAllowed(auth))
}

func (s *Server) revokeManagedShare(w http.ResponseWriter, r *http.Request) {
	auth, ok := s.authenticate(w, r)
	if !ok {
		return
	}
	var input struct {
		Kind string `json:"kind"`
	}
	if !decode(w, r, &input) {
		return
	}
	id := r.PathValue("id")
	if !validVideoToken(id, 32) || !isManagedShareKind(input.Kind) {
		fail(w, r, "invalid_request")
		return
	}
	ctx, now := r.Context(), time.Now().UnixMilli()
	var owner, root, video string
	var err error
	switch input.Kind {
	case "video":
		var link store.VideoShare
		link, err = s.store.GetVideoShare(ctx, id, now)
		owner, root, video = link.Owner, link.RootID, link.VideoID
	case "folder":
		var link store.FolderShare
		link, err = s.store.GetFolderShare(ctx, id, now)
		owner, root = link.Owner, link.RootID
	default:
		var link store.ImageShare
		link, err = s.store.GetImageShare(ctx, id, now)
		owner, root = link.Owner, link.RootID
		if err == nil && link.Kind != input.Kind {
			err = store.ErrNotFound
		}
	}
	if err != nil {
		code := "storage_failure"
		if errors.Is(err, store.ErrNotFound) {
			code = "not_found"
		}
		fail(w, r, code)
		return
	}
	if !s.canManageShare(auth, owner, root) {
		fail(w, r, "permission_denied")
		return
	}
	switch input.Kind {
	case "video":
		err = s.store.RevokeVideoShare(ctx, id, owner, root, video, now)
	case "folder":
		err = s.store.RevokeFolderShare(ctx, id, owner, root, now)
	default:
		err = s.store.RevokeImageShare(ctx, id, owner, root, now)
	}
	if err != nil {
		videoStoreFailure(w, r, err)
		return
	}
	send(w, http.StatusOK, map[string]bool{"revoked": true})
}
