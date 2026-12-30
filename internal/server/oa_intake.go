package server

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"mime/multipart"
	"net/http"
	"os"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/a01lu01/nas-file-manager-server/internal/config"
	"github.com/a01lu01/nas-file-manager-server/internal/files"
	"github.com/a01lu01/nas-file-manager-server/internal/store"
)

const dayMS = int64(24 * time.Hour / time.Millisecond)

var businessID = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,95}$`)

type intakeItem struct {
	restoredFrom int64
	Item         string   `json:"item_id"`
	Root         string   `json:"root_id"`
	Name         string   `json:"path"`
	Size         int64    `json:"size_bytes"`
	Mode         string   `json:"mode"`
	Commit       string   `json:"commit_mode"`
	Max          int64    `json:"max_size_bytes"`
	Allowed      []string `json:"allowed_mime_types"`
	Validate     bool     `json:"validate_content"`
	Unpacked     int64    `json:"max_unpacked_bytes"`
	Attachment   string   `json:"attachment_id,omitempty"`
	Grant        string   `json:"grant_id,omitempty"`
}

// Small JSON responses are also used by batch operations and the recovery worker.
type intakeResponse struct {
	header http.Header
	Body   bytes.Buffer
	code   int
}

func newIntakeResponse() *intakeResponse              { return &intakeResponse{header: make(http.Header)} }
func (w *intakeResponse) Header() http.Header         { return w.header }
func (w *intakeResponse) WriteHeader(code int)        { w.code = code }
func (w *intakeResponse) Write(b []byte) (int, error) { return w.Body.Write(b) }

func intakeExpiry(u store.Upload) int64 {
	t := u.Policy.Last
	if u.Policy.Ready != 0 {
		t = u.Policy.Ready
	}
	return min(u.CreatedMS+7*dayMS, t+dayMS)
}
func (s *Server) intakeAccess(a requestAuth, u store.Upload) bool {
	return a.usesApplicationKey() && a.principal.ID == u.Owner && s.active(a, u.RootID, "oa_direct") && s.active(a, u.RootID, "upload") &&
		(u.Policy.Attachment == "" || s.active(a, u.RootID, "oa_files")) && s.grantDeadline(a, u.Policy.Grant, u.RootID, u.Path, true) >= 0
}
func (s *Server) oaRegister(w http.ResponseWriter, r *http.Request) {
	a, ok := s.oaApplication(w, r)
	if !ok {
		return
	}
	var in struct {
		Batch     string       `json:"batch_id"`
		Root      string       `json:"root_id"`
		Directory string       `json:"directory"`
		Items     []intakeItem `json:"items"`
	}
	if !decodeLimit(w, r, &in, 256<<10) {
		return
	}
	if !businessID.MatchString(in.Batch) || len(in.Items) < 1 || len(in.Items) > 100 || in.Directory != "" && !safeWatchDirectory(in.Directory) {
		fail(w, r, "invalid_request")
		return
	}
	seen := map[string]bool{}
	for _, it := range in.Items {
		if !businessID.MatchString(it.Item) || seen[it.Item] {
			fail(w, r, "invalid_request")
			return
		}
		seen[it.Item] = true
	}
	out := []any{}
	for _, it := range in.Items {
		if r.Context().Err() != nil {
			return
		}
		if it.Root == "" {
			it.Root = in.Root
		}
		if in.Directory != "" && !strings.Contains(it.Name, "/") && it.Name != "" && it.Name != ".." && it.Name != "." {
			it.Name = path.Join(in.Directory, it.Name)
		}
		v, code := s.intakeRegister(r.Context(), a, in.Batch, it)
		if code != "" {
			out = append(out, map[string]any{"item_id": it.Item, "error_code": code})
			continue
		}
		out = append(out, v)
	}
	send(w, 200, map[string]any{"batch_id": in.Batch, "items": out})
}
func (s *Server) intakeRegister(ctx context.Context, a requestAuth, batch string, item intakeItem) (uploadView, string) {
	var empty uploadView
	if _, e := files.Path(item.Name, false); e != nil || !sharePathAllowed(item.Name) || s.invalidMountPath(item.Root, item.Name) {
		return empty, "invalid_path"
	}
	if !item.Validate || item.Commit != "manual" && item.Commit != "auto" || item.Mode != "single" && item.Mode != "resumable" || item.Max < 1 || item.Size < 1 || item.Unpacked < 0 || len(item.Allowed) > 32 || item.Attachment != "" && !businessID.MatchString(item.Attachment) {
		return empty, "invalid_request"
	}
	if item.Size > min(item.Max, s.config.MaxUploadBytes) || item.Mode == "single" && item.Size > 64<<20 {
		return empty, "too_large"
	}
	typ := intakeMIME(item.Name)
	if typ == "" || !slices.Contains(item.Allowed, typ) {
		return empty, "mime_not_allowed"
	}
	if item.Unpacked == 0 {
		item.Unpacked = intakeUnpackedLimit
	}
	p := &store.IntakePolicy{Batch: batch, Item: item.Item, Mode: item.Mode, Commit: item.Commit, Max: min(item.Max, s.config.MaxUploadBytes), Unpacked: min(item.Unpacked, intakeUnpackedLimit), Validate: true, Allowed: item.Allowed, Attachment: item.Attachment, Grant: item.Grant}
	p.RestoredFrom = item.restoredFrom
	if p.Attachment != "" {
		p.WatchRoot, p.WatchRevision = s.referenceWatch(item.Root)
	}
	u := store.Upload{ID: store.ID(), Owner: a.principal.ID, Path: item.Name, RootID: item.Root, ExpectedSize: item.Size, Policy: p}
	root := s.roots[item.Root]
	if root == nil || root.Config.ReadOnly || root.Remote || !s.intakeAccess(a, u) {
		return empty, "permission_denied"
	}
	release, err := s.rootSlot(ctx, item.Root)
	if err != nil {
		return empty, files.Code(err)
	}
	defer release()
	parent, err := root.Stat(path.Dir(item.Name))
	if err != nil {
		return empty, files.Code(err)
	}
	if !parent.Directory {
		return empty, "invalid_path"
	}
	u.RootRevision = root.Revision
	u.ParentIdentity = parent.Identity
	u.TempPath = path.Join(root.InternalPath("commits", u.ID, "."), "content")
	key := "oa-v1-" + config.KeyHash(batch+"\x00"+item.Item)
	if p.RestoredFrom > 0 {
		key = "oa-restore-" + config.KeyHash(batch)
	}
	data, _ := json.Marshal(item)
	u, created, err := s.store.RegisterUpload(ctx, u, key, config.KeyHash("intake-v1/"+root.Revision+"/"+string(data)), s.config.MaxActiveUploads)
	if errors.Is(err, store.ErrConflict) {
		return empty, "idempotency_conflict"
	}
	if errors.Is(err, store.ErrQueueFull) {
		return empty, "queue_full"
	}
	if err != nil {
		return empty, "storage_failure"
	}
	if !created {
		return s.uploadState(u, root), ""
	}
	dir, err := root.PrepareInternal("commits", u.ID)
	if err != nil || dir != path.Dir(u.TempPath) {
		u.State = "failed"
		u.ErrorCode = "permission_denied"
		s.persistUpload(&u)
		return empty, u.ErrorCode
	}
	f, err := root.FS.OpenFile(u.TempPath, os.O_RDWR|os.O_CREATE|os.O_EXCL, 0666)
	if err != nil {
		root.FS.Remove(dir)
		u.State = "failed"
		u.ErrorCode = files.Code(err)
		s.persistUpload(&u)
		return empty, u.ErrorCode
	}
	fi, e := f.Stat()
	if e == nil {
		u.Identity = files.Describe(fi).Identity
		e = f.Sync()
	}
	f.Close()
	if e != nil || root.SyncDirectory(dir) != nil || u.Identity == "" {
		u.State = "needs_verification"
		s.persistUpload(&u)
		return empty, "storage_failure"
	}
	u.State = "registered"
	if s.persistUpload(&u) != nil {
		return empty, "storage_failure"
	}
	return s.uploadState(u, root), ""
}

func (s *Server) oaBatch(w http.ResponseWriter, r *http.Request) {
	a, ok := s.oaApplication(w, r)
	if !ok {
		return
	}
	batch := r.PathValue("batch")
	if !businessID.MatchString(batch) {
		fail(w, r, "invalid_request")
		return
	}
	rows, e := s.store.Intakes(r.Context(), a.principal.ID, batch, 0)
	if e != nil {
		fail(w, r, "storage_failure")
		return
	}
	list := []uploadView{}
	for _, u := range rows {
		root := s.roots[u.RootID]
		if root == nil || root.Revision != u.RootRevision || !s.intakeAccess(a, u) {
			continue
		}
		if r.Method == "POST" {
			unlock, e := s.uploadLocks.acquire(r.Context(), u.ID)
			if e != nil {
				fail(w, r, "timeout")
				return
			}
			current, e := s.store.GetUpload(r.Context(), u.ID, u.Owner)
			if e == nil && s.intakeAccess(a, current) {
				u = current
				s.cancelIntake(&u, root, "cancelled", "")
			}
			unlock()
		}
		list = append(list, s.uploadState(u, root))
	}
	send(w, 200, map[string]any{"items": list, "batch_id": batch})
}

// Each request is serialized with confirmation, expiry and cancellation.
func (s *Server) intakeReceive(w http.ResponseWriter, r *http.Request, a uploadAccess) {
	u, root := a.upload, a.root
	p := u.Policy
	if p.RestoredFrom != 0 {
		fail(w, r, "permission_denied")
		return
	}
	if u.State != "registered" && u.State != "receiving" {
		fail(w, r, "conflict")
		return
	}
	if time.Now().UnixMilli() >= intakeExpiry(u) {
		s.cancelIntake(&u, root, "expired", "session_expired")
		fail(w, r, "session_expired")
		return
	}
	info, e := root.Stat(u.TempPath)
	if e != nil || info.Identity != u.Identity || info.Directory {
		fail(w, r, "upload_result_uncertain")
		return
	}
	single := p.Mode == "single"
	var form *multipart.Reader
	var source io.Reader = r.Body
	var length int64
	if single {
		if r.Method != "POST" || info.Size != 0 {
			fail(w, r, "invalid_request")
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, u.ExpectedSize+(1<<20))
		form, e = r.MultipartReader()
		if e != nil {
			fail(w, r, "invalid_request")
			return
		}
		part, err := form.NextRawPart()
		if err != nil || part.FormName() != "file" || part.FileName() == "" {
			fail(w, r, "invalid_request")
			return
		}
		source = part
		length = u.ExpectedSize
	} else {
		offset, err := strconv.ParseInt(r.URL.Query().Get("offset"), 10, 64)
		if r.Method != "PUT" || err != nil || offset < 0 || r.ContentLength <= 0 || r.ContentLength > 8<<20 || r.ContentLength > u.ExpectedSize-offset {
			fail(w, r, "invalid_request")
			return
		}
		if info.Size != offset {
			fail(w, r, "offset_mismatch")
			return
		}
		length = r.ContentLength
	}
	f, e := root.FS.OpenFile(u.TempPath, os.O_WRONLY|syscall.O_NOFOLLOW, 0)
	if e != nil {
		fail(w, r, files.Code(e))
		return
	}
	fi, e := f.Stat()
	if e != nil || files.Describe(fi).Version != info.Version {
		f.Close()
		fail(w, r, "upload_result_uncertain")
		return
	}
	if _, e = f.Seek(info.Size, io.SeekStart); e != nil {
		f.Close()
		fail(w, r, "storage_failure")
		return
	}
	live := func() bool {
		if r.Context().Err() != nil || !s.intakeAccess(a.auth, u) || time.Now().UnixMilli() >= min(u.CreatedMS+7*dayMS, p.Last+dayMS) {
			return false
		}
		if r.Context().Value(directUploadContext{}) != nil {
			_, ok := s.transfers.get(r.PathValue("ticket"))
			return ok
		}
		return true
	}
	buf := make([]byte, 128<<10)
	n := int64(0)
	code := ""
	lastSaved := p.Last
	rc := http.NewResponseController(w)
	defer rc.SetReadDeadline(time.Time{})
	for n < length {
		_ = rc.SetReadDeadline(time.Now().Add(90 * time.Second))
		m, readErr := io.ReadFull(source, buf[:min(int64(len(buf)), length-n)])
		if !live() {
			code = "permission_denied"
			break
		}
		if m > 0 {
			wrote, err := f.Write(buf[:m])
			n += int64(wrote)
			if err != nil || wrote != m {
				code = "storage_failure"
				break
			}
			p.Last = time.Now().UnixMilli()
			if p.Last-lastSaved >= 5000 {
				u.State = "receiving"
				if s.persistUpload(&u) != nil {
					code = "storage_failure"
					break
				}
				lastSaved = p.Last
			}
		}
		if readErr != nil {
			code = "request_interrupted"
			break
		}
	}
	if single && code == "" {
		if m, err := source.Read(buf[:1]); m != 0 || err != io.EOF {
			code = "size_mismatch"
		} else if _, err = form.NextRawPart(); err != io.EOF {
			code = "invalid_request"
		}
	}
	if f.Sync() != nil {
		code = "storage_failure"
	}
	f.Close()
	current, e := root.Stat(u.TempPath)
	if e != nil || current.Identity != u.Identity || current.Size != info.Size+n {
		u.State = "needs_verification"
		u.ErrorCode = "upload_result_uncertain"
		s.persistUpload(&u)
		fail(w, r, u.ErrorCode)
		return
	}
	if code != "" && single {
		if code == "request_interrupted" {
			code = "size_mismatch"
		}
		s.cancelIntake(&u, root, "failed", code)
		fail(w, r, code)
		return
	}
	u.State = "receiving"
	u.ErrorCode = code
	if current.Size == u.ExpectedSize && code == "" {
		u.State = "validating"
	}
	if s.persistUpload(&u) != nil {
		fail(w, r, "storage_failure")
		return
	}
	if code != "" {
		fail(w, r, code)
		return
	}
	if u.State == "validating" {
		a.upload = u
		if u.Policy.Commit == "auto" {
			release, err := s.rootSlot(r.Context(), u.RootID)
			if err != nil {
				fail(w, r, files.Code(err))
				return
			}
			defer release()
		}
		s.finishIntake(w, r, a, live)
		return
	}
	send(w, 200, s.uploadState(u, root))
}
func (s *Server) finishIntake(w http.ResponseWriter, r *http.Request, a uploadAccess, live func() bool) {
	u, root := a.upload, a.root
	typ, seal, code := validateIntake(r.Context(), root, u)
	if code == "upload_result_uncertain" {
		fail(w, r, code)
		return
	}
	if code != "" {
		s.cancelIntake(&u, root, "failed", code)
		fail(w, r, code)
		return
	}
	if !live() || !s.intakeAccess(a.auth, u) {
		s.cancelIntake(&u, root, "failed", "permission_denied")
		fail(w, r, "permission_denied")
		return
	}
	p := u.Policy
	p.Detected = typ
	p.Seal = seal
	p.Ready = time.Now().UnixMilli()
	u.State = "ready"
	if p.Commit == "auto" {
		u.State = "committing"
	}
	if s.persistUpload(&u) != nil {
		fail(w, r, "storage_failure")
		return
	}
	if u.State == "committing" {
		a.upload = u
		s.completeLocked(w, r, a)
		return
	}
	send(w, 200, s.uploadState(u, root))
}

func (s *Server) cancelIntake(u *store.Upload, root *files.Root, state, code string) bool {
	switch u.State {
	case "completed":
		return true
	case "committing", "needs_verification":
		return false
	}
	p := u.Policy
	if p.Cleanup == "completed" {
		return true
	}
	if p.Cleanup == "" {
		p.Cleanup = "pending"
		p.CleanupDue = time.Now().UnixMilli()
		u.State = state
		u.ErrorCode = code
		if s.persistUpload(u) != nil {
			return false
		}
	}
	if root.Revision != u.RootRevision || u.TempPath != path.Join(root.InternalPath("commits", u.ID, "."), "content") || u.Identity == "" {
		return false
	}
	fi, e := root.FS.Lstat(u.TempPath)
	if e == nil {
		if !fi.Mode().IsRegular() || files.Describe(fi).Identity != u.Identity {
			u.State = "needs_verification"
			u.ErrorCode = "upload_result_uncertain"
			s.persistUpload(u)
			return false
		}
		if root.RemoveExpected(u.TempPath, fi) != nil {
			return false
		}
	} else if !errors.Is(e, os.ErrNotExist) {
		return false
	}
	if e = root.FS.Remove(path.Dir(u.TempPath)); e != nil && !errors.Is(e, os.ErrNotExist) {
		return false
	}
	p.Cleanup = "completed"
	p.Cleaned = time.Now().UnixMilli()
	return s.persistUpload(u) == nil
}
func (s *Server) runIntakeMaintenance() {
	tick := time.NewTicker(15 * time.Minute)
	defer tick.Stop()
	for {
		s.sweepIntakes(s.jobContext, time.Now().UnixMilli())
		select {
		case <-s.jobContext.Done():
			return
		case <-tick.C:
		}
	}
}
func (s *Server) sweepIntakes(ctx context.Context, now int64) {
	rows, err := s.store.Intakes(ctx, "", "", now)
	if err != nil {
		return
	}
	for _, row := range rows {
		if ctx.Err() != nil {
			return
		}
		func() {
			unlock, e := s.uploadLocks.acquire(ctx, row.ID)
			if e != nil {
				return
			}
			defer unlock()
			if s.roots[row.RootID] == nil {
				return
			}
			release, e := s.rootSlot(ctx, row.RootID)
			if e != nil {
				return
			}
			defer release()
			u, e := s.store.GetUpload(ctx, row.ID, row.Owner)
			root := s.roots[row.RootID]
			if e != nil || root == nil || root.Revision != u.RootRevision || u.Policy == nil {
				return
			}
			if u.Policy.Cleanup == "pending" {
				s.cancelIntake(&u, root, u.State, u.ErrorCode)
				return
			}
			if u.State == "preparing" {
				u.State = "needs_verification"
				s.persistUpload(&u)
				return
			}
			if u.State != "committing" && now >= intakeExpiry(u) {
				s.cancelIntake(&u, root, "expired", "session_expired")
				return
			}
			if u.State == "registered" || u.State == "receiving" {
				// A crash can leave the final chunk on disk before the state update.
				if current, err := root.Stat(u.TempPath); err == nil && current.Identity == u.Identity && current.Size > 0 {
					if u.Policy.Mode == "single" || u.Policy.RestoredFrom > 0 {
						s.cancelIntake(&u, root, "failed", "request_interrupted")
						return
					}
					if current.Size == u.ExpectedSize && u.ErrorCode == "" {
						u.State = "validating"
					}
				}
			}
			if u.State != "committing" && u.State != "validating" {
				return
			}
			principal, ok := s.credential(u.Owner)
			if !ok {
				return
			}
			a := requestAuth{principal: principal, name: u.Owner}
			if !fillApplicationHash(&a) || !s.intakeAccess(a, u) {
				return
			}
			access := uploadAccess{upload: u, root: root, auth: a}
			req, _ := http.NewRequestWithContext(ctx, http.MethodPost, "/api/v1/uploads/"+u.ID+"/complete", nil)
			sink := newIntakeResponse()
			if u.State == "committing" {
				s.completeLocked(sink, req, access)
			} else {
				s.finishIntake(sink, req, access, func() bool { return now < intakeExpiry(u) })
			}
		}()
	}
}

func fillApplicationHash(a *requestAuth) bool {
	b, err := hex.DecodeString(a.principal.KeySHA256)
	if err != nil || len(b) != 32 {
		return false
	}
	copy(a.hash[:], b)
	return true
}
