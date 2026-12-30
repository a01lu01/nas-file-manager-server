//go:build !linux

package monitor

import "github.com/a01lu01/nas-file-manager-server/internal/files"

const getdentsBufferSize = 65536

type dirEntryHint struct {
	name    string
	isDir   bool
	unknown bool
}

func readDirectoryHints(file files.File, buf []byte) ([]dirEntryHint, bool, error) {
	return nil, false, nil
}
