package server

import (
	"bytes"
	"encoding/json"
	"errors"
	"image/jpeg"
	"io"
	"net/http"
	"os"
	"path"
	"strings"
	"sync"
	"time"

	"github.com/a01lu01/nas-file-manager-server/internal/config"
	"github.com/a01lu01/nas-file-manager-server/internal/files"
	"github.com/a01lu01/nas-file-manager-server/internal/store"
)

const heifOutputLimit = 16 << 20

func (s *Server) queueHEIFExport(w http.ResponseWriter, r *http.Request) {
	auth, ok := s.authenticate(w, r)
	if !ok {
		return
	}
	var input struct {
		Targets []string `json:"target_nodes,omitempty"`
		Root    string   `json:"root_id"`
		Path    string   `json:"path"`
		Version string   `json:"version"`
	}
	if !decode(w, r, &input) {
		return
	}
	if !s.settingsAllowed(auth) || !s.mediaOperation(input.Root, input.Path, "heif") || !s.mediaFileWriteAllowed(auth.principal, input.Root) {
		fail(w, r, "permission_denied")
		return
	}
	if !s.validDispatch(input.Root, input.Targets, "heif", store.MediaEncodingProfile{}) {
		failField(w, r, "invalid_request", "target_nodes", "ineligible")
		return
	}
	name, err := files.Path(input.Path, false)
	ext := strings.ToLower(path.Ext(name))
	key := r.Header.Get("Idempotency-Key")
	if err != nil || (ext != ".heic" && ext != ".heif") || !sharePathAllowed(name) ||
		!validVideoToken(input.Version, 64) || len(key) < 8 || len(key) > 128 || strings.ContainsAny(key, "\x00\r\n") {
		fail(w, r, "invalid_request")
		return
	}
	ctx, stop := files.Deadline(r.Context())
	defer stop()
	root, release, err := s.openRoot(ctx, auth.principal, input.Root)
	if err != nil {
		fail(w, r, files.Code(err))
		return
	}
	defer release()
	file, info, err := root.OpenRegular(name)
	if err != nil {
		fail(w, r, files.Code(err))
		return
	}
	defer file.Close()
	if info.Version != input.Version {
		fail(w, r, "precondition_failed")
		return
	}
	if info.Size < 1 || info.Size > galleryImageInputLimit {
		fail(w, r, "too_large")
		return
	}
	id := config.KeyHash(strings.Join([]string{auth.principal.ID, input.Root, root.Revision, name, info.Version, store.HEIFExport, key}, "\x00"))
	d, err := s.store.QueueGalleryDerivative(ctx, store.GalleryDerivative{
		TargetBindings: input.Targets, ID: id, Owner: auth.principal.ID, RootID: input.Root, Path: name, ReadRevision: root.Revision,
		Identity: info.Identity, Version: info.Version, Variant: store.HEIFExport, Size: info.Size,
	}, time.Now().UnixMilli())
	if err != nil {
		videoStoreFailure(w, r, err)
		return
	}
	if d.State == "queued" {
		s.imageTaskNotice.signal()
	}
	send(w, http.StatusAccepted, map[string]string{"id": d.ID, "state": d.State})
}

func (s *Server) completeHEIFExport(w http.ResponseWriter, r *http.Request, d store.GalleryDerivative) {
	defer r.Body.Close()
	if r.ContentLength < 1 || r.ContentLength > heifOutputLimit {
		fail(w, r, "too_large")
		return
	}
	output, err := io.ReadAll(http.MaxBytesReader(w, r.Body, heifOutputLimit))
	image, formatErr := jpeg.DecodeConfig(bytes.NewReader(output))
	if err != nil || formatErr != nil || int64(len(output)) != r.ContentLength || image.Width < 1 || image.Height < 1 ||
		int64(image.Width)*int64(image.Height) > 64_000_000 {
		fail(w, r, "invalid_request")
		return
	}
	user, ok := s.owner(d.Owner)
	if !ok || !s.imageScope(d) || !s.mediaFileWriteAllowed(user, d.RootID) {
		fail(w, r, "permission_denied")
		return
	}
	file, _, release, err := s.galleryDerivativeSource(r.Context(), d)
	if err != nil {
		fail(w, r, files.Code(err))
		return
	}
	file.Close()
	release()
	name := mediaJPEGOrMP4Name(d.Path, "", ".jpg")
	if _, err := files.Path(name, false); err != nil {
		fail(w, r, "invalid_path")
		return
	}
	args, _ := json.Marshal(jobRequest{RootID: d.RootID, Source: d.Path, SourceVersion: d.Version,
		TargetParent: path.Dir(d.Path), TargetName: name, MediaID: d.ID})
	_, err = s.store.FinishHEIFExport(r.Context(), d, output, store.Job{Owner: d.Owner, Kind: "heif_export",
		RootRevision: d.ReadRevision, Request: args}, s.config.MaxQueuedJobs)
	if err != nil {
		videoStoreFailure(w, r, err)
		return
	}
	s.wakeJobs()
	w.WriteHeader(http.StatusNoContent)
}

type imageTaskNotice struct {
	mu      sync.Mutex
	changed chan struct{}
	waiting map[string]bool
}

func (n *imageTaskNotice) generation() <-chan struct{} {
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.changed == nil {
		n.changed = make(chan struct{})
	}
	return n.changed
}

func (n *imageTaskNotice) signal() {
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.changed != nil {
		close(n.changed)
		n.changed = nil
	}
}

func (n *imageTaskNotice) isWaiting(worker string) bool {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.waiting[worker]
}

func (n *imageTaskNotice) waitSlot(worker string) (func(), bool) {
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.waiting == nil {
		n.waiting = make(map[string]bool)
	}
	if n.waiting[worker] {
		return nil, false
	}
	n.waiting[worker] = true
	return func() {
		n.mu.Lock()
		delete(n.waiting, worker)
		n.mu.Unlock()
	}, true
}

func (s *Server) claimImageTask(r *http.Request, auth requestAuth, worker config.MediaVerificationWorker, now time.Time, maxInput int64, kinds requestedKinds) (store.GalleryDerivative, error) {
	claim := func(at time.Time) (store.GalleryDerivative, error) {
		s.fleet.intake.RLock()
		defer s.fleet.intake.RUnlock()
		current, ok := s.mediaWorker(auth)
		if !ok {
			return store.GalleryDerivative{}, os.ErrPermission
		}
		worker = current
		grant, ready := s.admission(worker, at)
		if !ready {
			return store.GalleryDerivative{}, store.ErrNotFound
		}
		heif := r.URL.Query().Get("heif") == "1" && kinds.allows(grant, "heif") && (!nodeProtocol(worker) || grant.snapshot.Report.HEIF)
		budget := maxInput
		if nodeProtocol(worker) {
			if budget <= 0 {
				return store.GalleryDerivative{}, store.ErrNotFound
			}
			budget = min(budget, *grant.snapshot.Report.Budget)
		}
		if !heif && !kinds.allows(grant, "preview") {
			return store.GalleryDerivative{}, store.ErrNotFound
		}
		var owners []string
		if s.nas != nil {
			owners = s.nas.Owners()
		}
		imageRoots := worker.RootIDs
		return s.store.ClaimTargetImage(r.Context(), worker.PrincipalID, grant.policy.ID, imageRoots, at.UnixMilli(), at.Add(2*time.Minute).UnixMilli(), heif, budget, owners, !kinds.allows(grant, "preview"), s.imageScope)
	}
	wait, err := time.ParseDuration(r.URL.Query().Get("wait") + "s")
	if err != nil || wait <= 0 {
		return claim(now)
	}
	release, ok := s.imageTaskNotice.waitSlot(worker.PrincipalID)
	if !ok {
		return store.GalleryDerivative{}, store.ErrNotFound
	}
	defer release()
	timer := time.NewTimer(min(wait, 10*time.Second))
	defer timer.Stop()
	for {
		signal := s.imageTaskNotice.generation()
		task, err := claim(now)
		if !errors.Is(err, store.ErrNotFound) {
			return task, err
		}
		select {
		case <-r.Context().Done():
			return task, r.Context().Err()
		case <-timer.C:
			return task, err
		case <-signal:
			now = time.Now()
		}
	}
}
