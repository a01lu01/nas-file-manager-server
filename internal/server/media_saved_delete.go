package server

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path"
	"strings"
	"time"

	"github.com/a01lu01/nas-file-manager-server/internal/config"
	"github.com/a01lu01/nas-file-manager-server/internal/files"
	"github.com/a01lu01/nas-file-manager-server/internal/store"
)

type savedDeletion struct {
	Source  string `json:"source"`
	Target  string `json:"target"`
	Size    int64  `json:"size_bytes"`
	Staged  int64  `json:"staged_bytes"`
	Attempt string `json:"attempt"`
	Proof   string `json:"proof"`
	Until   int64  `json:"expires_ms"`
	Deleted bool   `json:"deleted"`
	Pending bool   `json:"cleanup_pending"`
}

func (s *Server) deleteSavedOutput(w http.ResponseWriter, r *http.Request) {
	commit := r.Method == http.MethodPost
	var in struct {
		Root    string `json:"root_id"`
		Attempt string `json:"attempt"`
		Proof   string `json:"proof"`
		Until   int64  `json:"expires_ms"`
		Confirm bool   `json:"confirm"`
	}
	if commit {
		if !decode(w, r, &in) {
			return
		}
		if !in.Confirm || !validVideoToken(in.Proof, 64) || !validVideoToken(in.Attempt, 32) {
			fail(w, r, "invalid_request")
			return
		}
	} else {
		in.Root = r.URL.Query().Get("root")
	}
	auth, _, ok := s.mediaManagerAccess(w, r, in.Root)
	if !ok {
		return
	}
	if !s.settingsAllowed(auth) || !s.active(auth, in.Root, "delete") {
		fail(w, r, "permission_denied")
		return
	}
	ctx, done := context.WithTimeout(r.Context(), 5*time.Minute)
	defer done()
	id := r.PathValue("id")
	c, err := s.store.MediaReviewCheck(ctx, in.Root, id, auth.principal.ID)
	if err != nil {
		mediaCheckFailure(w, r, err)
		return
	}
	if !reviewableEncoding(c) || c.Report.Outcome != "decoded" && c.Report.Outcome != "needs_review" {
		fail(w, r, "media_output_not_ready")
		return
	}
	unlock, err := s.uploadLocks.acquire(ctx, "media-output-"+(mediaOutputAccess{check: c}).name())
	if err != nil {
		fail(w, r, "timeout")
		return
	}
	defer unlock()
	job, err := s.store.SavedMediaJob(ctx, in.Root, id)
	args, target, valid := mediaPlacementReceipt(job)
	evidence := c.Report.Evidence.Candidate
	if err != nil || !valid || job.ConfirmedItems != 1 || target.Phase != "copied" || target.Integrity != "sha256_readback" || args.MediaVersion != evidence.Version || job.ConfirmedBytes != evidence.SizeBytes || evidence.SizeBytes <= 0 || !validVideoToken(evidence.TransferSHA, 64) || args.RetainHours != 0 || !s.mediaPathsAllowed(in.Root, args.Source, target.TargetPath) || target.TargetPath == args.Source || target.TargetIdentity == c.Inputs.Source.ReadIdentity || target.TargetIdentity == c.Inputs.Source.Identity {
		fail(w, r, "media_output_not_ready")
		return
	}
	key := "media_deleted/" + id + "/" + c.AttemptID
	marker, err := s.store.ReadMetadata(ctx, key)
	if err != nil {
		fail(w, r, "storage_failure")
		return
	}
	v := savedDeletion{Source: args.Source, Target: target.TargetPath, Size: evidence.SizeBytes, Attempt: c.AttemptID}
	if marker != "" && commit && marker == "done/"+in.Proof && in.Attempt == v.Attempt {
		v.Deleted = true
		send(w, 200, v)
		return
	}
	if strings.HasPrefix(marker, "intent/") {
		// A crash during unlink is ambiguous. A reused name (or missing file)
		// never authorizes a new unlink. Only re-preview the identical object.
		fi, e := s.savedFileInfo(ctx, auth, in.Root, target)
		if e != nil || fi.Identity != target.TargetIdentity || fi.Version != target.TargetVersion || commit {
			fail(w, r, "precondition_failed")
			return
		}
		if ok, e := s.store.WriteMetadata(ctx, key, marker, ""); !ok || e != nil {
			fail(w, r, "storage_failure")
			return
		}
		marker = ""
	}
	if marker != "" && marker != "saved/"+in.Proof && commit {
		fail(w, r, "precondition_failed")
		return
	}
	if marker != "" && (!strings.HasPrefix(marker, "saved/") || len(marker) != 70) {
		fail(w, r, "media_output_not_ready")
		return
	}
	root, closeRoot, err := s.openRoot(ctx, auth.principal, in.Root)
	if err != nil {
		fail(w, r, files.Code(err))
		return
	}
	defer closeRoot()
	if root.Config.ReadOnly || root.Revision != job.RootRevision {
		fail(w, r, "precondition_failed")
		return
	}
	source, code := s.mediaReviewSource(ctx, c, root)
	if code != "" || source.Path != v.Source {
		fail(w, r, "source_changed")
		return
	}
	h, err := s.store.OutputHold(ctx, id, c.AttemptID)
	var plan outputPlan
	if err == nil {
		d, p := s.discardPlan(h)
		if d.Reason != "ready" || h.Version != args.MediaVersion || h.SizeBytes != v.Size || h.Attempt != v.Attempt {
			fail(w, r, "active_transfer")
			return
		}
		plan = p
		v.Staged = h.SizeBytes
	} else {
		receipt, e := s.store.ReadMetadata(ctx, store.OutputReleaseKey(id, c.AttemptID))
		if !errors.Is(err, sql.ErrNoRows) && !errors.Is(err, store.ErrNotFound) || e != nil || receipt == "" {
			fail(w, r, "precondition_failed")
			return
		}
	}
	// An interrupted cleanup may resume only the private half. Never unlink
	// a second object that later reuses the recorded name.
	v.Deleted = marker != ""
	now := time.Now().UnixMilli()
	v.Until = now + 300000
	if commit {
		v.Until = in.Until
	}
	v.Proof = config.KeyHash(fmt.Sprintf("delete-output-v1/%s/%s/%s/%s/%d/%d/%s/%s", auth.principal.ID, id, v.Attempt, job.ID, v.Until, v.Staged, target.TargetIdentity, target.TargetVersion))
	if v.Deleted {
		v.Proof = marker[len("saved/"):]
	}
	if commit && (in.Attempt != v.Attempt || in.Proof != v.Proof || v.Until < now || v.Until > now+300000) {
		fail(w, r, "precondition_failed")
		return
	}
	busy := func() bool {
		blocked, e := s.store.SavedMediaBusy(ctx, in.Root, id, args.Source, v.Target, target.TargetIdentity, time.Now().UnixMilli())
		return e != nil || blocked
	}
	if busy() {
		fail(w, r, "active_transfer")
		return
	}
	if !v.Deleted {
		f, info, e := root.OpenRegular(v.Target)
		if e != nil {
			fail(w, r, "precondition_failed")
			return
		}
		matches := info.Version == target.TargetVersion && info.Identity == target.TargetIdentity && info.Size == v.Size
		if commit && matches {
			sum := sha256.New()
			n, readErr := io.Copy(sum, io.LimitReader(f, v.Size+1))
			matches = readErr == nil && n == v.Size && hex.EncodeToString(sum.Sum(nil)) == evidence.TransferSHA && files.Changed(info, f) == nil
		}
		f.Close()
		if !matches {
			fail(w, r, "precondition_failed")
			return
		}
	}
	if !commit {
		send(w, 200, v)
		return
	}
	release, e := s.publicationSlot(ctx, in.Root)
	if e != nil {
		fail(w, r, "timeout")
		return
	}
	defer release()
	if !s.playbackGate.TryLock() {
		fail(w, r, "active_transfer")
		return
	}
	defer s.playbackGate.Unlock()
	if !s.active(auth, in.Root, "delete") || !s.videoManagementActive(auth, in.Root) || busy() {
		fail(w, r, "active_transfer")
		return
	}
	if v.Staged > 0 {
		if d, _ := s.discardPlan(h); d.Reason != "ready" || d.Proof != plan.Proof {
			fail(w, r, "active_transfer")
			return
		}
	}
	if !v.Deleted {
		intent := "intent/" + v.Proof
		if ok, e := s.store.WriteMetadata(ctx, key, "", intent); e != nil || !ok {
			fail(w, r, "storage_failure")
			return
		}
		if err = removeSavedCopy(root, target, v.Size); err != nil {
			fail(w, r, files.Code(err))
			return
		}
		next := "saved/" + v.Proof
		if ok, e := s.store.WriteMetadata(ctx, key, intent, next); e != nil || !ok {
			fail(w, r, "storage_failure")
			return
		}
		marker = next
		v.Deleted = true
	}
	if v.Staged > 0 && s.releaseOutputGuarded(ctx, h, plan, time.Now().UnixMilli(), "", plan.Proof, true) != nil {
		v.Pending = true
		send(w, 200, v)
		return
	}
	if ok, e := s.store.WriteMetadata(ctx, key, marker, "done/"+v.Proof); e != nil || !ok {
		fail(w, r, "storage_failure")
		return
	}
	send(w, 200, v)
}

// SMB removes by checked handle. Locally quarantine with no-replace and
// recheck the moved inode before unlinking, restoring conflicts intact.
func removeSavedCopy(root *files.Root, t jobResult, size int64) error {
	name := t.TargetPath
	matches := func(fi os.FileInfo) bool {
		if fi == nil || !fi.Mode().IsRegular() {
			return false
		}
		x := files.Describe(fi)
		return x.Identity == t.TargetIdentity && x.Version == t.TargetVersion && x.Size == size
	}
	fi, e := root.FS.Lstat(name)
	if e != nil || !matches(fi) {
		return files.ErrChanged
	}
	if root.Remote {
		return root.RemoveExpected(name, fi)
	}
	private, e := root.PrepareInternal("cleanup", store.ID())
	if e != nil {
		return e
	}
	defer root.FS.Remove(private)
	tmp := path.Join(private, "saved")
	if e = root.RenameExpected(name, tmp, "", t.TargetIdentity); e != nil {
		return e
	}
	actual, err := root.FS.Lstat(tmp)
	if err != nil || !matches(actual) || root.RemoveExpected(tmp, actual) != nil {
		if root.RenameExclusive(tmp, name) != nil {
			return files.ErrOutcomeUncertain
		}
		return files.ErrChanged
	}
	return nil
}

func (s *Server) savedFileInfo(ctx context.Context, auth requestAuth, id string, t jobResult) (files.Info, error) {
	root, release, e := s.openRoot(ctx, auth.principal, id)
	if e != nil {
		return files.Info{}, e
	}
	defer release()
	return root.Stat(t.TargetPath)
}
