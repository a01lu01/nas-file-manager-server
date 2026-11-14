package server

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
	"testing"

	"github.com/a01lu01/nas-file-manager-server/internal/config"
	"github.com/a01lu01/nas-file-manager-server/internal/files"
	"github.com/a01lu01/nas-file-manager-server/internal/store"
	"github.com/cloudsoda/sddl"
)

type protocolSecurityFS struct {
	files.FileSystem
	acl         []byte
	restores    int
	failRestore int
	protected   []bool
}

// Registration must use a bounded read even if a NAS client changes a probe.
// The production filesystem's ReadFile reads an entire file into memory.
func (f *protocolSecurityFS) ReadFile(string) ([]byte, error) {
	return nil, errors.New("unbounded_probe_read")
}

func (f *protocolSecurityFS) SecuritySnapshot(string) ([]byte, error)             { return f.acl, nil }
func (f *protocolSecurityFS) ProtectUploadNamespace(string, string, string) error { return nil }
func (f *protocolSecurityFS) OpenSecurityControl(name string) (files.SecurityControl, error) {
	file, err := f.Open(name)
	if err != nil {
		return nil, err
	}
	return &protocolSecurityHandle{file, f}, nil
}

type protocolSecurityHandle struct {
	files.File
	owner *protocolSecurityFS
}

func (h *protocolSecurityHandle) Info() (files.Info, error) {
	info, err := h.Stat()
	if err != nil {
		return files.Info{}, err
	}
	return files.Describe(info), nil
}
func (h *protocolSecurityHandle) RestoreACL(_ []byte, protected bool) error {
	h.owner.restores++
	h.owner.protected = append(h.owner.protected, protected)
	if h.owner.failRestore == h.owner.restores {
		return fs.ErrPermission
	}
	return nil
}

func protocolFixture(t *testing.T, events ...config.UploadEvents) (*fixture, *files.Root, *files.Root, *protocolSecurityFS, store.ProtocolUpload) {
	t.Helper()
	f := newFixture(t, events...)
	local := f.app.roots["test"]
	descriptor, err := sddl.FromString("O:S-1-5-21-1-2-3-1470D:(A;;FR;;;S-1-5-21-1-2-3-1470)")
	if err != nil {
		t.Fatal(err)
	}
	driver := &protocolSecurityFS{FileSystem: local.FS, acl: descriptor.Binary()}
	remote := &files.Root{FS: driver, Revision: "remote-root", Remote: true}
	parent, _ := local.Stat(".")
	id := store.ID()
	u := store.ProtocolUpload{ID: id, Owner: "oa", RootID: "test", Protocol: "smb", Path: "电影.mp4", ExpectedSize: 3, UID: uint32(os.Getuid()), RootRevision: remote.Revision, LocalRevision: local.Revision, ParentIdentity: parent.Identity, Namespace: files.UploadPrefix + id}
	u, _, err = f.app.store.RegisterProtocolUpload(context.Background(), u, "protocol-"+id, "fingerprint", 128)
	if err != nil {
		t.Fatal(err)
	}
	if err = f.app.prepareProtocolNamespace(remote, local, &u); err != nil {
		t.Fatal(err)
	}
	u.State = "registered"
	if err = f.app.persistProtocol(&u); err != nil {
		t.Fatal(err)
	}
	return f, local, remote, driver, u
}

func writeProtocolData(t *testing.T, root *files.Root, u store.ProtocolUpload, data string) {
	t.Helper()
	if err := root.FS.WriteFile(path.Join(u.Namespace, protocolPayload), []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
}

func TestProtocolUploadCommitKeepsExistingTargetAndRestoresACL(t *testing.T) {
	f, local, remote, driver, u := protocolFixture(t)
	local.FS.WriteFile(u.Path, []byte("kept"), 0600)
	writeProtocolData(t, local, u, "abc")
	if err := f.app.commitProtocol(context.Background(), &u, local, remote, func() bool { return true }); err != nil {
		t.Fatal(err)
	}
	if u.State != "completed" || !u.ACLRestored || u.FinalPath != "电影 (1).mp4" {
		t.Fatal(u.State, u.FinalPath)
	}
	if data, _ := local.FS.ReadFile(u.Path); string(data) != "kept" {
		t.Fatal("overwrote existing target")
	}
	if data, _ := local.FS.ReadFile(u.FinalPath); string(data) != "abc" {
		t.Fatal("wrong output")
	}
	if len(driver.protected) != 2 || !driver.protected[0] || driver.protected[1] {
		t.Fatal(driver.protected)
	}
	if _, err := local.FS.Lstat(u.StagedNamespace); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("workspace retained", err)
	}
	view, _ := f.app.store.GetProtocolUpload(context.Background(), u.ID, u.Owner)
	if view.State != "completed" || view.ProbePath != "" {
		t.Fatal(view.State, view.ProbePath)
	}
}

func TestProtocolPublicationACLFailureCanBeVerifiedAfterRestart(t *testing.T) {
	f, local, remote, driver, u := protocolFixture(t)
	writeProtocolData(t, local, u, "abc")
	driver.failRestore = 2
	if err := f.app.commitProtocol(context.Background(), &u, local, remote, func() bool { return true }); !errors.Is(err, fs.ErrPermission) {
		t.Fatal(err)
	}
	u, err := f.app.store.GetProtocolUpload(context.Background(), u.ID, u.Owner)
	if err != nil || u.State != "committing" {
		t.Fatal(u.State, err)
	}
	if err = f.app.cleanupProtocol(&u, local); !errors.Is(err, files.ErrOutcomeUncertain) {
		t.Fatal("cancellation removed published output", err)
	}
	driver.failRestore = 0
	if err = f.app.commitProtocol(context.Background(), &u, local, remote, func() bool { return true }); err != nil {
		t.Fatal(err)
	}
	if u.State != "completed" || !u.ACLRestored {
		t.Fatal(u.State)
	}
	if data, _ := local.FS.ReadFile(u.FinalPath); string(data) != "abc" {
		t.Fatal("lost output")
	}
}

func TestProtocolPrivateStageFailureCanResume(t *testing.T) {
	f, local, remote, driver, u := protocolFixture(t)
	writeProtocolData(t, local, u, "abc")
	driver.failRestore = 1
	if err := f.app.commitProtocol(context.Background(), &u, local, remote, func() bool { return true }); err == nil {
		t.Fatal("accepted failed ACL")
	}
	if err := checkNamespace(local, u.StagedNamespace, u); err != nil {
		t.Fatal(err)
	}
	driver.failRestore = 0
	if err := f.app.commitProtocol(context.Background(), &u, local, remote, func() bool { return true }); err != nil {
		t.Fatal(err)
	}
	if u.State != "completed" {
		t.Fatal(u.State)
	}
}

func TestProtocolRejectsIncompleteUnknownAndReplacedObjects(t *testing.T) {
	for _, kind := range []string{"incomplete", "symlink", "hardlink", "extra", "namespace", "revoked"} {
		t.Run(kind, func(t *testing.T) {
			f, local, remote, _, u := protocolFixture(t)
			writeProtocolData(t, local, u, "abc")
			name := path.Join(u.Namespace, protocolPayload)
			switch kind {
			case "incomplete":
				local.FS.WriteFile(name, []byte("a"), 0600)
			case "symlink":
				local.FS.Remove(name)
				os.WriteFile(filepath.Join(f.root, "kept"), []byte("abc"), 0600)
				os.Symlink("../kept", filepath.Join(f.root, name))
			case "hardlink":
				os.Link(filepath.Join(f.root, name), filepath.Join(f.root, "kept"))
			case "extra":
				local.FS.WriteFile(path.Join(u.Namespace, "unregistered.txt"), []byte("keep"), 0600)
			case "namespace":
				local.RenameExclusive(u.Namespace, u.Namespace+"-old")
				local.FS.Mkdir(u.Namespace, 0700)
				writeProtocolData(t, local, u, "abc")
			}
			err := f.app.commitProtocol(context.Background(), &u, local, remote, func() bool { return kind != "revoked" })
			if err == nil {
				t.Fatal("accepted", kind)
			}
			if _, err = local.FS.Lstat(u.Path); !errors.Is(err, os.ErrNotExist) {
				t.Fatal("published rejected input")
			}
			if kind != "incomplete" && kind != "revoked" {
				if err = f.app.cleanupProtocol(&u, local); err == nil {
					t.Fatal("deleted unverified object", kind)
				}
			}
		})
	}
}

func TestProtocolCancellationIsTaskScopedAndIdempotent(t *testing.T) {
	f, local, _, _, u := protocolFixture(t)
	writeProtocolData(t, local, u, "partial")
	local.FS.WriteFile("unrelated.uploading", []byte("keep"), 0600)
	if err := f.app.cleanupProtocol(&u, local); err != nil {
		t.Fatal(err)
	}
	if u.State != "cancelled" || u.CleanupError != "" {
		t.Fatal(u.State, u.CleanupError)
	}
	if _, err := local.FS.Lstat(u.Namespace); !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	if body, _ := local.FS.ReadFile("unrelated.uploading"); string(body) != "keep" {
		t.Fatal("unrelated upload changed")
	}
	// The handler returns terminal states without attempting cleanup again.
	view := protocolView(u, local)
	if view.State != "cancelled" || view.TemporaryPath != "" {
		t.Fatal(view)
	}
}

func TestProtocolRecordsArePrivateAndOwnerScoped(t *testing.T) {
	f, local, _, _, u := protocolFixture(t)
	status, body, _ := f.request("GET", "/api/v1/protocol-uploads", f.adminKey, "", nil)
	if status != 200 || strings.Contains(string(body), u.ID) {
		t.Fatal(status, string(body))
	}
	status, body, _ = f.request("POST", "/api/v1/protocol-uploads", f.key, `{"root_id":"test","path":"file","protocol":"smb","size_bytes":0}`, map[string]string{"Idempotency-Key": "protocol-api-key-denied"})
	if status != 403 {
		t.Fatal(status, string(body))
	}
	view := protocolView(u, local)
	if strings.Contains(view.TemporaryPath, ".nfm-internal") || view.TemporaryPath == "" {
		t.Fatal(view)
	}
}
