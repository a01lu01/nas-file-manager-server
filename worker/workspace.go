package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

type workArea struct {
	desk            *deskGate
	policy          *policyStore
	parent          *workArea
	node            *nodeControl
	samples         sampler
	library         *profileLibrary
	board           *activityBoard
	imageMu         sync.Mutex
	sweepMu         sync.Mutex
	nextSweep       time.Time
	root            *os.Root
	lock            *os.File
	mount           os.FileInfo
	c               settings
	shared          *sharedScheduler
	slots           localSlots
	pairingMu       sync.Mutex
	pairingSource   string
	pairedServerURL string
	pairedInstance  string
	pairedAPI       *apiClient
	pairReady       chan struct{}
	pairOnce        sync.Once
	pairConsole     *mediaConsole
	pairProbe       func(context.Context, string, string, string) (*apiClient, string, error)
}

func openWorkArea(c settings) (*workArea, error) {
	mount, err := os.Lstat(c.Mount)
	if err != nil || !mount.IsDir() {
		return nil, fault("work_mount_missing")
	}
	if err := verifyWorkMount(c, mount); err != nil {
		return nil, err
	}
	directory, err := filepath.EvalSymlinks(c.Directory)
	if err != nil || directory != c.Directory {
		return nil, fault("workspace_unavailable")
	}
	root, err := os.OpenRoot(directory)
	if err != nil {
		return nil, fault("workspace_unavailable")
	}
	w := &workArea{root: root, mount: mount, c: c}
	info, err := root.Stat(".")
	if err != nil || !info.IsDir() || !w.sameMountDevice(info) || !private(info, 0o700) {
		root.Close()
		return nil, fault("workspace_permissions")
	}
	lock, err := openLockFile(root)
	if err != nil {
		root.Close()
		return nil, fault("workspace_unavailable")
	}
	if info, err := lock.Stat(); err != nil || !info.Mode().IsRegular() || !private(info, 0o600) {
		lock.Close()
		root.Close()
		return nil, fault("workspace_permissions")
	}
	if err := lockWorkFile(lock); err != nil {
		lock.Close()
		root.Close()
		return nil, fault("workspace_busy")
	}
	w.lock = lock
	w.library = loadLibrary(root, c)
	return w, nil
}

func (w *workArea) close() {
	w.lock.Close()
	w.root.Close()
}

func (w *workArea) free() (int64, error) {
	current, err := os.Stat(w.c.Mount)
	if err != nil || !os.SameFile(current, w.mount) {
		return 0, fault("work_mount_changed")
	}
	pathInfo, pathErr := os.Lstat(w.c.Directory)
	dirInfo, descriptorErr := w.root.Stat(".")
	if pathErr != nil || descriptorErr != nil || !os.SameFile(pathInfo, dirInfo) {
		return 0, fault("work_mount_changed")
	}
	return fsFreeBytes(w.lock, w.c.Directory)
}

func (w *workArea) used() (int64, error) {
	var size int64
	err := fs.WalkDir(w.root.FS(), ".", func(path string, entry fs.DirEntry, err error) error {
		// A concurrent slot may finish and retire its temporary image directory.
		if os.IsNotExist(err) && w.parallelSlots() && path != "." {
			return nil
		}
		if err != nil {
			return err
		}
		info, err := entry.Info()
		// A console flush or preset save can rename its root-level staging
		// file between ReadDir and Info even with a single processing slot.
		if os.IsNotExist(err) && (w.parallelSlots() || (strings.HasPrefix(path, ".write-") && hexToken(path[len(".write-"):], 24))) {
			return nil
		}
		if err != nil {
			return err
		}
		if !w.sameMountDevice(info) || (!info.IsDir() && !info.Mode().IsRegular()) {
			return fault("workspace_unexpected_file")
		}
		if !info.IsDir() {
			if info.Size() > w.c.Quota-size {
				return fault("workspace_quota")
			}
			size += info.Size()
		}
		return nil
	})
	return size, err
}

func (w *workArea) reserve(bytes, used int64) error {
	if bytes < 0 || used > w.c.Quota || bytes > w.c.Quota-used {
		return fault("workspace_quota")
	}
	free, err := w.free()
	if err != nil {
		return err
	}
	if free < w.c.FreeReserve || bytes > free-w.c.FreeReserve {
		return fault("work_disk_space")
	}
	return nil
}

func (w *workArea) attempt(task lease) (*os.Root, error) {
	if !task.valid() {
		return nil, fault("claim_invalid")
	}
	name := path.Join(task.Check.ID, task.AttemptID)
	if err := w.root.MkdirAll(name, 0o700); err != nil {
		return nil, err
	}
	dir, err := w.root.OpenRoot(name)
	if err != nil {
		return nil, err
	}
	info, err := dir.Stat(".")
	if err != nil || !private(info, 0o700) || !w.sameMountDevice(info) {
		dir.Close()
		return nil, fault("workspace_permissions")
	}
	return dir, nil
}

func readState(root *os.Root, name string, target any) (bool, error) {
	f, err := openRegular(root, name, os.O_RDONLY)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	defer f.Close()
	if err := decodeLimited(f, target); err != nil {
		return false, fault("checkpoint_invalid")
	}
	return true, nil
}

func writeState(root *os.Root, name string, value any) error {
	var random [12]byte
	if _, err := rand.Read(random[:]); err != nil {
		return err
	}
	temp := ".write-" + hex.EncodeToString(random[:])
	f, err := openRegular(root, temp, os.O_WRONLY|os.O_CREATE|os.O_EXCL)
	if err != nil {
		return err
	}
	defer root.Remove(temp)
	defer f.Close()
	encoder := json.NewEncoder(f)
	encoder.SetIndent("", "  ")
	if err = encoder.Encode(value); err != nil {
		return err
	}
	if err = f.Sync(); err != nil {
		return err
	}
	if err = f.Close(); err != nil {
		return err
	}
	if err := root.Rename(temp, name); err != nil {
		return err
	}
	return syncDir(root)
}
