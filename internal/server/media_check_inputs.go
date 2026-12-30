package server

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"path"
	"strconv"
	"strings"
	"time"

	"github.com/a01lu01/nas-file-manager-server/internal/config"
	"github.com/a01lu01/nas-file-manager-server/internal/files"
	"github.com/a01lu01/nas-file-manager-server/internal/store"
)

func parseMediaRange(value string, size int64) (int64, int64, bool) {
	const prefix = "bytes="
	if !strings.HasPrefix(value, prefix) || len(value) > 48 {
		return 0, 0, false
	}
	first, last, ok := strings.Cut(value[len(prefix):], "-")
	if !ok {
		return 0, 0, false
	}
	start, firstErr := strconv.ParseUint(first, 10, 63)
	end, lastErr := strconv.ParseUint(last, 10, 63)
	if firstErr != nil || lastErr != nil || size < 1 || end < start || end >= uint64(size) || end-start+1 > mediaRangeLimit {
		return 0, 0, false
	}
	return int64(start), int64(end), true
}

func (s *Server) openMediaInput(ctx context.Context, root *files.Root, asset store.VideoAsset) (files.File, string) {
	return s.openBoundMediaInput(ctx, root, asset, true)
}

func (s *Server) openBoundMediaInput(ctx context.Context, root *files.Root, asset store.VideoAsset, requireWatch bool) (files.File, string) {
	name, err := files.Path(asset.Path, false)
	if err != nil {
		return nil, files.Code(err)
	}
	parentPath := path.Dir(name)
	watched, watching := s.monitor.Directory(asset.RootID, asset.RootRevision, asset.ParentIdentity)
	readBound := s.readBoundVideo(asset)
	needWatch := requireWatch && !(s.monitor.OnDemand(asset.RootID) && readBound)
	if root.Revision != asset.ReadRevision || (watching && watched != parentPath) || (needWatch && !watching) {
		return nil, "source_changed"
	}
	if !watching && !readBound {
		current, err := s.currentVideoObject(root, asset, parentPath)
		if err != nil || !current.Directory || current.Identity != asset.ParentIdentity {
			return nil, "source_changed"
		}
	}
	parent, err := videoParent(root, parentPath)
	if err != nil {
		return nil, files.Code(err)
	}
	if parent.Identity != asset.ReadParentIdentity && !(readBound && !requireWatch && asset.State == "location_pending") {
		return nil, "source_changed"
	}
	if !readBound {
		local, err := s.currentVideoObject(root, asset, name)
		if err != nil || local.Directory || local.Identity != asset.Identity || local.Version != asset.Version {
			return nil, "source_changed"
		}
	}
	file, info, err := root.OpenRegular(name)
	if err != nil {
		return nil, files.Code(err)
	}
	if info.Identity != asset.ReadIdentity || info.Version != asset.ReadVersion || info.Size != asset.SizeBytes {
		file.Close()
		return nil, "source_changed"
	}
	actual, err := root.Stat(name)
	if err != nil {
		file.Close()
		return nil, files.Code(err)
	}
	if actual.Identity != info.Identity || actual.Version != info.Version {
		file.Close()
		return nil, "source_changed"
	}
	if ctx.Err() != nil {
		file.Close()
		return nil, files.Code(ctx.Err())
	}
	return file, ""
}

func (s *Server) readMediaCheckInput(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	auth, worker, ok := s.mediaWorkerAccess(w, r)
	if !ok {
		return
	}
	id, attempt, input := r.PathValue("id"), r.Header.Get("X-NFM-Media-Attempt"), r.PathValue("input")
	if !validVideoToken(id, 32) || len(r.Header.Values("X-NFM-Media-Attempt")) != 1 || !validVideoToken(attempt, 32) ||
		(input != "source" && input != "candidate") || r.URL.RawQuery != "" {
		fail(w, r, "invalid_request")
		return
	}
	ctx, cancel := files.Deadline(r.Context())
	defer cancel()
	check, code := s.verifyMediaLease(ctx, auth, worker, id, attempt)
	if code != "" {
		fail(w, r, code)
		return
	}
	asset := check.Inputs.Source
	if input == "candidate" {
		if check.Kind != store.MediaKindVerify {
			fail(w, r, "not_found")
			return
		}
		asset = check.Inputs.Candidate
	}
	first, last, etag, ok := mediaRangeRequest(w, r, asset.SizeBytes, asset.ReadVersion)
	if !ok {
		return
	}
	slot, ok := s.acquireMediaSlot(w, r)
	if !ok {
		return
	}
	defer slot()
	file, release, code := s.openLeasedMediaInput(ctx, check, asset)
	if code != "" {
		// 源片永久失配或缺失时主动终止租约并标记为 invalidated，防止队列死循环重试
		if input == "source" && (code == "source_changed" || code == "not_found") {
			_ = s.store.InvalidateMediaCheckSource(ctx, id, worker.PrincipalID, attempt, code, time.Now().UnixMilli())
		}
		fail(w, r, code)
		return
	}
	defer release()
	defer file.Close()
	if worker.NodeProtocol == "managed" {
		if err := s.store.BeginMediaRead(ctx, attempt); err != nil {
			fail(w, r, "storage_failure")
			return
		}
	}
	lease, code := s.verifyMediaLease(ctx, auth, worker, id, attempt)
	if code != "" {
		fail(w, r, code)
		return
	}
	serveMediaFile(s.pacedOutput(r.Context(), w), r, file, first, last, asset.SizeBytes, etag, s.mediaStreamAuthorization(ctx, auth, worker, lease))
}

func (s *Server) openLeasedMediaInput(ctx context.Context, check store.MediaCheck, asset store.VideoAsset) (files.File, func(), string) {
	if check.Inputs.Assessment != nil {
		file, code := s.openAssessmentSource(ctx, check)
		return file, func() {}, code
	}
	owner, ok := s.mediaOwner(check)
	if !ok {
		return nil, nil, "media_check_owner_unavailable"
	}
	root, release, err := s.openRoot(ctx, owner, check.RootID)
	if err != nil {
		return nil, nil, files.Code(err)
	}
	file, code := s.openMediaInput(ctx, root, asset)
	if code != "" {
		release()
		return nil, nil, code
	}
	return file, release, ""
}

func mediaRangeRequest(w http.ResponseWriter, r *http.Request, size int64, version string) (int64, int64, string, bool) {
	etag := "\"" + version + "\""
	if len(r.Header.Values("If-Match")) != 1 || r.Header.Get("If-Match") != etag {
		fail(w, r, "precondition_failed")
		return 0, 0, "", false
	}
	first, last, valid := parseMediaRange(r.Header.Get("Range"), size)
	if len(r.Header.Values("Range")) != 1 || !valid {
		w.Header().Set("Content-Range", fmt.Sprintf("bytes */%d", size))
		fail(w, r, "media_check_invalid_range")
		return 0, 0, "", false
	}
	return first, last, etag, true
}

func (s *Server) acquireMediaSlot(w http.ResponseWriter, r *http.Request) (func(), bool) {
	s.fleet.mu.Lock()
	defer s.fleet.mu.Unlock()
	if len(s.mediaReaders) >= s.mediaLimit() {
		w.Header().Set("Retry-After", "1")
		fail(w, r, "queue_full")
		return nil, false
	}
	select {
	case s.mediaReaders <- struct{}{}:
		return func() { <-s.mediaReaders }, true
	default:
		w.Header().Set("Retry-After", "1")
		fail(w, r, "queue_full")
		return nil, false
	}
}

func serveMediaFile(w http.ResponseWriter, r *http.Request, file files.File, first, last, size int64, etag string, authorized func() bool) {
	position, err := file.Seek(first, io.SeekStart)
	if err != nil {
		fail(w, r, files.Code(err))
		return
	}
	if position != first {
		fail(w, r, "source_changed")
		return
	}
	count := last - first + 1
	w.Header().Set("ETag", etag)
	w.Header().Set("Accept-Ranges", "bytes")
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Length", strconv.FormatInt(count, 10))
	w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", first, last, size))
	w.WriteHeader(http.StatusPartialContent)
	_, _ = io.CopyN(w, authorizedFile{file, authorized}, count)
}

func (s *Server) mediaStreamAuthorization(ctx context.Context, auth requestAuth, worker config.MediaVerificationWorker, lease store.MediaCheck) func() bool {
	var nextCheck time.Time
	return func() bool {
		now := time.Now()
		if ctx.Err() != nil {
			return false
		}
		if now.Before(nextCheck) && now.UnixMilli() < lease.LeaseExpiresMS {
			return true
		}
		current, code := s.verifyMediaLease(ctx, auth, worker, lease.ID, lease.AttemptID)
		if code != "" {
			return false
		}
		lease, nextCheck = current, now.Add(time.Second)
		return true
	}
}
