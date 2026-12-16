package server

import (
	"net/http"
	"path"
	"strings"

	"github.com/a01lu01/nas-file-manager-server/internal/files"
)

func (s *Server) createDirectory(w http.ResponseWriter, r *http.Request) {
	auth, ok := s.authenticate(w, r)
	if !ok {
		return
	}
	var input struct {
		RootID string `json:"root_id"`
		Path   string `json:"path"`
	}
	if !decode(w, r, &input) {
		return
	}
	if _, err := files.Path(input.Path, false); err != nil || s.invalidMountPath(input.RootID, input.Path) || strings.ContainsAny(path.Base(input.Path), "\r\n") {
		fail(w, r, "invalid_path")
		return
	}
	definition, exists := s.definition(input.RootID)
	if !exists || definition.ReadOnly || auth.principal.Kind == "worker" || !permitted(auth.principal, input.RootID, "upload") {
		fail(w, r, "permission_denied")
		return
	}
	unlock, err := s.rootSlot(r.Context(), input.RootID)
	if err != nil {
		fail(w, r, files.Code(err))
		return
	}
	defer unlock()
	root, release, err := s.openRoot(r.Context(), auth.principal, input.RootID)
	if err != nil {
		fail(w, r, files.Code(err))
		return
	}
	defer release()
	if err = root.Check(path.Dir(input.Path)); err == nil {
		err = root.FS.Mkdir(input.Path, 0755)
	}
	if err != nil {
		fail(w, r, files.Code(err))
		return
	}
	if err = root.SyncDirectory(path.Dir(input.Path)); err != nil {
		fail(w, r, files.Code(err))
		return
	}
	info, err := root.Stat(input.Path)
	if err != nil {
		fail(w, r, files.Code(err))
		return
	}
	send(w, http.StatusCreated, info)
}
