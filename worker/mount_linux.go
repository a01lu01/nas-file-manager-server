//go:build linux

package main

import (
	"os"
	"path/filepath"
)

func verifyWorkMount(c settings, mount os.FileInfo) error {
	parent, err := os.Stat(filepath.Dir(c.Mount))
	if err != nil || (!c.Container && device(mount) == device(parent)) || (c.Container && !containerMount(c.Mount)) {
		return fault("work_mount_missing")
	}
	return nil
}

func invalidMountRoot(mount string) bool {
	return mount == "/"
}
