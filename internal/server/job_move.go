package server

import (
	"errors"
	"os"
	"path"
	"strings"

	"github.com/a01lu01/nas-file-manager-server/internal/files"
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
		return nil
	}
	if remainingErr == nil && remaining.Identity == source.Identity &&
		(errors.Is(err, os.ErrExist) || errors.Is(err, os.ErrPermission)) {
		x.result.Phase = "not_moved"
		return err
	}
	return files.ErrOutcomeUncertain
}
