package server

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path"
	"strings"
	"time"

	"github.com/a01lu01/nas-file-manager-server/internal/config"
	"github.com/a01lu01/nas-file-manager-server/internal/files"
	"github.com/a01lu01/nas-file-manager-server/internal/store"
)

type jobRequest struct {
	CleanupEpoch       string         `json:"cleanup_epoch,omitempty"`
	RootID             string         `json:"root_id"`
	Source             string         `json:"source_path"`
	SourceVersion      string         `json:"source_version"`
	TargetParent       string         `json:"target_parent,omitempty"`
	TargetName         string         `json:"target_name,omitempty"`
	ACL                *aclJobRequest `json:"acl,omitempty"`
	MediaID            string         `json:"media_id,omitempty"`
	MediaVersion       string         `json:"media_version,omitempty"`
	MediaWatchRevision string         `json:"media_watch_revision,omitempty"`
	AutoSaveSource     bool           `json:"auto_save_source,omitempty"`
	MediaPlacement     string         `json:"media_placement,omitempty"`
	VideoID            string         `json:"video_id,omitempty"`
	RetainHours        int            `json:"retain_hours,omitempty"`
	NotBeforeMS        int64          `json:"not_before_ms,omitempty"`
}

var errRootMappingChanged = errors.New("root_mapping_changed")

type jobResult struct {
	MappingNeedsReview bool   `json:"mapping_needs_review,omitempty"`
	Phase              string `json:"phase"`
	TargetPath         string `json:"target_path,omitempty"`
	TargetIdentity     string `json:"target_identity,omitempty"`
	TargetVersion      string `json:"target_version,omitempty"`
	TargetModifiedMS   int64  `json:"target_modified_ms,omitempty"`
	StagedPath         string `json:"staged_path,omitempty"`
	SourceIdentity     string `json:"source_identity,omitempty"`
	RemainingRestored  bool   `json:"remaining_restored,omitempty"`
	Integrity          string `json:"integrity,omitempty"`
	ActiveBytes        int64  `json:"active_bytes"`
	ActiveSize         int64  `json:"active_size"`
	TemporaryPath      string `json:"temporary_path,omitempty"`
	TemporaryIdentity  string `json:"temporary_identity,omitempty"`
}

func (s *Server) submitDeletion(w http.ResponseWriter, r *http.Request) { s.submitJob(w, r, "delete") }
func (s *Server) submitCopy(w http.ResponseWriter, r *http.Request)     { s.submitJob(w, r, "copy") }
func (s *Server) submitMove(w http.ResponseWriter, r *http.Request)     { s.submitJob(w, r, "move") }

func (s *Server) submitJob(w http.ResponseWriter, r *http.Request, kind string) {
	auth, ok := s.authenticate(w, r)
	if !ok {
		return
	}
	var request jobRequest
	if !decode(w, r, &request) {
		return
	}
	setCallRoot(r, request.RootID)
	setCallStage(r, "authorize")
	definition, exists := s.definition(request.RootID)
	if auth.principal.Kind == "worker" || !exists || definition.ReadOnly || !permitted(auth.principal, request.RootID, kind) || !permitted(auth.principal, request.RootID, "jobs") {
		perm := kind
		if exists && !definition.ReadOnly && permitted(auth.principal, request.RootID, kind) && !permitted(auth.principal, request.RootID, "jobs") {
			perm = "jobs"
		}
		cause, hint := s.classifyRootDeny(auth, request.RootID, perm)
		setCallPermissionDeny(r, cause, hint)
		fail(w, r, "permission_denied")
		return
	}
	if _, err := files.Path(request.Source, false); err != nil || s.invalidMountPath(request.RootID, request.Source) {
		fail(w, r, "invalid_path")
		return
	}
	version, err := hex.DecodeString(request.SourceVersion)
	if err != nil || len(version) != 32 {
		fail(w, r, "invalid_request")
		return
	}
	if kind == "move" && definition.Backend != "nas_smb" && !s.isApplicationMount(request.RootID) {
		fail(w, r, "capability_unavailable")
		return
	}
	if request.CleanupEpoch != "" || request.ACL != nil || request.MediaID != "" || request.MediaVersion != "" ||
		request.MediaWatchRevision != "" || request.AutoSaveSource || request.MediaPlacement != "" ||
		request.VideoID != "" || request.RetainHours != 0 || request.NotBeforeMS != 0 {
		fail(w, r, "invalid_request")
		return
	}
	if kind == "copy" || kind == "move" {
		parent, err := files.Path(request.TargetParent, true)
		if err != nil {
			fail(w, r, "invalid_path")
			return
		}
		request.TargetParent = parent
		if parent == request.Source || strings.HasPrefix(parent, request.Source+"/") {
			fail(w, r, "invalid_path")
			return
		}
		if request.TargetName == "" {
			request.TargetName = path.Base(request.Source)
		}
		if _, err := files.Path(request.TargetName, false); err != nil || strings.Contains(request.TargetName, "/") || s.invalidMountPath(request.RootID, path.Join(parent, request.TargetName)) {
			fail(w, r, "invalid_path")
			return
		}
		if kind == "move" && !validNativeMove(request) {
			fail(w, r, "invalid_path")
			return
		}
	} else if request.TargetParent != "" || request.TargetName != "" {
		fail(w, r, "invalid_request")
		return
	}
	key := r.Header.Get("Idempotency-Key")
	if len(key) < 8 || len(key) > 128 || strings.ContainsAny(key, "\r\n\x00") {
		fail(w, r, "invalid_request")
		return
	}
	root, release, err := s.openRoot(r.Context(), auth.principal, request.RootID)
	if err != nil {
		fail(w, r, files.Code(err))
		return
	}
	defer release()
	body, _ := json.Marshal(request)
	fingerprint := sha256.Sum256([]byte(kind + root.Revision + string(body)))
	job, created, err := s.store.Submit(r.Context(), store.Job{Owner: auth.principal.ID, Kind: kind, Request: body, RootRevision: root.Revision}, key, hex.EncodeToString(fingerprint[:]), s.config.MaxQueuedJobs)
	if err != nil {
		code := "storage_failure"
		if errors.Is(err, store.ErrConflict) {
			code = "idempotency_conflict"
		}
		if errors.Is(err, store.ErrQueueFull) {
			code = "queue_full"
		}
		fail(w, r, code)
		return
	}
	status := http.StatusOK
	if created {
		status = http.StatusAccepted
		s.wakeJobs()
	}
	send(w, status, job)
}

func (s *Server) listJobs(w http.ResponseWriter, r *http.Request) {
	auth, ok := s.authenticate(w, r)
	if !ok {
		return
	}
	jobs, err := s.store.ListJobs(r.Context(), auth.principal.ID)
	if err != nil {
		fail(w, r, "storage_failure")
		return
	}
	send(w, http.StatusOK, map[string]any{"jobs": jobs})
}

func (s *Server) getJob(w http.ResponseWriter, r *http.Request) {
	auth, ok := s.authenticate(w, r)
	if !ok {
		return
	}
	job, err := s.store.GetJob(r.Context(), r.PathValue("id"), auth.principal.ID)
	if err != nil {
		fail(w, r, "job_record_unavailable")
		return
	}
	send(w, http.StatusOK, job)
}

func (s *Server) cancelJob(w http.ResponseWriter, r *http.Request) {
	auth, ok := s.authenticate(w, r)
	if !ok {
		return
	}
	job, err := s.store.Cancel(r.Context(), r.PathValue("id"), auth.principal.ID)
	if err != nil {
		fail(w, r, "job_record_unavailable")
		return
	}
	s.activeMutex.Lock()
	cancel := s.activeJobs[job.ID]
	s.activeMutex.Unlock()
	if cancel != nil {
		cancel()
	}
	s.wakeJobs()
	send(w, http.StatusOK, job)
}

func (s *Server) startJobs() {
	s.jobContext, s.stopJobs = context.WithCancel(context.Background())
	if len(s.config.Galleries) > 0 {
		s.galleryQueue.requests = make(chan galleryScan, 16)
		s.galleryQueue.status = make(map[galleryQueueKey]galleryQueueState)
		s.jobWorkers.Go(s.galleryScanLoop)
	}
	s.jobWake = make(chan struct{}, s.config.ConcurrentJobs)
	s.activeJobs = map[string]context.CancelFunc{}
	s.rootSlots = map[string]chan struct{}{}
	s.publicationSlots = map[string]chan struct{}{}
	for _, root := range s.config.Roots {
		s.rootSlots[root.ID] = make(chan struct{}, 1)
		s.publicationSlots[root.ID] = make(chan struct{}, 1)
	}
	for _, m := range s.applicationMounts {
		if m.available {
			s.rootSlots[m.id] = s.rootSlots[m.source]
			s.publicationSlots[m.id] = s.publicationSlots[m.source]
		}
	}
	for range s.config.ConcurrentJobs {
		s.jobWorkers.Go(s.jobLoop)
	}
}

func (s *Server) wakeJobs() {
	select {
	case s.jobWake <- struct{}{}:
	default:
	}
}

func (s *Server) jobLoop() {
	timer := time.NewTicker(2 * time.Second)
	defer timer.Stop()
	for {
		if s.jobContext.Err() != nil {
			return
		}
		job, err := s.claimJob()
		if err == nil {
			s.executeJob(job)
			continue
		}
		select {
		case <-s.jobContext.Done():
			return
		case <-s.jobWake:
		case <-timer.C:
		}
	}
}

type execution struct {
	server   *Server
	ctx      context.Context
	job      store.Job
	request  jobRequest
	root     *files.Root
	result   jobResult
	lastPoll time.Time
	lastSave time.Time
}

func (s *Server) executeJob(job store.Job) {
	ctx, cancel := context.WithCancel(s.jobContext)
	defer cancel()
	s.activeMutex.Lock()
	s.activeJobs[job.ID] = cancel
	s.activeMutex.Unlock()
	defer func() { s.activeMutex.Lock(); delete(s.activeJobs, job.ID); s.activeMutex.Unlock() }()
	x := &execution{server: s, ctx: ctx, job: job}
	defer func() {
		if recover() != nil {
			x.job.State = "needs_verification"
			x.job.ErrorCode = "internal_error"
			x.save(true)
		}
	}()
	err := json.Unmarshal(job.Request, &x.request)
	if _, ok := s.definition(x.request.RootID); err != nil || !ok {
		x.finish(errRootMappingChanged)
		return
	}
	slot := s.rootSlots[x.request.RootID]
	select {
	case slot <- struct{}{}:
		defer func() { <-slot }()
	case <-ctx.Done():
		x.finish(ctx.Err())
		return
	}
	if job.Kind == "media_cleanup" {
		unlock, err := s.publicationSlot(ctx, x.request.RootID)
		if err != nil {
			x.finish(err)
			return
		}
		defer unlock()
	}
	if x.usesAutomaticPlacementRoot() {
		x.root = s.automaticPlacementRoot(x.request.RootID)
		if x.root == nil {
			x.finish(os.ErrPermission)
			return
		}
	} else {
		principal, ok := s.owner(job.Owner)
		if !ok {
			x.finish(os.ErrPermission)
			return
		}
		var release func()
		x.root, release, err = s.openRoot(ctx, principal, x.request.RootID)
		if err != nil {
			x.finish(err)
			return
		}
		defer release()
	}
	if x.root.Revision != job.RootRevision {
		x.finish(errRootMappingChanged)
		return
	}
	if err = x.check(); err == nil {
		active, checkErr := s.activeLocationUpload(ctx, x.request.RootID, x.request.Source)
		if checkErr != nil {
			err = checkErr
		} else if active {
			err = files.ErrBusy
		}
	}
	if err == nil {
		switch job.Kind {
		case "delete":
			err = x.delete()
		case "copy":
			err = x.copy()
		case "move":
			err = x.move()
		case "acl":
			err = x.applyNASACL()
		case "heif_export":
			err = x.exportHEIF()
		case "media_place":
			err = x.placeVerifiedEncoding()
		case "media_cleanup":
			err = x.cleanupMediaSource()
		default:
			err = files.ErrUnsupported
		}
	}
	if errors.Is(err, errMediaCleanupWaiting) {
		if err := s.store.PostponeMediaCleanup(ctx, job.ID, time.Now().Add(time.Minute).UnixMilli()); err == nil {
			return
		}
	}
	x.finish(err)
}

func (x *execution) check() error {
	if err := x.ctx.Err(); err != nil {
		return err
	}
	if !x.usesAutomaticPlacementRoot() && !x.ownerAllowed() {
		return os.ErrPermission
	}
	if time.Since(x.lastPoll) >= time.Second {
		cancelled, err := x.server.store.IsCancelled(x.ctx, x.job.ID)
		if err != nil {
			return err
		}
		x.lastPoll = time.Now()
		if cancelled {
			return context.Canceled
		}
	}
	return nil
}

func (x *execution) ownerAllowed() bool {
	principal, ok := x.server.owner(x.job.Owner)
	if !ok || principal.Kind == "worker" {
		return false
	}
	allowed := !x.root.Config.ReadOnly && permitted(principal, x.request.RootID, "jobs") && permitted(principal, x.request.RootID, x.job.Kind)
	switch x.job.Kind {
	case "acl":
		allowed = x.request.ACL != nil && x.server.aclAllowed(principal, x.request.ACL.Actor, x.request.RootID)
	case "heif_export":
		allowed = x.server.mediaOperation(x.request.RootID, x.request.Source, "heif") && x.server.mediaFileWriteAllowed(principal, x.request.RootID)
	case "media_place":
		allowed = x.server.mediaFileWriteAllowed(principal, x.request.RootID) && permitted(principal, x.request.RootID, config.VideoManage)
	case "media_cleanup":
		allowed = x.server.mediaFileWriteAllowed(principal, x.request.RootID) && permitted(principal, x.request.RootID, "delete") && permitted(principal, x.request.RootID, config.VideoManage)
	}
	return allowed
}

func (x *execution) save(force bool) error {
	if !force && time.Since(x.lastSave) < time.Second {
		return nil
	}
	body, err := json.Marshal(x.result)
	if err != nil {
		return err
	}
	x.job.Result = body
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err = x.server.store.SaveJob(ctx, x.job); err != nil {
		return err
	}
	x.lastSave = time.Now()
	return nil
}

func (x *execution) finish(err error) {
	x.job.State = "succeeded"
	if err != nil {
		x.job.ErrorCode = files.Code(err)
		if errors.Is(err, errACLTargetLimit) {
			x.job.ErrorCode = "too_large"
		}
		x.job.State = "failed"
		if errors.Is(err, context.Canceled) {
			x.job.State = "stopped"
		}
		if x.job.ConfirmedItems > 0 {
			x.job.State = "partial"
		}
		if x.job.Kind == "copy" && x.result.TargetIdentity != "" {
			x.job.State = "partial"
		}
		if x.result.StagedPath != "" && !x.result.RemainingRestored {
			x.job.State = "needs_verification"
		}
		if x.result.Phase == "publish_pending" || x.result.Phase == "move_pending" || x.result.Phase == "acl_change_pending" {
			x.job.State = "needs_verification"
		}
		if errors.Is(err, errRootMappingChanged) {
			x.job.State = "needs_verification"
			x.job.ErrorCode = "root_mapping_changed"
		}
		if errors.Is(err, files.ErrOutcomeUncertain) {
			x.job.State = "needs_verification"
		}
		if x.result.Phase == "temporary_cleanup_pending" {
			x.job.State = "needs_verification"
		}
	}
	if err = x.save(true); err != nil {
		// Preserve the last durable running state. Startup recovery will require verification.
		return
	}
}

func (x *execution) delete() (err error) {
	if x.root.Remote {
		return x.deleteRemote()
	}
	before, err := x.root.Stat(x.request.Source)
	if err != nil {
		return err
	}
	if before.Version != x.request.SourceVersion {
		return files.ErrChanged
	}
	directory, err := x.root.PrepareInternal("jobs", x.job.ID)
	if err != nil {
		return err
	}
	staged := path.Join(directory, "source")
	x.result = jobResult{Phase: "quarantine_pending", StagedPath: staged, SourceIdentity: before.Identity}
	if err = x.save(true); err != nil {
		return err
	}
	if err = x.check(); err != nil {
		x.result.StagedPath = ""
		x.root.FS.Remove(directory)
		return err
	}
	if err = x.root.RenameExclusive(x.request.Source, staged); err != nil {
		x.result.StagedPath = ""
		x.root.FS.Remove(directory)
		return err
	}
	defer func() {
		if err != nil {
			// Restore only with an atomic no-replace rename. A reused source name is retained.
			if restoreErr := x.root.RenameExclusive(staged, x.request.Source); restoreErr == nil {
				x.result.RemainingRestored = true
				x.result.StagedPath = ""
				x.result.Phase = "remaining_restored"
			}
		}
		x.root.FS.Remove(directory)
	}()
	actual, err := x.root.Stat(staged)
	if err != nil {
		return err
	}
	if actual.Identity != before.Identity || actual.Version != before.Version {
		return files.ErrChanged
	}
	if err = x.root.SyncDirectory(path.Dir(x.request.Source)); err != nil {
		return err
	}
	if err = x.root.SyncDirectory(directory); err != nil {
		return err
	}
	x.result.Phase = "deleting"
	if err = x.save(true); err != nil {
		return err
	}
	if err = x.deleteTree(staged, 0, before); err != nil {
		return err
	}
	if err = x.root.SyncDirectory(directory); err != nil {
		return err
	}
	x.result.StagedPath = ""
	x.result.Phase = "deleted"
	return nil
}

func (x *execution) deleteTree(name string, depth int, expected files.Info) error {
	if strings.HasPrefix(path.Base(name), files.UploadPrefix) {
		return files.ErrBusy
	}
	if depth > 128 {
		return files.ErrUnsupported
	}
	if err := x.check(); err != nil {
		return err
	}
	info, err := x.root.FS.Lstat(name)
	if err != nil {
		return err
	}
	// Never adopt a replacement as the expected deletion target. A child
	// directory's reported size can differ between SMB enumeration and stat.
	actual := files.Describe(info)
	if expected.Identity == "" || actual.Identity != expected.Identity || actual.Directory != expected.Directory ||
		(depth == 0 || !actual.Directory) && actual.Version != expected.Version {
		return files.ErrChanged
	}
	if info.Mode()&os.ModeSymlink == 0 {
		if err := x.root.Check(name); err != nil {
			return err
		}
		if !info.IsDir() && !info.Mode().IsRegular() {
			return files.ErrUnsupported
		}
	}
	if info.IsDir() {
		dir, err := x.root.FS.Open(name)
		if err != nil {
			return err
		}
		defer dir.Close()
		opened, err := dir.Stat()
		if err != nil {
			return err
		}
		if files.Describe(opened).Version != actual.Version {
			return files.ErrChanged
		}
		for {
			entries, readErr := dir.ReadDir(128)
			for _, entry := range entries {
				listed, err := entry.Info()
				if err != nil {
					return err
				}
				if err := x.deleteTree(path.Join(name, entry.Name()), depth+1, files.Describe(listed)); err != nil {
					return err
				}
			}
			if readErr != nil {
				if errors.Is(readErr, io.EOF) {
					break
				}
				return readErr
			}
		}
	}
	if err := x.check(); err != nil {
		return err
	}
	if err := x.root.RemoveExpected(name, info); err != nil {
		return err
	}
	x.job.ConfirmedItems++
	if info.Mode().IsRegular() {
		x.job.ConfirmedBytes += info.Size()
	}
	return x.save(false)
}

func numberedName(name string, n int, directory bool) string {
	if n == 0 {
		return name
	}
	stem, extension := name, ""
	if !directory {
		extension = path.Ext(name)
		if extension == name {
			extension = ""
		}
		stem = strings.TrimSuffix(name, extension)
	}
	return fmt.Sprintf("%s (%d)%s", stem, n, extension)
}

func (x *execution) copy() error {
	before, err := x.root.Stat(x.request.Source)
	if err != nil {
		return err
	}
	if before.Version != x.request.SourceVersion {
		return files.ErrChanged
	}
	excluded := ""
	if before.Directory {
		if before.Identity == "" {
			return files.ErrChanged
		}
		excluded = before.Identity
	}
	parent, err := x.root.StatOutside(x.request.TargetParent, excluded)
	if err != nil {
		return err
	}
	if !parent.Directory {
		return files.ErrUnsupported
	}
	directory := "."
	if !x.root.Remote {
		directory, err = x.root.PrepareInternal("jobs", x.job.ID)
		if err != nil {
			return err
		}
		defer x.root.FS.Remove(directory)
	}
	x.result = jobResult{Phase: "copying", SourceIdentity: before.Identity, Integrity: "stream_length_source_version_and_fsync"}
	if x.root.Remote {
		x.result.Integrity = "stream_length_source_version_and_smb_flush"
	}
	if before.Directory {
		for n := 0; n < 10000; n++ {
			if err := x.check(); err != nil {
				return err
			}
			target := path.Join(x.request.TargetParent, numberedName(x.request.TargetName, n, true))
			x.result.TargetPath = target
			x.result.Phase = "target_claim_pending"
			if err := x.save(true); err != nil {
				return err
			}
			err = x.root.FS.Mkdir(target, 0755)
			if errors.Is(err, os.ErrExist) {
				continue
			}
			if err != nil {
				return err
			}
			info, err := x.root.Stat(target)
			if err != nil {
				return err
			}
			x.result.TargetIdentity = info.Identity
			x.result.Phase = "copying"
			if err := x.save(true); err != nil {
				return err
			}
			if err := x.copyDirectory(x.request.Source, target, directory, 0, before); err != nil {
				return err
			}
			if err := x.root.SyncDirectory(x.request.TargetParent); err != nil {
				return err
			}
			x.result.Phase = "copied"
			return nil
		}
		return os.ErrExist
	}
	temporary := x.root.TemporaryCopyPath(x.request.TargetParent, directory, "content-"+x.job.ID)
	if err := x.copyFile(x.request.Source, temporary, before.Version); err != nil {
		return err
	}
	defer x.cleanupTemporary(temporary)
	for n := 0; n < 10000; n++ {
		if err := x.check(); err != nil {
			return err
		}
		target := path.Join(x.request.TargetParent, numberedName(x.request.TargetName, n, false))
		x.result.TargetPath = target
		x.result.Phase = "publish_pending"
		if err := x.save(true); err != nil {
			return err
		}
		err := x.root.RenameExpected(temporary, target, "", x.result.TemporaryIdentity)
		if errors.Is(err, os.ErrExist) {
			continue
		}
		if err != nil {
			return err
		}
		info, err := x.root.Stat(target)
		if err != nil {
			return err
		}
		x.result.TargetIdentity = info.Identity
		if err := x.root.SyncDirectory(x.request.TargetParent); err != nil {
			return err
		}
		x.job.ConfirmedItems++
		x.job.ConfirmedBytes += info.Size
		x.result.TargetIdentity = info.Identity
		x.result.Phase = "copied"
		return nil
	}
	return os.ErrExist
}

func (x *execution) copyDirectory(source, target, temporaryDirectory string, depth int, before files.Info) error {
	if depth > 128 {
		return files.ErrUnsupported
	}
	if err := x.check(); err != nil {
		return err
	}
	if !before.Directory || before.Identity == "" || before.Identity == x.result.TargetIdentity {
		return files.ErrChanged
	}
	dir, err := x.root.FS.Open(source)
	if err != nil {
		return err
	}
	defer dir.Close()
	opened, err := dir.Stat()
	if err != nil {
		return err
	}
	if files.Describe(opened).Version != before.Version {
		return files.ErrChanged
	}
	for {
		entries, readErr := dir.ReadDir(128)
		for _, entry := range entries {
			if err := x.check(); err != nil {
				return err
			}
			if strings.HasPrefix(entry.Name(), files.UploadPrefix) {
				return files.ErrBusy
			}
			if x.server.invalidMountPath(x.request.RootID, entry.Name()) {
				continue
			}
			from, to := path.Join(source, entry.Name()), path.Join(target, entry.Name())
			info, err := x.root.Stat(from)
			if err != nil {
				return err
			}
			if info.Directory {
				if info.Identity == x.result.TargetIdentity {
					return files.ErrInvalidPath
				}
				if err := x.root.FS.Mkdir(to, 0755); err != nil {
					return err
				}
				if err := x.copyDirectory(from, to, temporaryDirectory, depth+1, info); err != nil {
					return err
				}
			} else {
				temporary := x.root.TemporaryCopyPath(path.Dir(to), temporaryDirectory, store.ID())
				if err := x.copyFile(from, temporary, info.Version); err != nil {
					return err
				}
				err := x.root.RenameExpected(temporary, to, "", x.result.TemporaryIdentity)
				if err != nil {
					x.cleanupTemporary(temporary)
					return err
				}
				x.job.ConfirmedItems++
				x.job.ConfirmedBytes += info.Size
				if err := x.save(false); err != nil {
					return err
				}
			}
		}
		if readErr != nil {
			if errors.Is(readErr, io.EOF) {
				break
			}
			return readErr
		}
	}
	after, err := x.root.Stat(source)
	if err != nil {
		return err
	}
	if after.Version != before.Version {
		return files.ErrChanged
	}
	if err := x.root.SyncDirectory(target); err != nil {
		return err
	}
	x.job.ConfirmedItems++
	return x.save(false)
}

func (x *execution) copyFile(source, target, expectedVersion string) (err error) {
	input, before, err := x.root.OpenRegular(source)
	if err != nil {
		return err
	}
	defer input.Close()
	if before.Version != expectedVersion {
		return files.ErrChanged
	}
	return x.copyToTemporary(input, target, before.Size, func() error { return files.Changed(before, input) })
}

func (x *execution) copyToTemporary(input io.Reader, target string, size int64, checkInput func() error) (err error) {
	x.result.ActiveBytes = 0
	x.result.ActiveSize = size
	x.result.TemporaryPath = target
	x.result.TemporaryIdentity = ""
	output, err := x.root.FS.OpenFile(target, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0644)
	if err != nil {
		return err
	}
	defer func() {
		output.Close()
		if err != nil {
			x.cleanupTemporary(target)
		}
	}()
	created, err := output.Stat()
	if err != nil {
		return err
	}
	x.result.TemporaryPath = target
	x.result.TemporaryIdentity = files.Describe(created).Identity
	if err = x.save(true); err != nil {
		return err
	}
	buffer := make([]byte, 256<<10)
	var copied int64
	for {
		if err = x.check(); err != nil {
			return err
		}
		n, readErr := input.Read(buffer)
		if n > 0 {
			if copied+int64(n) > size {
				return files.ErrChanged
			}
			written, writeErr := output.Write(buffer[:n])
			copied += int64(written)
			if writeErr != nil {
				return writeErr
			}
			if written != n {
				return io.ErrShortWrite
			}
			x.result.ActiveBytes = copied
			if err = x.save(false); err != nil {
				return err
			}
		}
		if readErr != nil {
			if errors.Is(readErr, io.EOF) {
				break
			}
			return readErr
		}
	}
	if copied != size {
		return files.ErrChanged
	}
	if err = checkInput(); err != nil {
		return err
	}
	if err = output.Sync(); err != nil {
		return err
	}
	if err = output.Close(); err != nil {
		return err
	}
	return nil
}

func (x *execution) cleanupTemporary(name string) {
	if !x.root.Remote && !x.usesAutomaticPlacementRoot() {
		x.root.FS.Remove(name)
		return
	}
	if x.result.TemporaryPath != name || x.result.TemporaryIdentity == "" {
		return
	}
	info, err := x.root.FS.Lstat(name)
	if errors.Is(err, os.ErrNotExist) {
		return
	}
	if err == nil && files.Describe(info).Identity == x.result.TemporaryIdentity {
		err = x.root.RemoveExpected(name, info)
	} else if err == nil {
		err = files.ErrChanged
	}
	if err != nil {
		x.result.Phase = "temporary_cleanup_pending"
	}
}

func (x *execution) deleteRemote() error {
	before, err := x.root.Stat(x.request.Source)
	if err != nil {
		return err
	}
	if before.Version != x.request.SourceVersion {
		return files.ErrChanged
	}
	x.result = jobResult{Phase: "deleting_in_place", SourceIdentity: before.Identity}
	if err = x.save(true); err != nil {
		return err
	}
	if err = x.deleteTree(x.request.Source, 0, before); err != nil {
		return err
	}
	x.result.Phase = "deleted"
	return x.root.SyncDirectory(path.Dir(x.request.Source))
}
