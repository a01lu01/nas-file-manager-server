package smb2

import (
	"errors"
	"os"

	"github.com/cloudsoda/go-smb2/internal/smb2"
)

// OpenFileNoFollow keeps reparse points visible to the caller and permits
// independent NAS rename/delete operations while a read handle is open.
func (fs *Share) OpenFileNoFollow(name string, flag int, perm os.FileMode) (*File, error) {
	name = normPath(name)
	if err := validatePath("open", name, false); err != nil {
		return nil, err
	}
	access := uint32(smb2.GENERIC_READ)
	if flag&os.O_RDWR != 0 {
		access |= smb2.GENERIC_WRITE
	} else if flag&os.O_WRONLY != 0 {
		access = smb2.GENERIC_WRITE
	}
	disposition := uint32(smb2.FILE_OPEN)
	switch {
	case flag&(os.O_CREATE|os.O_EXCL) == os.O_CREATE|os.O_EXCL:
		disposition = smb2.FILE_CREATE
	case flag&(os.O_CREATE|os.O_TRUNC) == os.O_CREATE|os.O_TRUNC:
		disposition = smb2.FILE_OVERWRITE_IF
	case flag&os.O_CREATE != 0:
		disposition = smb2.FILE_OPEN_IF
	case flag&os.O_TRUNC != 0:
		disposition = smb2.FILE_OVERWRITE
	}
	if flag&os.O_CREATE != 0 {
		access |= smb2.GENERIC_WRITE
	}
	// The caller verifies FileAllInformation on this exact handle. Write-only
	// handles also need EA read access for that metadata query.
	access |= smb2.FILE_READ_ATTRIBUTES | smb2.FILE_READ_EA
	request := &smb2.CreateRequest{
		ImpersonationLevel: smb2.Impersonation,
		DesiredAccess:      access, FileAttributes: smb2.FILE_ATTRIBUTE_NORMAL,
		ShareAccess:       smb2.FILE_SHARE_READ | smb2.FILE_SHARE_WRITE | smb2.FILE_SHARE_DELETE,
		CreateDisposition: disposition, CreateOptions: smb2.FILE_OPEN_REPARSE_POINT,
		Mapping: fs.mapping,
	}
	file, err := fs.createFile(name, request, false)
	if err != nil {
		return nil, &os.PathError{Op: "open", Path: name, Err: err}
	}
	return file, nil
}

// OpenMetadata obtains file identity without requesting file contents.
func (fs *Share) OpenMetadata(name string, deleteAccess bool) (*File, error) {
	name = normPath(name)
	if err := validatePath("metadata", name, false); err != nil {
		return nil, err
	}
	access := uint32(smb2.FILE_READ_ATTRIBUTES | smb2.READ_CONTROL)
	if deleteAccess {
		access |= smb2.DELETE
	}
	request := &smb2.CreateRequest{
		ImpersonationLevel: smb2.Impersonation, DesiredAccess: access,
		FileAttributes:    smb2.FILE_ATTRIBUTE_NORMAL,
		ShareAccess:       smb2.FILE_SHARE_READ | smb2.FILE_SHARE_WRITE | smb2.FILE_SHARE_DELETE,
		CreateDisposition: smb2.FILE_OPEN, CreateOptions: smb2.FILE_OPEN_REPARSE_POINT,
		Mapping: fs.mapping,
	}
	return fs.createFile(name, request, false)
}

// OpenControl obtains the permissions granted on an existing task object.
// It never creates an object or changes attributes on an access failure.
func (fs *Share) OpenControl(name string, excludeWriters bool) (*File, error) {
	name = normPath(name)
	if err := validatePath("control", name, false); err != nil {
		return nil, err
	}
	shareAccess := uint32(smb2.FILE_SHARE_READ | smb2.FILE_SHARE_WRITE | smb2.FILE_SHARE_DELETE)
	if excludeWriters {
		shareAccess &^= smb2.FILE_SHARE_WRITE
	}
	return fs.createFile(name, &smb2.CreateRequest{
		ImpersonationLevel: smb2.Impersonation, DesiredAccess: smb2.MAXIMUM_ALLOWED,
		FileAttributes:    smb2.FILE_ATTRIBUTE_NORMAL,
		ShareAccess:       shareAccess,
		CreateDisposition: smb2.FILE_OPEN, CreateOptions: smb2.FILE_OPEN_REPARSE_POINT, Mapping: fs.mapping,
	}, false)
}

// MkdirHandle returns the actual newly-created directory handle so that its
// owner and DACL can be established before any task data is written.
func (fs *Share) MkdirHandle(name string) (*File, error) {
	name = normPath(name)
	if err := validatePath("mkdir", name, false); err != nil {
		return nil, err
	}
	request := &smb2.CreateRequest{
		ImpersonationLevel: smb2.Impersonation, DesiredAccess: smb2.MAXIMUM_ALLOWED,
		FileAttributes:    smb2.FILE_ATTRIBUTE_DIRECTORY,
		ShareAccess:       smb2.FILE_SHARE_READ | smb2.FILE_SHARE_WRITE | smb2.FILE_SHARE_DELETE,
		CreateDisposition: smb2.FILE_CREATE,
		CreateOptions:     smb2.FILE_DIRECTORY_FILE | smb2.FILE_OPEN_REPARSE_POINT,
		Mapping:           fs.mapping,
	}
	return fs.createFile(name, request, false)
}

// RenameNoReplace sends the no-replace flag on the already opened source.
func (f *File) RenameNoReplace(target string) error {
	target = normPath(target)
	if err := validatePath("rename", target, false); err != nil {
		return err
	}
	return f.setInfo(&smb2.SetInfoRequest{
		FileInfoClass: smb2.FileRenameInformation,
		Input: &smb2.FileRenameInformationType2Encoder{
			ReplaceIfExists: 0, RootDirectory: 0, FileName: target, Mapping: f.fs.mapping,
		},
	})
}

// RemoveNoAttributeChange applies deletion to this exact handle.
func (f *File) RemoveNoAttributeChange() error { return f.remove() }

// ResolvedName reports the name returned by the server for this open object.
func (f *File) ResolvedName() (string, error) {
	for _, class := range []uint8{smb2.FileNormalizedNameInformation, smb2.FileNameInformation} {
		data, err := f.queryInfo(&smb2.QueryInfoRequest{
			InfoType: smb2.SMB2_0_INFO_FILE, FileInfoClass: class,
			OutputBufferLength: uint32(f.maxTransactSize()),
		})
		if err != nil {
			var response *ResponseError
			if errors.As(err, &response) && (response.Code == 0xc0000003 || response.Code == 0xc000000d || response.Code == 0xc00000bb) {
				continue
			}
			return "", err
		}
		name := smb2.FileNameInformationDecoder(data)
		if name.IsInvalid() {
			return "", &InvalidResponseError{"invalid resolved name"}
		}
		return name.FileName(f.fs.mapping), nil
	}
	return "", &InternalError{"resolved object names are unavailable"}
}
