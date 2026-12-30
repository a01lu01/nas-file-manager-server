package server

import (
	"io"
	"net/http"
	"os"
	"strconv"
	"time"

	"github.com/a01lu01/nas-file-manager-server/internal/config"
	"github.com/a01lu01/nas-file-manager-server/internal/files"
	"github.com/a01lu01/nas-file-manager-server/internal/store"
)

func (s *Server) attachmentVersions(w http.ResponseWriter, r *http.Request) {
	a, ok := s.oaApplication(w, r)
	if !ok {
		return
	}
	id := r.PathValue("attachment")
	if !businessID.MatchString(id) {
		fail(w, r, "invalid_request")
		return
	}
	var number, before int64
	for key, target := range map[string]*int64{"number": &number, "before": &before} {
		value := r.URL.Query().Get("before")
		if key == "number" {
			value = r.PathValue("number")
		}
		if value != "" {
			n, err := strconv.ParseInt(value, 10, 64)
			if err != nil || n < 1 {
				fail(w, r, "invalid_request")
				return
			}
			*target = n
		}
	}
	if number != 0 && before != 0 {
		fail(w, r, "invalid_request")
		return
	}
	rows, err := s.store.AttachmentVersions(r.Context(), a.principal.ID, id, number, before)
	if err != nil {
		fail(w, r, "storage_failure")
		return
	}
	if number > 0 {
		if len(rows) != 1 {
			fail(w, r, "not_found")
			return
		}
		if r.Method == http.MethodPost {
			s.restoreAttachment(w, r, a, id, rows[0])
			return
		}
		s.serveReference(w, r, a, rows[0].OAReference, true)
		return
	}
	visible := []store.AttachmentVersion{}
	for _, v := range rows {
		if !s.referenceAllowed(a, v.OAReference) {
			continue
		}
		f, _ := s.openReference(a, &v.OAReference)
		if f != nil {
			f.Close()
		}
		visible = append(visible, v)
	}
	next := int64(0)
	if len(rows) == 100 {
		next = rows[len(rows)-1].Number
	}
	send(w, 200, map[string]any{"attachment_id": id, "versions": visible, "next_before": next})
}
func (s *Server) restoreAttachment(w http.ResponseWriter, r *http.Request, a requestAuth, id string, v store.AttachmentVersion) {
	ctx := r.Context()
	key := r.Header.Get("Idempotency-Key")
	if len(key) < 8 || len(key) > 128 || containsControl(key) {
		fail(w, r, "invalid_request")
		return
	}
	setCallRoot(r, v.Root)
	if !s.referenceAllowed(a, v.OAReference) || !s.active(a, v.Root, "oa_direct") || !s.active(a, v.Root, "upload") {
		fail(w, r, "permission_denied")
		return
	}
	src, info := s.openReference(a, &v.OAReference)
	if src == nil {
		fail(w, r, "precondition_failed")
		return
	}
	defer src.Close()
	original, err := s.store.GetUpload(ctx, v.Upload, a.principal.ID)
	if err != nil || original.Policy == nil || original.State != "completed" {
		fail(w, r, "precondition_failed")
		return
	}
	p := original.Policy
	item := intakeItem{Item: strconv.FormatInt(v.Number, 10), Root: v.Root, Name: v.Name, Size: v.Size, Mode: "resumable", Commit: "auto", Max: p.Max, Allowed: p.Allowed, Validate: true, Unpacked: p.Unpacked, Attachment: id, Grant: v.Grant, restoredFrom: v.Number}
	view, code := s.intakeRegister(ctx, a, "restore-"+config.KeyHash(key), item)
	if code != "" {
		fail(w, r, code)
		return
	}
	unlock, err := s.uploadLocks.acquire(ctx, view.ID)
	if err != nil {
		fail(w, r, files.Code(err))
		return
	}
	defer unlock()
	release, err := s.rootSlot(ctx, v.Root)
	if err != nil {
		fail(w, r, files.Code(err))
		return
	}
	defer release()
	u, err := s.store.GetUpload(ctx, view.ID, v.Owner)
	if err != nil || u.Policy == nil || u.Policy.RestoredFrom != v.Number || u.Policy.Attachment != id || !s.intakeAccess(a, u) {
		fail(w, r, "permission_denied")
		return
	}
	root := s.roots[v.Root]
	access := uploadAccess{upload: u, root: root, auth: a}
	if u.State == "completed" || u.State == "committing" {
		s.completeLocked(w, r, access)
		return
	}
	if u.State != "registered" || time.Now().UnixMilli() >= intakeExpiry(u) {
		fail(w, r, "conflict")
		return
	}
	dst, current, err := root.OpenRegularWithFlags(u.TempPath, os.O_RDWR)
	if err != nil {
		fail(w, r, files.Code(err))
		return
	}
	if current.Identity != u.Identity || current.Size != 0 {
		dst.Close()
		fail(w, r, "precondition_failed")
		return
	}
	live := func() bool {
		return ctx.Err() == nil && s.referenceAllowed(a, v.OAReference) && s.intakeAccess(a, u) && time.Now().UnixMilli() < intakeExpiry(u)
	}
	n, e := io.CopyN(dst, authorizedFile{src, live}, v.Size)
	if e == nil {
		e = dst.Sync()
	}
	dst.Close()
	if e != nil || n != v.Size || files.Changed(info, src) != nil || !live() {
		s.cancelIntake(&u, root, "failed", "request_interrupted")
		fail(w, r, "request_interrupted")
		return
	}
	u.State = "validating"
	if s.persistUpload(&u) != nil {
		fail(w, r, "storage_failure")
		return
	}
	access.upload = u
	s.finishIntake(w, r, access, live)
}
