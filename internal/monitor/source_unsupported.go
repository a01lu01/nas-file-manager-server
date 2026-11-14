//go:build !linux

package monitor

import "github.com/a01lu01/nas-file-manager-server/internal/files"

func newSource() (eventSource, error) { return nil, files.ErrUnsupported }
