package main

import (
	"fmt"
	"os"
	"path/filepath"
)

// No arbitrary paths from the archive. Keep the Start menu, uninstaller,
// registry, user settings and extra files outside this list untouched.
var windowsFiles = []string{
	"nfm-media-worker.exe", "ffmpeg.exe", "ffprobe.exe",
	"resources/sidecar-checksums.json", "_up_/THIRD_PARTY_LICENSES.md", "nfm-media-worker-desktop.exe",
}

func backupWindows(u *preparedUpdate) error {
	// A Windows profile can have a short (8.3) name in TEMP. Open the
	// installation root once instead of comparing path spellings. Back up
	// independent files since a volume may not support hard links.
	root, err := os.OpenRoot(filepath.Dir(u.Exe))
	if err != nil {
		return fmt.Errorf("open install root: %w", err)
	}
	defer root.Close()
	for _, name := range windowsFiles {
		if parent := filepath.Dir(name); parent != "." {
			info, err := root.Lstat(parent)
			if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
				return fmt.Errorf("unsafe parent for %s: %w", name, fault("update_storage"))
			}
		}
		bak := u.file("previous/" + name)
		if err = os.MkdirAll(filepath.Dir(bak), 0700); err != nil {
			return err
		}
		src, err := openRegular(root, name, os.O_RDONLY)
		if err != nil {
			return fmt.Errorf("read %s: %w", name, err)
		}
		err = copyNew(bak, src)
		src.Close()
		if err != nil {
			return fmt.Errorf("snapshot %s: %w", name, err)
		}
	}
	return nil
}
