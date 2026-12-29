package main

import (
	"os"
	"path/filepath"
	"strings"
)

// No arbitrary paths from the archive. Keep the Start menu, uninstaller,
// registry, user settings and extra files outside this list untouched.
var windowsFiles = []string{
	"nfm-media-worker.exe", "ffmpeg.exe", "ffprobe.exe",
	"resources/sidecar-checksums.json", "_up_/THIRD_PARTY_LICENSES.md", "nfm-media-worker-desktop.exe",
}

func backupWindows(u *preparedUpdate) error {
	for _, name := range windowsFiles {
		old := filepath.Join(filepath.Dir(u.Exe), name)
		real, err := filepath.EvalSymlinks(old)
		if err != nil || !strings.EqualFold(filepath.Clean(real), filepath.Clean(old)) {
			return fault("update_storage")
		}
		bak := u.file("previous/" + name)
		if err = os.MkdirAll(filepath.Dir(bak), 0700); err != nil {
			return err
		}
		if err = os.Link(old, bak); err != nil {
			return fault("update_storage")
		}
	}
	return nil
}
