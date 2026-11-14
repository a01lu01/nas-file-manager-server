package files

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"os"
	"path"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/a01lu01/nas-file-manager-server/internal/config"
	smb "github.com/cloudsoda/go-smb2"
	"github.com/cloudsoda/sddl"
)

type SMBTransport struct {
	Share       *smb.Share
	Connection  net.Conn
	Context     context.Context
	OpenContext context.Context
	Namespace   string
	Poison      func()
}

type smbFS struct {
	transport SMBTransport
	prefix    string
	resolved  string
	mutex     sync.Mutex
}

type smbInfo struct {
	os.FileInfo
	object string
}

func (i smbInfo) Sys() any               { return i }
func (i smbInfo) ObjectIdentity() string { return i.object }

type smbFile struct {
	file *smb.File
	root *smbFS
}

type smbSecurityControl struct {
	file *smb.File
	root *smbFS
}

func (d *smbFS) SecuritySnapshot(name string) (value []byte, err error) {
	err = d.run(func() error {
		file, err := d.transport.Share.OpenMetadata(d.remotePath(name), false)
		if err != nil {
			return err
		}
		defer file.Close()
		if _, err = d.verify(file); err != nil {
			return err
		}
		value, err = file.SecurityInfoRaw(smb.OwnerSecurityInformation | smb.GroupSecurityInformation | smb.DACLSecurityInformation)
		if err != nil {
			return err
		}
		if len(value) > 64<<10 {
			return ErrUnsupported
		}
		if _, err = sddl.FromBinary(value); err != nil {
			return ErrUnsupported
		}
		return nil
	})
	return
}

func (d *smbFS) ProtectUploadNamespace(name, owner, service string) error {
	return d.run(func() error {
		file, err := d.transport.Share.OpenControl(d.remotePath(name), false)
		if err != nil {
			return err
		}
		defer file.Close()
		info, err := d.verify(file)
		if err != nil {
			return err
		}
		if !info.IsDir() {
			return ErrUnsupported
		}
		before, err := file.SecurityInfoRaw(smb.OwnerSecurityInformation | smb.DACLSecurityInformation)
		if err != nil {
			return err
		}
		actual, err := descriptorOwner(before)
		if err != nil || actual != owner {
			return ErrChanged
		}
		text := "D:P(A;OICI;FA;;;" + owner + ")"
		if service != owner {
			text += "(A;OICI;FA;;;" + service + ")"
		}
		descriptor, err := sddl.FromString(text)
		if err != nil {
			return err
		}
		if err = file.SetSecurityInfo(smb.DACLSecurityInformation|smb.SecurityInformationRequestFlags(0x80000000), descriptor); err != nil {
			return err
		}
		after, err := file.SecurityInfoRaw(smb.OwnerSecurityInformation | smb.DACLSecurityInformation)
		if err != nil {
			return err
		}
		return validateUploadDescriptor(after, owner, service)
	})
}

func validateUploadDescriptor(value []byte, owner, service string) error {
	actual, err := descriptorOwner(value)
	if err != nil || actual != owner || binary.LittleEndian.Uint16(value[2:4])&0x9004 != 0x9004 {
		return ErrPrivatePermissions
	}
	offset := int(binary.LittleEndian.Uint32(value[16:20]))
	if offset < 20 || offset+8 > len(value) {
		return ErrPrivatePermissions
	}
	end := offset + int(binary.LittleEndian.Uint16(value[offset+2:offset+4]))
	count := int(binary.LittleEndian.Uint16(value[offset+4 : offset+6]))
	if end < offset+8 || end > len(value) || count < 1 || count > 16 {
		return ErrPrivatePermissions
	}
	allowed := map[string]bool{owner: false, service: false}
	position := offset + 8
	for range count {
		if position+8 > end {
			return ErrPrivatePermissions
		}
		size := int(binary.LittleEndian.Uint16(value[position+2 : position+4]))
		if size < 16 || position+size > end || value[position] != 0 {
			return ErrPrivatePermissions
		}
		sid, _, err := descriptorSID(value[:position+size], position+8)
		if err != nil {
			return err
		}
		if _, ok := allowed[sid]; !ok && sid != "S-1-5-18" {
			return ErrPrivatePermissions
		}
		if binary.LittleEndian.Uint32(value[position+4:position+8])&0x1f01ff == 0x1f01ff && value[position+1]&3 == 3 {
			allowed[sid] = true
		}
		position += size
	}
	if !allowed[owner] || !allowed[service] {
		return ErrPrivatePermissions
	}
	return nil
}

func (d *smbFS) OpenSecurityControl(name string) (SecurityControl, error) {
	var opened *smb.File
	err := d.run(func() error {
		file, err := d.transport.Share.OpenControl(d.remotePath(name), true)
		if err != nil {
			return err
		}
		info, err := d.verify(file)
		if err != nil || !info.Mode().IsRegular() {
			file.Close()
			if err != nil {
				return err
			}
			return ErrUnsupported
		}
		opened = file
		return nil
	})
	if err != nil {
		return nil, err
	}
	return &smbSecurityControl{opened, d}, nil
}

func (c *smbSecurityControl) Info() (info Info, err error) {
	err = c.root.run(func() error {
		raw, err := c.root.verify(c.file)
		if err == nil {
			info = Describe(raw)
		}
		return err
	})
	return
}

func (c *smbSecurityControl) RestoreACL(raw []byte, protected bool) error {
	return c.root.run(func() error {
		if _, err := c.root.verify(c.file); err != nil {
			return err
		}
		descriptor, err := uploadRestoreDescriptor(raw, protected)
		if err != nil {
			return ErrUnsupported
		}
		flag := smb.SecurityInformationRequestFlags(0x20000000)
		if protected {
			flag = smb.SecurityInformationRequestFlags(0x80000000)
		}
		if err = mutationOutcome(c.file.SetSecurityInfo(smb.DACLSecurityInformation|flag, descriptor)); err != nil {
			return err
		}
		after, err := c.file.SecurityInfoRaw(smb.OwnerSecurityInformation | smb.DACLSecurityInformation)
		if err != nil {
			return err
		}
		return verifyRestoredACL(raw, after, protected)
	})
}

func uploadRestoreDescriptor(raw []byte, protected bool) (*sddl.SecurityDescriptor, error) {
	if _, err := descriptorACL(raw); err != nil {
		return nil, err
	}
	value := bytes.Clone(raw)
	control := binary.LittleEndian.Uint16(value[2:4]) &^ uint16(0x1000)
	if protected {
		control |= 0x1000
		// In the private directory these are the destination's effective ACEs.
		// Encoding them as explicit prevents the server replacing them with the
		// temporary directory's inherited policy while applying the descriptor.
		offset := int(binary.LittleEndian.Uint32(value[16:20]))
		count := int(binary.LittleEndian.Uint16(value[offset+4 : offset+6]))
		position := offset + 8
		for range count {
			value[position+1] &^= 0x10
			position += int(binary.LittleEndian.Uint16(value[position+2 : position+4]))
		}
	}
	binary.LittleEndian.PutUint16(value[2:4], control)
	return sddl.FromBinary(value)
}

func (c *smbSecurityControl) Close() error { return c.root.run(c.file.Close) }

// The server may mark inherited ACEs differently after a move. Access masks,
// principals, ordering and every other flag must still match the template.
func descriptorACL(value []byte) ([]byte, error) {
	if len(value) < 20 || binary.LittleEndian.Uint16(value[2:4])&0x8004 != 0x8004 {
		return nil, ErrPrivatePermissions
	}
	offset := int(binary.LittleEndian.Uint32(value[16:20]))
	if offset < 20 || offset+8 > len(value) {
		return nil, ErrPrivatePermissions
	}
	size := int(binary.LittleEndian.Uint16(value[offset+2 : offset+4]))
	if size < 8 || offset+size > len(value) {
		return nil, ErrPrivatePermissions
	}
	count := int(binary.LittleEndian.Uint16(value[offset+4 : offset+6]))
	result := append([]byte(nil), value[offset:offset+size]...)
	position := 8
	for range count {
		if position+4 > len(result) {
			return nil, ErrPrivatePermissions
		}
		length := int(binary.LittleEndian.Uint16(result[position+2 : position+4]))
		if length < 4 || position+length > len(result) {
			return nil, ErrPrivatePermissions
		}
		result[position+1] &^= 0x10
		position += length
	}
	return result[:position], nil
}

func verifyRestoredACL(expected, actual []byte, protected bool) error {
	owner, err := descriptorOwner(expected)
	if err != nil {
		return err
	}
	after, err := descriptorOwner(actual)
	if err != nil || owner != after {
		return ErrPrivatePermissions
	}
	if (binary.LittleEndian.Uint16(actual[2:4])&0x1000 != 0) != protected {
		return ErrPrivatePermissions
	}
	want, err := descriptorACL(expected)
	if err != nil {
		return err
	}
	got, err := descriptorACL(actual)
	if err != nil {
		return err
	}
	if !bytes.Equal(want, got) {
		return ErrPrivatePermissions
	}
	return nil
}

func OpenSMB(c config.Root, transport SMBTransport) (*Root, error) {
	if c.SMB == nil {
		return nil, ErrUnsupported
	}
	driver := &smbFS{transport: transport, prefix: c.SMB.Prefix}
	if transport.OpenContext != nil {
		driver.transport.Context = transport.OpenContext
	}
	var info os.FileInfo
	err := driver.run(func() error {
		file, err := transport.Share.OpenMetadata(driver.remotePath("."), false)
		if err != nil {
			return err
		}
		defer file.Close()
		raw, err := file.Stat()
		if err != nil {
			return err
		}
		if !raw.IsDir() || raw.Mode()&os.ModeSymlink != 0 {
			return ErrUnsupported
		}
		resolved, err := file.ResolvedName()
		if err != nil {
			return err
		}
		driver.resolved = cleanResolved(resolved)
		info, err = driver.describe(raw)
		return err
	})
	if err != nil {
		return nil, err
	}
	driver.transport.Context = transport.Context
	revision := sha256.Sum256([]byte("nas_smb\x00" + transport.Namespace + "\x00" + c.SMB.Share + "\x00" + c.SMB.Prefix + "\x00" + identity(info)))
	return &Root{Config: c, FS: driver, Revision: hex.EncodeToString(revision[:]), Remote: true}, nil
}

func cleanResolved(value string) string {
	return strings.TrimSuffix(path.Clean("/"+strings.ReplaceAll(value, "\\", "/")), "/")
}

func (d *smbFS) remotePath(name string) string {
	return path.Join(d.prefix, name)
}

func (d *smbFS) run(operation func() error) error {
	d.mutex.Lock()
	defer d.mutex.Unlock()
	if err := d.transport.Context.Err(); err != nil {
		return err
	}
	deadline := time.Now().Add(25 * time.Second)
	if limit, ok := d.transport.Context.Deadline(); ok && limit.Before(deadline) {
		deadline = limit
	}
	if err := d.transport.Connection.SetDeadline(deadline); err != nil {
		return err
	}
	err := operation()
	d.transport.Connection.SetDeadline(time.Time{})
	if d.transport.Context.Err() != nil {
		if errors.Is(err, ErrOutcomeUncertain) {
			return fmt.Errorf("%w: %w", ErrOutcomeUncertain, d.transport.Context.Err())
		}
		return d.transport.Context.Err()
	}
	var network net.Error
	var transport *smb.TransportError
	var invalid *smb.InvalidResponseError
	var response *smb.ResponseError
	broken := errors.As(err, &network) || errors.As(err, &transport) || errors.As(err, &invalid)
	if errors.As(err, &response) {
		broken = broken || response.Code == 0xc0000203 || response.Code == 0xc000020c || response.Code == 0xc00000c9
	}
	if broken {
		if d.transport.Poison != nil {
			d.transport.Poison()
		}
	}
	return normalizeSMBError(err)
}

func normalizeSMBError(err error) error {
	var transport *smb.TransportError
	if errors.As(err, &transport) {
		return transport.Err
	}
	var response *smb.ResponseError
	if errors.As(err, &response) {
		switch response.Code {
		case 0xc0000022, 0xc0000061:
			return fs.ErrPermission
		case 0xc0000034, 0xc000003a, 0xc000000f:
			return fs.ErrNotExist
		case 0xc0000035:
			return fs.ErrExist
		case 0xc000007f:
			return syscall.ENOSPC
		case 0xc0000003, 0xc000000d, 0xc00000bb:
			return ErrUnsupported
		}
	}
	return err
}

func (d *smbFS) describe(info os.FileInfo) (os.FileInfo, error) {
	raw, ok := info.Sys().(*smb.FileStat)
	if !ok || raw.FileId == 0 {
		return nil, ErrUnsupported
	}
	return smbInfo{FileInfo: info, object: fmt.Sprintf("smb:%s:%016x", d.transport.Namespace, raw.FileId)}, nil
}

func (d *smbFS) verify(file *smb.File) (os.FileInfo, error) {
	resolved, err := file.ResolvedName()
	if err != nil {
		return nil, err
	}
	value := cleanResolved(resolved)
	if value != d.resolved && !strings.HasPrefix(value, d.resolved+"/") {
		return nil, ErrInvalidPath
	}
	info, err := file.Stat()
	if err != nil {
		return nil, err
	}
	return d.describe(info)
}

func (d *smbFS) Open(name string) (File, error) { return d.OpenFile(name, os.O_RDONLY, 0) }

func (d *smbFS) OpenFile(name string, flag int, mode os.FileMode) (File, error) {
	var opened *smb.File
	err := d.run(func() error {
		file, err := d.transport.Share.OpenFileNoFollow(d.remotePath(name), flag & ^os.O_TRUNC, mode)
		if err != nil {
			return err
		}
		if _, err = d.verify(file); err != nil {
			file.Close()
			return err
		}
		if flag&os.O_TRUNC != 0 {
			if err = file.Truncate(0); err != nil {
				file.Close()
				return err
			}
		}
		opened = file
		return nil
	})
	if err != nil {
		return nil, err
	}
	return &smbFile{file: opened, root: d}, nil
}

func (d *smbFS) Stat(name string) (os.FileInfo, error) { return d.Lstat(name) }
func (d *smbFS) Lstat(name string) (os.FileInfo, error) {
	var result os.FileInfo
	err := d.run(func() error {
		file, err := d.transport.Share.OpenMetadata(d.remotePath(name), false)
		if err != nil {
			return err
		}
		defer file.Close()
		result, err = d.verify(file)
		return err
	})
	return result, err
}

func (d *smbFS) Mkdir(name string, mode os.FileMode) error {
	return d.run(func() error {
		file, err := d.transport.Share.MkdirHandle(d.remotePath(name))
		if err != nil {
			return err
		}
		defer file.Close()
		_, err = d.verify(file)
		return err
	})
}

func (d *smbFS) Remove(name string) error {
	return d.RemoveExpected(name, nil)
}

func (d *smbFS) RemoveExpected(name string, expected os.FileInfo) error {
	return d.run(func() (err error) {
		file, err := d.transport.Share.OpenMetadata(d.remotePath(name), true)
		if err != nil {
			return err
		}
		defer func() {
			if closeErr := file.Close(); err == nil && closeErr != nil {
				err = mutationOutcome(closeErr)
			}
		}()
		actual, err := d.verify(file)
		if err != nil {
			return err
		}
		if expected != nil && (identity(actual) != identity(expected) || expected.Mode().IsRegular() && Describe(actual).Version != Describe(expected).Version) {
			return ErrChanged
		}
		return mutationOutcome(file.RemoveNoAttributeChange())
	})
}

func (d *smbFS) RenameNoReplace(source, target, expectedParent string) error {
	return d.RenameNoReplaceExpected(source, target, expectedParent, "")
}

func (d *smbFS) RenameNoReplaceExpected(source, target, expectedParent, expectedSource string) error {
	return d.run(func() error {
		parent, err := d.transport.Share.OpenMetadata(d.remotePath(path.Dir(target)), false)
		if err != nil {
			return err
		}
		parentInfo, err := d.verify(parent)
		parent.Close()
		if err != nil {
			return err
		}
		parentIdentity := identity(parentInfo)
		if expectedParent != "" && parentIdentity != expectedParent {
			return ErrChanged
		}
		file, err := d.transport.Share.OpenMetadata(d.remotePath(source), true)
		if err != nil {
			return err
		}
		defer file.Close()
		sourceInfo, err := d.verify(file)
		if err != nil {
			return err
		}
		if expectedSource != "" && identity(sourceInfo) != expectedSource {
			return ErrChanged
		}
		if err = mutationOutcome(file.RenameNoReplace(d.remotePath(target))); err != nil {
			return err
		}
		if _, err = d.verify(file); err != nil {
			return ErrChanged
		}
		currentParent, err := d.transport.Share.OpenMetadata(d.remotePath(path.Dir(target)), false)
		if err != nil {
			return ErrChanged
		}
		current, err := d.verify(currentParent)
		currentParent.Close()
		if err != nil || identity(current) != parentIdentity {
			return ErrChanged
		}
		return nil
	})
}

func mutationOutcome(err error) error {
	if err == nil {
		return nil
	}
	var response *smb.ResponseError
	if errors.As(err, &response) {
		return err
	}
	return fmt.Errorf("%w: %w", ErrOutcomeUncertain, err)
}

func (d *smbFS) SyncDirectory(name string) error {
	// SMB directory mutations are confirmed by the server response. File data
	// uses FLUSH on its own handle before publication.
	info, err := d.Lstat(name)
	if err == nil && !info.IsDir() {
		return ErrUnsupported
	}
	return err
}

func (d *smbFS) ReadFile(name string) ([]byte, error) {
	file, err := d.Open(name)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	return io.ReadAll(file)
}

func (d *smbFS) WriteFile(name string, value []byte, mode os.FileMode) error {
	file, err := d.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, mode)
	if err != nil {
		return err
	}
	defer file.Close()
	_, err = file.Write(value)
	return err
}

func (d *smbFS) Chmod(name string, mode os.FileMode) error { return ErrUnsupported }
func (d *smbFS) Close() error                              { return nil }

func (d *smbFS) PrepareInternal(kind, id, parent string) (string, error) {
	name := path.Join(parent, InternalDirectory+"-"+kind+"-"+id)
	if !generatedPrivateName(path.Base(name)) {
		return "", ErrInvalidPath
	}
	err := d.run(func() error {
		file, err := d.transport.Share.MkdirHandle(d.remotePath(name))
		if err != nil {
			return err
		}
		defer file.Close()
		if _, err = d.verify(file); err != nil {
			return err
		}
		raw, err := file.SecurityInfoRaw(smb.OwnerSecurityInformation | smb.DACLSecurityInformation)
		if err != nil {
			return err
		}
		owner, err := descriptorOwner(raw)
		if err != nil {
			return err
		}
		descriptor, err := sddl.FromString("D:P(A;OICI;FA;;;" + owner + ")")
		if err != nil {
			return err
		}
		if err = file.SetSecurityInfo(smb.DACLSecurityInformation|smb.SecurityInformationRequestFlags(0x80000000), descriptor); err != nil {
			return err
		}
		confirmed, err := file.SecurityInfoRaw(smb.OwnerSecurityInformation | smb.DACLSecurityInformation)
		if err != nil {
			return err
		}
		return validatePrivateDescriptor(confirmed, owner)
	})
	return name, err
}

func (d *smbFS) PrivateDirectory(name string) bool {
	err := d.run(func() error {
		file, err := d.transport.Share.OpenMetadata(d.remotePath(name), false)
		if err != nil {
			return err
		}
		defer file.Close()
		info, err := d.verify(file)
		if err != nil {
			return err
		}
		if !info.IsDir() {
			return ErrPrivatePermissions
		}
		raw, err := file.SecurityInfoRaw(smb.OwnerSecurityInformation | smb.DACLSecurityInformation)
		if err != nil {
			return err
		}
		owner, err := descriptorOwner(raw)
		if err != nil {
			return err
		}
		return validatePrivateDescriptor(raw, owner)
	})
	return err == nil
}

func descriptorSID(value []byte, offset int) (string, []byte, error) {
	if offset < 0 || offset+8 > len(value) || value[offset] != 1 {
		return "", nil, ErrPrivatePermissions
	}
	count := int(value[offset+1])
	length := 8 + count*4
	if count > 15 || offset+length > len(value) {
		return "", nil, ErrPrivatePermissions
	}
	var authority uint64
	for _, part := range value[offset+2 : offset+8] {
		authority = authority<<8 | uint64(part)
	}
	text := fmt.Sprintf("S-1-%d", authority)
	for index := 0; index < count; index++ {
		text += fmt.Sprintf("-%d", binary.LittleEndian.Uint32(value[offset+8+index*4:]))
	}
	return text, value[offset : offset+length], nil
}

func descriptorOwner(value []byte) (string, error) {
	if len(value) < 20 || int(binary.LittleEndian.Uint32(value[4:8])) < 20 {
		return "", ErrPrivatePermissions
	}
	owner, _, err := descriptorSID(value, int(binary.LittleEndian.Uint32(value[4:8])))
	return owner, err
}

func validatePrivateDescriptor(value []byte, expected string) error {
	owner, err := descriptorOwner(value)
	if err != nil || owner != expected || binary.LittleEndian.Uint16(value[2:4])&0x9004 != 0x9004 {
		return ErrPrivatePermissions
	}
	offset := int(binary.LittleEndian.Uint32(value[16:20]))
	if offset < 20 || offset+8 > len(value) {
		return ErrPrivatePermissions
	}
	count := int(binary.LittleEndian.Uint16(value[offset+4 : offset+6]))
	end := offset + int(binary.LittleEndian.Uint16(value[offset+2:offset+4]))
	if count < 1 || count > 16 || end < offset+8 || end > len(value) {
		return ErrPrivatePermissions
	}
	position := offset + 8
	ownerAllowed := false
	for range count {
		if position+8 > end {
			return ErrPrivatePermissions
		}
		size := int(binary.LittleEndian.Uint16(value[position+2 : position+4]))
		if size < 16 || position+size > end || value[position] != 0 {
			return ErrPrivatePermissions
		}
		sid, _, err := descriptorSID(value[:position+size], position+8)
		if err != nil || sid != owner && sid != "S-1-5-18" && sid != "S-1-3-4" {
			return ErrPrivatePermissions
		}
		if sid == owner && binary.LittleEndian.Uint32(value[position+4:position+8])&0x1f01ff == 0x1f01ff && value[position+1]&3 == 3 {
			ownerAllowed = true
		}
		position += size
	}
	if !ownerAllowed {
		return ErrPrivatePermissions
	}
	return nil
}

func (f *smbFile) Read(value []byte) (n int, err error) {
	err = f.root.run(func() error { n, err = f.file.Read(value); return err })
	return
}
func (f *smbFile) Write(value []byte) (n int, err error) {
	err = f.root.run(func() error { n, err = f.file.Write(value); return err })
	return
}
func (f *smbFile) Seek(offset int64, whence int) (value int64, err error) {
	err = f.root.run(func() error { value, err = f.file.Seek(offset, whence); return err })
	return
}
func (f *smbFile) Stat() (info os.FileInfo, err error) {
	err = f.root.run(func() error { info, err = f.root.verify(f.file); return err })
	return
}
func (f *smbFile) ReadDir(limit int) (entries []fs.DirEntry, err error) {
	err = f.root.run(func() error {
		values, readErr := f.file.Readdir(limit)
		for _, raw := range values {
			info, wrapErr := f.root.describe(raw)
			if wrapErr != nil {
				return wrapErr
			}
			entries = append(entries, fs.FileInfoToDirEntry(info))
		}
		return readErr
	})
	return
}
func (f *smbFile) Sync() error                  { return f.root.run(f.file.Sync) }
func (f *smbFile) Chmod(mode os.FileMode) error { return ErrUnsupported }
func (f *smbFile) Close() error                 { return f.root.run(f.file.Close) }

var _ FileSystem = (*smbFS)(nil)
var _ File = (*smbFile)(nil)
