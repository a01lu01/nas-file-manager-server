package server

import (
	"errors"
	"os"
	"path"
	"strings"
	"time"

	"github.com/a01lu01/nas-file-manager-server/internal/config"
	"github.com/a01lu01/nas-file-manager-server/internal/files"
	"github.com/a01lu01/nas-file-manager-server/internal/store"
)

func validNativeMove(request jobRequest) bool {
	source := strings.ToLower(request.Source)
	parent := strings.ToLower(request.TargetParent)
	return source != strings.ToLower(path.Join(parent, request.TargetName)) &&
		parent != source && !strings.HasPrefix(parent, source+"/")
}

func (x *execution) move() error {
	if (!x.root.Remote && (x.server == nil || !x.server.isApplicationMount(x.request.RootID))) || !validNativeMove(x.request) {
		return files.ErrUnsupported
	}
	from := x.request.Source
	to := path.Join(x.request.TargetParent, x.request.TargetName)
	source, err := x.root.Stat(from)
	if err != nil {
		return err
	}
	if source.Identity == "" || source.Version != x.request.SourceVersion {
		return files.ErrChanged
	}
	parent, err := x.root.StatOutside(x.request.TargetParent, source.Identity)
	if err != nil {
		return err
	}
	if !parent.Directory || parent.Identity == "" {
		return files.ErrInvalidPath
	}
	active, err := x.server.activeLocationUpload(x.ctx, x.request.RootID, to)
	if err != nil {
		return err
	}
	if active {
		return files.ErrBusy
	}
	if err := x.check(); err != nil {
		return err
	}
	x.result = jobResult{Phase: "move_pending", SourceIdentity: source.Identity, TargetPath: to}
	if err := x.save(true); err != nil {
		return err
	}
	if !x.root.Remote {
		current, statErr := x.root.Stat(from)
		if statErr != nil || current.Version != source.Version || current.Identity != source.Identity {
			x.result.Phase = "not_moved"
			return files.ErrChanged
		}
	}
	err = x.root.RenameExpected(from, to, parent.Identity, source.Identity)
	target, targetErr := x.root.Stat(to)
	remaining, remainingErr := x.root.Stat(from)
	if targetErr == nil && target.Identity == source.Identity && errors.Is(remainingErr, os.ErrNotExist) {
		x.result.Phase = "verified"
		x.result.TargetIdentity = target.Identity
		x.result.Integrity = "same_object"
		x.job.ConfirmedItems = 1
		// A secondary index failure must not re-run a completed filesystem move.
		_ = x.server.store.MoveReferences(x.ctx, store.MonitorChange{Kind: "moved", RootID: x.request.RootID, Revision: x.root.Revision, Directory: source.Directory, OldPath: from, NewPath: to, DestinationIdentity: target.Identity, DestinationVersion: target.Version, ObservedMS: time.Now().UnixMilli()})
		if !x.root.Remote && !source.Directory && config.RecordingMediaType(from) != "" && config.RecordingMediaType(to) == config.RecordingMediaType(from) && source.Version == target.Version {
			x.followPublishedMove(from, to, target, parent)
		}
		return nil
	}
	if remainingErr == nil && remaining.Identity == source.Identity &&
		(errors.Is(err, os.ErrExist) || errors.Is(err, os.ErrPermission)) {
		x.result.Phase = "not_moved"
		return err
	}
	return files.ErrOutcomeUncertain
}

// OA mounts are on-demand and have no move events of their own. Only follow
// a proven same-object move. This is secondary to the already committed
// filesystem result and must never cause a second move.
func (x *execution) followPublishedMove(from, to string, target, parent files.Info) {
	s := x.server
	root := x.root.Config.ID
	if !s.isApplicationMount(root) || !s.monitor.OnDemand(root) || !visibleTreeItem(to) {
		return
	}
	state, ok := s.monitor.Status(root)
	if !ok {
		return
	}
	v, e := s.store.VideoForObject(x.ctx, root, state.Revision, target.Identity, target.Version)
	if errors.Is(e, store.ErrNotFound) {
		return
	}
	if e != nil {
		x.result.MappingNeedsReview = true
		return
	}
	a := v.Asset
	if v.PublishedAssetID == "" || a.Path != from || a.State != "tracked" || a.ReadRevision != x.root.Revision || !s.readBoundVideo(a) {
		return
	}
	current, e := x.root.Stat(to)
	if e != nil || current.Version != target.Version || current.Identity != target.Identity {
		x.result.MappingNeedsReview = true
		return
	}
	a.Path, a.Name = to, path.Base(to)
	a.ParentIdentity, a.ReadParentIdentity = parent.Identity, parent.Identity
	_, e = s.store.ConfirmVideoLocation(x.ctx, v, a, true)
	x.result.MappingNeedsReview = e != nil
}
