package server

import (
	"strings"

	"github.com/a01lu01/nas-file-manager-server/internal/config"
	"github.com/a01lu01/nas-file-manager-server/internal/files"
	"github.com/a01lu01/nas-file-manager-server/internal/store"
)

// A read-only monitoring bind supplies events. Output is written through the
// signed-in user's SMB session, never through a privileged local mount.
func (s *Server) mediaWatch(root string) (watchStatus, bool) {
	for _, w := range s.storageWatches {
		if w.ResolvedID == root {
			return w, true
		}
	}
	return watchStatus{}, false
}

func (s *Server) mediaOperation(root, name, kind string) bool {
	if name != "" {
		if _, err := files.Path(name, false); err != nil || !sharePathAllowed(name) {
			return false
		}
	}
	w, ok := s.mediaWatch(root)
	if !ok {
		if kind == "heif" {
			return s.explicitMediaRoot(root)
		}
		return name == "" || s.mediaPathsAllowed(root, name)
	}
	if !w.MediaReadable || !w.Media || name != "" && w.MediaDirectory != "" && !strings.HasPrefix(name, w.MediaDirectory+"/") {
		return false
	}
	relative := strings.TrimPrefix(name, w.MediaDirectory+"/")
	var best config.MediaRule
	for _, rule := range w.MediaRules {
		if len(rule.Directory) > len(best.Directory) && len(relative) > len(rule.Directory) && relative[len(rule.Directory)] == '/' && strings.EqualFold(relative[:len(rule.Directory)], rule.Directory) {
			best = rule
		}
	}
	if kind == "heif" {
		return !w.DisableHEIF && !best.DisableHEIF
	}
	return !w.DisableEncoding && !best.DisableEncoding
}
func (s *Server) imageScope(d store.GalleryDerivative) bool {
	if d.Variant == store.HEIFExport {
		return s.mediaOperation(d.RootID, d.Path, "heif")
	}
	return s.explicitMediaRoot(d.RootID)
}
func (s *Server) mediaScopedWriter(user config.Principal, root string) bool {
	w, ok := s.mediaWatch(root)
	return ok && w.MediaReadable && user.Kind != "worker" && permitted(user, root, config.VideoManage)
}
