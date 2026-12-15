package server

import (
	"context"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"syscall"
	"time"

	"github.com/a01lu01/nas-file-manager-server/internal/config"
	"github.com/a01lu01/nas-file-manager-server/internal/files"
	"github.com/a01lu01/nas-file-manager-server/internal/store"
)

func openMediaOutputStorage(data string) (*files.Root, error) {
	name := filepath.Join(data, "media-outputs")
	if err := os.Mkdir(name, 0o700); err != nil && !errors.Is(err, os.ErrExist) {
		return nil, err
	}
	info, err := os.Lstat(name)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() || info.Mode().Perm() != 0o700 || info.Sys().(*syscall.Stat_t).Uid != uint32(os.Geteuid()) {
		return nil, files.ErrPrivatePermissions
	}
	return files.Open(config.Root{ID: "media-output", Backend: "delegated_local", Path: name})
}

type mediaOutputAccess struct {
	auth   requestAuth
	worker config.MediaVerificationWorker
	check  store.MediaCheck
}

func (s *Server) outputAccess(w http.ResponseWriter, r *http.Request, ctx context.Context) (mediaOutputAccess, bool) {
	auth, worker, ok := s.mediaWorkerAccess(w, r)
	if !ok {
		return mediaOutputAccess{}, false
	}
	if s.mediaOutput == nil {
		fail(w, r, "capability_unavailable")
		return mediaOutputAccess{}, false
	}
	id, attempt := r.PathValue("id"), r.Header.Get("X-NFM-Media-Attempt")
	if !validVideoToken(id, 32) || !validVideoToken(attempt, 32) || len(r.Header.Values("X-NFM-Media-Attempt")) != 1 ||
		r.Method != http.MethodPut && r.URL.RawQuery != "" {
		fail(w, r, "invalid_request")
		return mediaOutputAccess{}, false
	}
	check, code := s.verifyMediaLease(ctx, auth, worker, id, attempt)
	if code != "" {
		fail(w, r, code)
		return mediaOutputAccess{}, false
	}
	if check.Kind != store.MediaKindEncode {
		fail(w, r, "capability_unavailable")
		return mediaOutputAccess{}, false
	}
	return mediaOutputAccess{auth, worker, check}, true
}

func (a mediaOutputAccess) name() string { return a.check.ID + "-" + a.check.AttemptID + ".mp4" }

func (s *Server) mediaDiskFree() (int64, error) {
	f, err := s.mediaOutput.FS.Open(".")
	if err != nil {
		return 0, err
	}
	defer f.Close()
	var stat syscall.Statfs_t
	fd, ok := f.(interface{ Fd() uintptr })
	if !ok {
		return 0, files.ErrUnsupported
	}
	if err := syscall.Fstatfs(int(fd.Fd()), &stat); err != nil {
		return 0, err
	}
	return int64(stat.Bavail) * int64(stat.Bsize), nil
}
func (s *Server) mediaOutputHasSpace(size int64) error {
	free, err := s.mediaDiskFree()
	if err != nil {
		return err
	}
	reserve := s.config.MediaVerification.OutputStorage.ReserveBytes
	if free < reserve || size > free-reserve {
		return syscall.ENOSPC
	}
	return nil
}

func (s *Server) reserveMediaOutput(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := files.Deadline(r.Context())
	defer cancel()
	access, ok := s.outputAccess(w, r, ctx)
	if !ok {
		return
	}
	var body struct {
		Size   int64  `json:"size_bytes"`
		SHA256 string `json:"sha256"`
	}
	if !decode(w, r, &body) {
		return
	}
	if !validVideoToken(body.SHA256, 64) || body.Size <= 0 {
		fail(w, r, "invalid_request")
		return
	}
	if body.Size > s.config.MaxUploadBytes {
		fail(w, r, "too_large")
		return
	}
	if code := s.revalidateMediaOutputIntent(ctx, access); code != "" {
		fail(w, r, code)
		return
	}
	unlock, err := s.uploadLocks.acquire(ctx, "media-capacity")
	if err != nil {
		mediaCheckFailure(w, r, err)
		return
	}
	defer unlock()
	// Existing reservations remain queryable when a disk becomes full.
	if _, err := s.store.GetMediaOutput(ctx, access.check); errors.Is(err, store.ErrNotFound) {
		if err := s.releaseEmptyHolds(ctx, time.Now().UnixMilli()); err != nil {
			mediaCheckFailure(w, r, err)
			return
		}
		usage, err := s.store.OutputUsage(ctx)
		if err != nil {
			mediaCheckFailure(w, r, err)
			return
		}
		if err := s.mediaOutputHasSpace(body.Size + usage.Reserved - usage.Written); err != nil {
			fail(w, r, files.Code(err))
			return
		}
	} else if err != nil {
		mediaCheckFailure(w, r, err)
		return
	}
	output, created, err := s.store.ReserveMediaOutput(ctx, access.check, body.Size, body.SHA256,
		s.config.MediaVerification.OutputStorage.CapacityBytes, time.Now().UnixMilli())
	if err != nil {
		mediaCheckFailure(w, r, err)
		return
	}
	status := http.StatusOK
	if created {
		status = http.StatusCreated
	}
	send(w, status, output)
}

func (s *Server) getMediaOutput(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := files.Deadline(r.Context())
	defer cancel()
	access, ok := s.outputAccess(w, r, ctx)
	if !ok {
		return
	}
	out, err := s.store.GetMediaOutput(ctx, access.check)
	if err != nil {
		mediaCheckFailure(w, r, err)
		return
	}
	send(w, http.StatusOK, out)
}

func (s *Server) revalidateMediaOutputIntent(ctx context.Context, access mediaOutputAccess) string {
	_, code := s.verifyMediaLease(ctx, access.auth, access.worker, access.check.ID, access.check.AttemptID)
	return code
}

type mediaBodyReader struct {
	io.Reader
	authorized func() bool
}

func (r mediaBodyReader) Read(buf []byte) (int, error) {
	if !r.authorized() {
		return 0, context.Canceled
	}
	return r.Reader.Read(buf)
}

func (s *Server) openOutputForWrite(ctx context.Context, access mediaOutputAccess, out store.MediaOutput) (files.File, store.MediaOutput, error) {
	if out.Identity == "" {
		f, err := s.mediaOutput.FS.OpenFile(access.name(), os.O_CREATE|os.O_EXCL|os.O_RDWR, 0o600)
		if err == nil {
			if err = f.Close(); err == nil {
				err = s.mediaOutput.SyncDirectory(".")
			}
		}
		if err != nil && !errors.Is(err, os.ErrExist) {
			return nil, out, err
		}
	}
	file, info, err := s.mediaOutput.OpenRegularWithFlags(access.name(), os.O_RDWR)
	if err != nil {
		return nil, out, err
	}
	if out.Identity == "" {
		if info.Size != 0 {
			file.Close()
			return nil, out, store.ErrMediaOutputChanged
		}
		out, err = s.store.AdvanceMediaOutput(ctx, access.check, out, 0, info.Identity, "", time.Now().UnixMilli())
		if err != nil {
			file.Close()
			return nil, out, err
		}
	}
	if info.Identity != out.Identity || info.Size < out.Offset || info.Size > out.SizeBytes {
		file.Close()
		return nil, out, store.ErrMediaOutputChanged
	}
	if info.Size > out.Offset {
		local, ok := file.(*os.File)
		if !ok {
			file.Close()
			return nil, out, files.ErrUnsupported
		}
		if err := local.Truncate(out.Offset); err != nil {
			file.Close()
			return nil, out, err
		}
	}
	return file, out, nil
}

func (s *Server) writeMediaOutput(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := files.Deadline(r.Context())
	defer cancel()
	access, ok := s.outputAccess(w, r, ctx)
	if !ok {
		return
	}
	query := r.URL.Query()
	offset, err := strconv.ParseInt(query.Get("offset"), 10, 64)
	if err != nil || offset < 0 || len(query) != 1 || len(query["offset"]) != 1 || r.ContentLength < 1 || r.ContentLength > mediaRangeLimit {
		fail(w, r, "invalid_request")
		return
	}
	ctx, stop := context.WithDeadline(ctx, time.UnixMilli(access.check.LeaseExpiresMS))
	defer stop()
	release, err := s.uploadLocks.acquire(ctx, "media-output-"+access.name())
	if err != nil {
		mediaCheckFailure(w, r, err)
		return
	}
	defer release()
	slot, ok := s.acquireMediaSlot(w, r)
	if !ok {
		return
	}
	defer slot()
	out, err := s.store.GetMediaOutput(ctx, access.check)
	if err != nil {
		mediaCheckFailure(w, r, err)
		return
	}
	if out.Offset != offset || out.State != "receiving" {
		fail(w, r, "offset_mismatch")
		return
	}
	if r.ContentLength > out.SizeBytes-offset {
		fail(w, r, "invalid_request")
		return
	}
	if code := s.revalidateMediaOutputIntent(ctx, access); code != "" {
		fail(w, r, code)
		return
	}
	if err := s.mediaOutputHasSpace(r.ContentLength); err != nil {
		fail(w, r, files.Code(err))
		return
	}
	file, out, err := s.openOutputForWrite(ctx, access, out)
	if err != nil {
		if errors.Is(err, store.ErrMediaOutputChanged) || errors.Is(err, store.ErrMediaLeaseLost) {
			mediaCheckFailure(w, r, err)
		} else {
			fail(w, r, files.Code(err))
		}
		return
	}
	defer file.Close()
	if _, err := file.Seek(offset, io.SeekStart); err != nil {
		fail(w, r, files.Code(err))
		return
	}
	ctl := http.NewResponseController(w)
	deadline, _ := ctx.Deadline()
	ctl.SetReadDeadline(deadline)
	defer ctl.SetReadDeadline(time.Time{})
	authorized := s.mediaStreamAuthorization(ctx, access.auth, access.worker, access.check)
	body := http.MaxBytesReader(w, r.Body, mediaRangeLimit)
	n, err := io.CopyBuffer(file, s.pacedInput(ctx, mediaBodyReader{body, authorized}), make([]byte, 64<<10))
	if err != nil || n != r.ContentLength {
		if code := files.Code(err); err != nil && code != "storage_failure" {
			fail(w, r, code)
		} else {
			fail(w, r, "request_interrupted")
		}
		return
	}
	if err := file.Sync(); err != nil {
		fail(w, r, files.Code(err))
		return
	}
	if err := file.Close(); err != nil {
		fail(w, r, files.Code(err))
		return
	}
	actual, err := s.mediaOutput.Stat(access.name())
	if err != nil || actual.Identity != out.Identity || actual.Size != offset+n {
		fail(w, r, "media_output_changed")
		return
	}
	if code := s.revalidateMediaOutputIntent(ctx, access); code != "" {
		fail(w, r, code)
		return
	}
	version := ""
	if actual.Size == out.SizeBytes {
		version = actual.Version
	}
	out, err = s.store.AdvanceMediaOutput(ctx, access.check, out, actual.Size, actual.Identity, version, time.Now().UnixMilli())
	if err != nil {
		mediaCheckFailure(w, r, err)
		return
	}
	send(w, http.StatusOK, out)
}

func (s *Server) openReadyOutput(check store.MediaCheck, out store.MediaOutput) (files.File, string) {
	if out.State != "ready" {
		return nil, "media_output_not_ready"
	}
	return s.openSealedMediaOutput(check, out)
}

func (s *Server) openSealedMediaOutput(check store.MediaCheck, out store.MediaOutput) (files.File, string) {
	if s.mediaOutput == nil || out.Identity == "" || out.Version == "" || out.SizeBytes < 1 || out.Offset != out.SizeBytes {
		return nil, "media_output_not_ready"
	}
	name := (mediaOutputAccess{check: check}).name()
	s.outputMu.Lock()
	defer s.outputMu.Unlock()
	file, info, err := s.mediaOutput.OpenRegular(name)
	if err != nil {
		return nil, files.Code(err)
	}
	if info.Identity != out.Identity || info.Version != out.Version || info.Size != out.SizeBytes {
		file.Close()
		return nil, "media_output_changed"
	}
	if s.outputReaders == nil {
		s.outputReaders = make(map[string]int)
	}
	s.outputReaders[name]++
	return &outputReader{File: file, onClose: func() {
		s.outputMu.Lock()
		defer s.outputMu.Unlock()
		s.outputReaders[name]--
		if s.outputReaders[name] == 0 {
			delete(s.outputReaders, name)
		}
	}}, ""
}

func (s *Server) readMediaOutput(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	ctx, cancel := files.Deadline(r.Context())
	defer cancel()
	access, ok := s.outputAccess(w, r, ctx)
	if !ok {
		return
	}
	out, err := s.store.GetMediaOutput(ctx, access.check)
	if err != nil {
		mediaCheckFailure(w, r, err)
		return
	}
	if out.State != "ready" {
		fail(w, r, "media_output_not_ready")
		return
	}
	first, last, etag, ok := mediaRangeRequest(w, r, out.SizeBytes, out.Version)
	if !ok {
		return
	}
	slot, ok := s.acquireMediaSlot(w, r)
	if !ok {
		return
	}
	defer slot()
	file, code := s.openReadyOutput(access.check, out)
	if code != "" {
		fail(w, r, code)
		return
	}
	defer file.Close()
	serveMediaFile(s.pacedOutput(r.Context(), w), r, file, first, last, out.SizeBytes, etag,
		s.mediaStreamAuthorization(ctx, access.auth, access.worker, access.check))
}
