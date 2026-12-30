package server

import (
	"mime"
	"net/http"
	"path"
	"strings"
	"time"

	"github.com/a01lu01/nas-file-manager-server/internal/files"
	"github.com/a01lu01/nas-file-manager-server/internal/store"
)

func (s *Server) referenceWatch(id string) (string, string) {
	for _, m := range s.applicationMounts {
		if m.id == id && m.available {
			id = m.source
			break
		}
	}
	if root := s.roots[id]; root != nil {
		return id, root.Revision
	}
	return "", ""
}
func (s *Server) referenceAllowed(a requestAuth, v store.OAReference) bool {
	r := s.roots[v.Root]
	return r != nil && r.Revision == v.Revision && a.principal.ID == v.Owner && s.active(a, v.Root, "oa_files") && s.active(a, v.Root, "read") && s.grantDeadline(a, v.Grant, v.Root, v.Name, false) >= 0
}
func (s *Server) bindReference(w http.ResponseWriter, r *http.Request) {
	a, ok := s.oaApplication(w, r)
	if !ok {
		return
	}
	var in struct {
		Root    string `json:"root_id"`
		Name    string `json:"path"`
		Version string `json:"version"`
		Grant   string `json:"grant_id"`
	}
	if !decode(w, r, &in) {
		return
	}
	setCallRoot(r, in.Root)
	if _, err := files.Path(in.Name, false); err != nil || !sharePathAllowed(in.Name) || s.invalidMountPath(in.Root, in.Name) {
		fail(w, r, "invalid_path")
		return
	}
	root := s.roots[in.Root]
	if root == nil || root.Remote {
		fail(w, r, "permission_denied")
		return
	}
	v := store.OAReference{Owner: a.principal.ID, Root: in.Root, Revision: root.Revision, Name: in.Name, Grant: in.Grant}
	if !s.referenceAllowed(a, v) {
		fail(w, r, "permission_denied")
		return
	}
	release, err := s.rootSlot(r.Context(), in.Root)
	if err != nil {
		fail(w, r, files.Code(err))
		return
	}
	defer release()
	f, info, err := root.OpenRegular(in.Name)
	if err != nil {
		fail(w, r, files.Code(err))
		return
	}
	defer f.Close()
	if info.Identity == "" || in.Version != info.Version {
		fail(w, r, "precondition_failed")
		return
	}
	v.Identity, v.Version, v.Size = info.Identity, info.Version, info.Size
	v.WatchRoot, v.WatchRevision = s.referenceWatch(in.Root)
	v, err = s.store.BindReference(r.Context(), v)
	if err != nil {
		fail(w, r, "storage_failure")
		return
	}
	if v.Name != in.Name {
		fail(w, r, "precondition_failed")
		return
	}
	v.State = "available"
	send(w, 200, v)
}
func (s *Server) openReference(a requestAuth, v *store.OAReference) (files.File, files.Info) {
	v.State = "needs_verification"
	if !s.referenceAllowed(a, *v) || !sharePathAllowed(v.Name) || s.invalidMountPath(v.Root, v.Name) {
		v.Name = ""
		return nil, files.Info{}
	}
	f, info, err := s.roots[v.Root].OpenRegular(v.Name)
	if err != nil || info.Identity != v.Identity || info.Version != v.Version || info.Size != v.Size {
		if f != nil {
			f.Close()
		}
		v.Name = ""
		return nil, files.Info{}
	}
	v.State = "available"
	return f, info
}
func (s *Server) getReference(w http.ResponseWriter, r *http.Request) {
	a, ok := s.oaApplication(w, r)
	if !ok {
		return
	}
	v, err := s.store.Reference(r.Context(), a.principal.ID, r.PathValue("file"))
	if err != nil {
		fail(w, r, "not_found")
		return
	}
	s.serveReference(w, r, a, v, strings.HasSuffix(r.URL.Path, "/content"))
}
func (s *Server) serveReference(w http.ResponseWriter, r *http.Request, a requestAuth, v store.OAReference, content bool) {
	setCallRoot(r, v.Root)
	if !s.referenceAllowed(a, v) {
		fail(w, r, "permission_denied")
		return
	}
	f, info := s.openReference(a, &v)
	if f != nil {
		defer f.Close()
	}
	w.Header().Set("Cache-Control", "private, no-store")
	if !content {
		send(w, 200, v)
		return
	}
	if f == nil {
		fail(w, r, "precondition_failed")
		return
	}
	w.Header().Set("ETag", `"`+v.Version+`"`)
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": path.Base(v.Name)}))
	http.ServeContent(w, r, info.Name, time.UnixMilli(info.ModifiedMS), authorizedFile{f, func() bool { return r.Context().Err() == nil && s.referenceAllowed(a, v) }})
}
