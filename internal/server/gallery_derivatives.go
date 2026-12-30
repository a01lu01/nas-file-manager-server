package server

import (
	"bytes"
	"context"
	"errors"
	"image/jpeg"
	"io"
	"net/http"
	"os"
	"path"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/a01lu01/nas-file-manager-server/internal/config"
	"github.com/a01lu01/nas-file-manager-server/internal/files"
	"github.com/a01lu01/nas-file-manager-server/internal/store"
)

const galleryImageInputLimit = 24 << 20
const galleryImageOutputLimit = 2 << 20
const galleryFirstImageWait = 600 * time.Millisecond
const galleryFirstImageWaiters = 8

type galleryImageResults struct {
	mu      sync.Mutex
	pending map[string]chan struct{}
}

func (n *galleryImageResults) subscribe(id string) (<-chan struct{}, func()) {
	n.mu.Lock()
	defer n.mu.Unlock()
	if len(n.pending) >= galleryFirstImageWaiters || n.pending[id] != nil {
		return nil, func() {}
	}
	if n.pending == nil {
		n.pending = make(map[string]chan struct{})
	}
	ready := make(chan struct{})
	n.pending[id] = ready
	return ready, func() {
		n.mu.Lock()
		defer n.mu.Unlock()
		if n.pending[id] == ready {
			delete(n.pending, id)
		}
	}
}

func (n *galleryImageResults) finish(id string) {
	n.mu.Lock()
	defer n.mu.Unlock()
	if ready := n.pending[id]; ready != nil {
		close(ready)
		delete(n.pending, id)
	}
}

func (s *Server) galleryWorkerWaiting(rootID string) bool {
	for _, entry := range s.config.MediaVerification.Workers {
		if !s.imageTaskNotice.isWaiting(entry.PrincipalID) {
			continue
		}
		worker, ok := s.configuredWorker(entry.PrincipalID)
		if !ok || !slices.Contains(worker.RootIDs, rootID) {
			continue
		}
		grant, ready := s.admission(worker, time.Now())
		if ready && grant.allow("preview") {
			return true
		}
	}
	return false
}

func derivativeDimension(variant string) int {
	switch variant {
	case "cover":
		return 512
	case "reading":
		return 1600
	case "compatible":
		return 1920
	}
	return 0
}

func (s *Server) galleryDerivedImage(w http.ResponseWriter, r *http.Request) {
	auth, ok := s.authenticate(w, r)
	if !ok {
		return
	}
	variant := r.URL.Query().Get("variant")
	if derivativeDimension(variant) == 0 {
		fail(w, r, "invalid_request")
		return
	}
	id := r.PathValue("album")
	galleries := s.indexedGalleries(auth, r.PathValue("id"))
	if len(galleries) != 1 || !validVideoToken(id, 32) {
		fail(w, r, "not_found")
		return
	}
	g := galleries[0]
	if s.config.MediaVerification == nil || !slices.ContainsFunc(s.config.MediaVerification.Workers,
		func(worker config.MediaVerificationWorker) bool { return slices.Contains(worker.RootIDs, g.RootID) }) {
		fail(w, r, "capability_unavailable")
		return
	}
	ctx, cancel := files.Deadline(r.Context())
	defer cancel()
	album, err := s.store.GalleryAlbum(ctx, auth.principal.ID, g.Scope, id)
	if err != nil {
		fail(w, r, "not_found")
		return
	}
	name := r.URL.Query().Get("name")
	if variant == "cover" {
		name = album.Cover
	}
	if name == "" || path.Base(name) != name || !galleryImage(name) || !sharePathAllowed(name) {
		fail(w, r, "invalid_path")
		return
	}
	full := path.Join(g.Directory, album.Directory, name)
	root, release, err := s.openRoot(ctx, auth.principal, g.RootID)
	if err != nil {
		fail(w, r, files.Code(err))
		return
	}
	file, info, err := root.OpenRegular(full)
	if err != nil {
		release()
		fail(w, r, files.Code(err))
		return
	}
	closeInput := func() {
		if file != nil {
			file.Close()
			release()
			file = nil
		}
	}
	defer closeInput()
	if info.Size < 1 || info.Size > galleryImageInputLimit {
		fail(w, r, "too_large")
		return
	}
	if expected := r.URL.Query().Get("version"); expected != "" && expected != info.Version {
		fail(w, r, "precondition_failed")
		return
	}
	key := config.KeyHash(strings.Join([]string{auth.principal.ID, g.RootID, root.Revision, info.Identity, info.Version, variant}, "\x00"))
	d, err := s.store.QueueGalleryDerivative(ctx, store.GalleryDerivative{ID: key, Owner: auth.principal.ID, RootID: g.RootID,
		Path: full, ReadRevision: root.Revision, Identity: info.Identity, Version: info.Version, Variant: variant, Size: info.Size}, time.Now().UnixMilli())
	if err != nil {
		videoStoreFailure(w, r, err)
		return
	}
	if d.State == "queued" {
		var finished <-chan struct{}
		if s.galleryWorkerWaiting(g.RootID) {
			var unsubscribe func()
			finished, unsubscribe = s.galleryImageResults.subscribe(key)
			defer unsubscribe()
		}
		s.imageTaskNotice.signal()
		if finished != nil {
			// Do not hold a NAS read session while the worker is converting.
			closeInput()
			d, err = s.store.GetGalleryDerivative(ctx, key, auth.principal.ID)
			if err == nil && (d.State == "queued" || d.State == "leased") {
				timer := time.NewTimer(galleryFirstImageWait)
				defer timer.Stop()
				select {
				case <-ctx.Done():
					return
				case <-timer.C:
				case <-finished:
				}
				d, err = s.store.GetGalleryDerivative(ctx, key, auth.principal.ID)
			}
			if err != nil {
				videoStoreFailure(w, r, err)
				return
			}
		}
	}
	if d.State == "ready" {
		if file == nil {
			file, info, release, err = s.galleryDerivativeSource(ctx, d)
			if err != nil {
				fail(w, r, files.Code(err))
				return
			}
		}
		data, err := s.store.GalleryDerivativeBytes(ctx, key)
		if err == nil && s.active(auth, g.RootID, "read") && files.Changed(info, file) == nil {
			w.Header().Set("Content-Type", "image/jpeg")
			w.Header().Set("Cache-Control", "private, no-cache")
			w.Header().Set("ETag", "\""+key+"\"")
			w.Header().Set("X-NFM-Image-Width", strconv.Itoa(d.Width))
			w.Header().Set("X-NFM-Image-Height", strconv.Itoa(d.Height))
			w.Header().Set("X-NFM-Image-Orientation", "upright")
			http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(data))
			return
		}
		fail(w, r, "source_changed")
		return
	}
	if d.State == "failed" || d.State == "attempts_exhausted" {
		fail(w, r, "unsupported_file_type")
		return
	}
	w.Header().Set("Retry-After", "8")
	send(w, http.StatusAccepted, map[string]string{"state": d.State, "version": d.Version})
}

func (s *Server) claimGalleryImage(w http.ResponseWriter, r *http.Request) {
	auth, worker, ok := s.mediaWorkerAccess(w, r)
	if !ok {
		return
	}
	now := time.Now()
	maxInput, valid := workerBudget(r)
	if !valid {
		fail(w, r, "invalid_request")
		return
	}
	kinds, ok := readWorkerKinds(w, r)
	if !ok {
		return
	}
	d, err := s.claimImageTask(r, auth, worker, now, maxInput, kinds)
	if errors.Is(err, os.ErrPermission) {
		fail(w, r, "permission_denied")
		return
	}
	if errors.Is(err, context.Canceled) {
		return
	}
	if errors.Is(err, store.ErrNotFound) {
		w.Header().Set("Retry-After", "30")
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if err != nil {
		fail(w, r, "storage_failure")
		return
	}
	view := map[string]any{"id": d.ID, "attempt_id": d.Attempt, "expires_ms": d.ExpiresMS,
		"bytes": d.Size, "extension": strings.ToLower(path.Ext(d.Path)), "dimension": derivativeDimension(d.Variant)}
	if d.TaskNumber != "" {
		view["task_number"] = d.TaskNumber
	}
	if d.Variant == store.HEIFExport {
		view["variant"] = d.Variant
	}
	send(w, http.StatusOK, view)
}

func (s *Server) galleryImageLease(w http.ResponseWriter, r *http.Request) (store.GalleryDerivative, bool) {
	_, worker, ok := s.mediaWorkerAccess(w, r)
	if !ok {
		return store.GalleryDerivative{}, false
	}
	id, attempt := r.PathValue("id"), r.Header.Get("X-NFM-Media-Attempt")
	d, err := s.store.GalleryDerivativeLease(r.Context(), id, worker.PrincipalID, attempt, time.Now().UnixMilli())
	if err != nil || !validVideoToken(id, 64) || !validVideoToken(attempt, 32) || !s.imageScope(d) || !slices.Contains(worker.RootIDs, d.RootID) {
		fail(w, r, "media_check_lease_lost")
		return d, false
	}
	return d, true
}

func (s *Server) galleryDerivativeSource(ctx context.Context, d store.GalleryDerivative) (files.File, files.Info, func(), error) {
	owner, ok := s.owner(d.Owner)
	if !ok || !permitted(owner, d.RootID, "read") || !permitted(owner, d.RootID, "list") {
		return nil, files.Info{}, nil, files.ErrChanged
	}
	root, release, err := s.openRoot(ctx, owner, d.RootID)
	if err != nil {
		return nil, files.Info{}, nil, err
	}
	file, info, err := root.OpenRegular(d.Path)
	if err != nil {
		release()
		return nil, files.Info{}, nil, err
	}
	if root.Revision != d.ReadRevision || info.Identity != d.Identity || info.Size != d.Size || info.Version != d.Version {
		file.Close()
		release()
		return nil, files.Info{}, nil, files.ErrChanged
	}
	return file, info, release, nil
}

func (s *Server) readGalleryImageSource(w http.ResponseWriter, r *http.Request) {
	d, ok := s.galleryImageLease(w, r)
	if !ok {
		return
	}
	slot, ok := s.acquireMediaSlot(w, r)
	if !ok {
		return
	}
	defer slot()
	ctx, cancel := context.WithDeadline(r.Context(), time.UnixMilli(d.ExpiresMS))
	defer cancel()
	file, info, release, err := s.galleryDerivativeSource(ctx, d)
	if err != nil {
		fail(w, r, files.Code(err))
		return
	}
	defer release()
	defer file.Close()
	w.Header().Set("Cache-Control", "no-store")
	serveSharedBytes(w, r, ctx, file, "application/octet-stream", info.Version, info.Version, info.Size, d.ExpiresMS, func() bool {
		_, err := s.store.GalleryDerivativeLease(ctx, d.ID, d.Worker, d.Attempt, time.Now().UnixMilli())
		owner, active := s.owner(d.Owner)
		return err == nil && active && permitted(owner, d.RootID, "read")
	})
}

func (s *Server) writeGalleryImageResult(w http.ResponseWriter, r *http.Request) {
	d, ok := s.galleryImageLease(w, r)
	if !ok {
		return
	}
	if r.Method == http.MethodPut {
		slot, ok := s.acquireMediaSlot(w, r)
		if !ok {
			return
		}
		defer slot()
	}
	if d.Variant == store.HEIFExport && r.Method == http.MethodPut {
		s.completeHEIFExport(w, r, d)
		return
	}
	var picture []byte
	var width, height int
	state := "failed"
	if r.Method == http.MethodPut {
		defer r.Body.Close()
		if r.ContentLength <= 0 || r.ContentLength > galleryImageOutputLimit {
			fail(w, r, "too_large")
			return
		}
		var err error
		picture, err = io.ReadAll(http.MaxBytesReader(w, r.Body, galleryImageOutputLimit))
		info, parseErr := jpeg.DecodeConfig(bytes.NewReader(picture))
		dimension := derivativeDimension(d.Variant)
		if err != nil || parseErr != nil || int64(len(picture)) != r.ContentLength ||
			info.Width < 1 || info.Height < 1 || max(info.Width, info.Height) > dimension {
			fail(w, r, "invalid_request")
			return
		}
		file, _, release, err := s.galleryDerivativeSource(r.Context(), d)
		if err != nil {
			fail(w, r, files.Code(err))
			return
		}
		file.Close()
		release()
		width, height, state = info.Width, info.Height, "ready"
	}
	err := s.store.FinishGalleryDerivative(r.Context(), d, state, width, height, picture, time.Now().UnixMilli())
	if err != nil {
		videoStoreFailure(w, r, err)
		return
	}
	s.galleryImageResults.finish(d.ID)
	w.WriteHeader(http.StatusNoContent)
}
