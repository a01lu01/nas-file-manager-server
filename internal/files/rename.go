package files

import (
	"os"
	"path"
	"syscall"
)

func (r *Root) RenameExclusive(source, target string) error {
	return r.RenameExclusiveWithParent(source, target, "")
}

func (r *Root) RenameExclusiveWithParent(source, target, parentIdentity string) error {
	if r.Config.ReadOnly {
		return os.ErrPermission
	}
	if err := r.Check(path.Dir(source)); err != nil {
		return err
	}
	if err := r.Check(path.Dir(target)); err != nil {
		return err
	}
	from, err := r.FS.OpenFile(path.Dir(source), os.O_RDONLY|syscall.O_DIRECTORY|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return err
	}
	defer from.Close()
	to, err := r.FS.OpenFile(path.Dir(target), os.O_RDONLY|syscall.O_DIRECTORY|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return err
	}
	defer to.Close()
	if parentIdentity != "" {
		info, err := to.Stat()
		if err != nil {
			return err
		}
		if Describe(info).Identity != parentIdentity {
			return ErrChanged
		}
	}
	return renameExclusive(int(from.Fd()), path.Base(source), int(to.Fd()), path.Base(target))
}

func (r *Root) SyncDirectory(name string) error {
	directory, err := r.FS.OpenFile(name, os.O_RDONLY|syscall.O_DIRECTORY|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return err
	}
	defer directory.Close()
	return directory.Sync()
}
