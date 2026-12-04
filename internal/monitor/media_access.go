package monitor

import (
	"github.com/a01lu01/nas-file-manager-server/internal/files"
	"github.com/a01lu01/nas-file-manager-server/internal/store"
)

// OpenVersion is used only for processing scopes that explicitly authorize
// the monitored mount. It opens a regular file and verifies the retained
// observation both on the returned handle and at its current path.
func (c *Controller) OpenVersion(item store.MonitorCandidate) (files.File, error) {
	m, ok := c.roots[item.RootID]
	if !ok || m.state.Revision != item.Revision || !observablePath(item.Path) {
		return nil, files.ErrChanged
	}
	root, relative := m.mountFor(item.Path)
	if root == nil {
		return nil, files.ErrChanged
	}
	file, info, err := root.OpenRegular(relative)
	if err != nil {
		return nil, err
	}
	current, err := m.stat(item.Path)
	if err != nil || current.Identity != item.Identity || current.Version != item.Version ||
		info.Identity != item.Identity || info.Version != item.Version || info.Size != item.SizeBytes {
		file.Close()
		return nil, files.ErrChanged
	}
	return file, nil
}
