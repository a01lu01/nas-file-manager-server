package files

import (
	"encoding/binary"
	"os"
	"syscall"
)

type SecurityControl interface {
	Info() (Info, error)
	RestoreACL([]byte, bool) error
	Close() error
}

func (r *Root) SecuritySnapshot(name string) ([]byte, error) {
	remote, ok := r.FS.(interface{ SecuritySnapshot(string) ([]byte, error) })
	if !ok {
		return nil, ErrUnsupported
	}
	return remote.SecuritySnapshot(name)
}

func (r *Root) ProtectUploadNamespace(name, owner, service string) error {
	remote, ok := r.FS.(interface {
		ProtectUploadNamespace(string, string, string) error
	})
	if !ok {
		return ErrUnsupported
	}
	return remote.ProtectUploadNamespace(name, owner, service)
}

func (r *Root) OpenSecurityControl(name string) (SecurityControl, error) {
	remote, ok := r.FS.(interface {
		OpenSecurityControl(string) (SecurityControl, error)
	})
	if !ok {
		return nil, ErrUnsupported
	}
	return remote.OpenSecurityControl(name)
}

func SecurityOwner(value []byte) (string, error) { return descriptorOwner(value) }

func SecurityProtected(value []byte) (bool, error) {
	if _, err := descriptorACL(value); err != nil {
		return false, err
	}
	return binary.LittleEndian.Uint16(value[2:4])&0x1000 != 0, nil
}

func VerifyUnchangedACL(expected, actual []byte) error {
	protected, err := SecurityProtected(expected)
	if err != nil {
		return err
	}
	return verifyRestoredACL(expected, actual, protected)
}

func LocalOwnership(info os.FileInfo) (uint32, uint64, bool) {
	value, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return 0, 0, false
	}
	return value.Uid, uint64(value.Nlink), true
}
