//go:build linux

package monitor

import (
	"bytes"
	"encoding/binary"
	"io"
	"unsafe"

	"github.com/a01lu01/nas-file-manager-server/internal/files"
	"golang.org/x/sys/unix"
)

const getdentsBufferSize = 65536

type dirEntryHint struct {
	name    string
	isDir   bool
	unknown bool
}

func readDirectoryHints(file files.File, buf []byte) ([]dirEntryHint, bool, error) {
	fdProvider, ok := file.(interface{ Fd() uintptr })
	if !ok {
		return nil, false, nil
	}
	n, err := unix.Getdents(int(fdProvider.Fd()), buf)
	if err != nil {
		return nil, true, err
	}
	if n == 0 {
		return nil, true, io.EOF
	}
	return parseLinuxDirents(buf[:n]), true, nil
}

func parseLinuxDirents(raw []byte) []dirEntryHint {
	const (
		reclenOffset = int(unsafe.Offsetof(unix.Dirent{}.Reclen))
		typeOffset   = int(unsafe.Offsetof(unix.Dirent{}.Type))
		nameOffset   = int(unsafe.Offsetof(unix.Dirent{}.Name))
	)
	var hints []dirEntryHint
	for pos := 0; pos+nameOffset <= len(raw); {
		reclen := int(binary.NativeEndian.Uint16(raw[pos+reclenOffset:]))
		if reclen < nameOffset || pos+reclen > len(raw) {
			break
		}
		dType := raw[pos+typeOffset]
		nameField := raw[pos+nameOffset : pos+reclen]
		pos += reclen

		if dType != unix.DT_DIR && dType != unix.DT_UNKNOWN {
			continue
		}
		if nul := bytes.IndexByte(nameField, 0); nul >= 0 {
			nameField = nameField[:nul]
		}
		if len(nameField) == 0 || (len(nameField) == 1 && nameField[0] == '.') || (len(nameField) == 2 && nameField[0] == '.' && nameField[1] == '.') {
			continue
		}
		hints = append(hints, dirEntryHint{
			name:    string(nameField),
			isDir:   dType == unix.DT_DIR,
			unknown: dType == unix.DT_UNKNOWN,
		})
	}
	return hints
}
