package server

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path"
	"strings"

	"github.com/a01lu01/nas-file-manager-server/internal/config"
	"github.com/a01lu01/nas-file-manager-server/internal/files"
	"github.com/a01lu01/nas-file-manager-server/internal/store"
)

func mediaJPEGOrMP4Name(source, suffix, ext string) string {
	base := path.Base(source)
	return strings.TrimSuffix(base, path.Ext(base)) + suffix + ext
}

func (s *Server) mediaFileWriteAllowed(user config.Principal, rootID string) bool {
	root, ok := s.definition(rootID)
	return ok && !root.ReadOnly && user.Kind != "worker" && s.mediaRootConfigured(rootID) &&
		permitted(user, rootID, "read") && (s.mediaScopedWriter(user, rootID) || permitted(user, rootID, "upload") && permitted(user, rootID, "jobs"))
}

func (x *execution) exportHEIF() error {
	d, err := x.server.store.GetGalleryDerivative(x.ctx, x.request.MediaID, x.job.Owner)
	if err != nil {
		return err
	}
	if !x.server.imageScope(d) || d.Variant != store.HEIFExport || d.RootID != x.request.RootID || d.ReadRevision != x.root.Revision ||
		d.Version != x.request.SourceVersion || d.Path != x.request.Source {
		return files.ErrChanged
	}
	payload, err := x.server.store.GalleryDerivativeBytes(x.ctx, d.ID)
	if err != nil {
		return err
	}
	if len(payload) == 0 || len(payload) > heifOutputLimit {
		return files.ErrChanged
	}
	defer x.server.store.ReleaseHEIFExport(d.ID)
	source, err := x.root.Stat(d.Path)
	if err != nil || source.Identity != d.Identity || source.Version != d.Version {
		return files.ErrChanged
	}
	checkSource := func() error {
		current, err := x.root.Stat(d.Path)
		if err != nil || current.Identity != d.Identity || current.Version != d.Version {
			return files.ErrChanged
		}
		return nil
	}
	digest := sha256.Sum256(payload)
	return x.placeMediaFile(bytes.NewReader(payload), int64(len(payload)), hex.EncodeToString(digest[:]), checkSource)
}

func (s *Server) submitMediaPlacement(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Root        string `json:"root_id"`
		Directory   string `json:"directory"`
		RetainHours int    `json:"retain_hours,omitempty"`
		RetryOf     string `json:"retry_of,omitempty"`
	}
	if !decode(w, r, &input) {
		return
	}
	ctx, cancel := files.Deadline(r.Context())
	defer cancel()
	auth, check, out, source, ok := s.reviewedMediaAccess(w, r, ctx, input.Root)
	if !ok {
		return
	}
	if !s.mediaFileWriteAllowed(auth.principal, input.Root) {
		fail(w, r, "permission_denied")
		return
	}
	if input.RetryOf != "" && !validVideoToken(input.RetryOf, 32) || input.RetainHours < 0 || input.RetainHours > 8760 ||
		input.RetainHours != 0 && (!check.AutomaticReview() || !s.active(auth, input.Root, "delete")) {
		fail(w, r, "invalid_request")
		return
	}
	parent, err := files.Path(input.Directory, true)
	if err != nil {
		fail(w, r, "invalid_path")
		return
	}
	root, release, err := s.openRoot(ctx, auth.principal, input.Root)
	if err != nil {
		fail(w, r, files.Code(err))
		return
	}
	defer release()
	target, err := root.Stat(parent)
	if err != nil || !target.Directory {
		fail(w, r, "invalid_path")
		return
	}
	review, err := s.store.ReadMediaReview(ctx, check.ID)
	if err != nil || review.Decision == "rework" || check.Report.Outcome == "input_failed" {
		fail(w, r, "media_output_not_ready")
		return
	}
	info, err := root.Stat(source.Path)
	if err != nil || info.Directory || !check.AutomaticReview() && (info.Identity != source.ReadIdentity || info.Version != source.ReadVersion) {
		fail(w, r, "source_changed")
		return
	}
	plan := s.mediaFilters.Options()
	opt := plan.Resolve(input.Root, source.Path)
	targetName, _ := suggestedOutput(opt, source.Path)
	if _, err := files.Path(targetName, false); err != nil || path.Base(targetName) != targetName || path.Join(parent, targetName) == source.Path {
		fail(w, r, "invalid_path")
		return
	}
	if input.RetainHours > 0 && (opt.Cleanup != nil && !*opt.Cleanup || opt.Hours != nil && input.RetainHours < *opt.Hours) {
		fail(w, r, "precondition_failed")
		return
	}
	if belowMinimum(opt, source.SizeBytes, out.SizeBytes) && review.Decision != "approved" {
		fail(w, r, "media_output_not_ready")
		return
	}
	if !s.mediaOperation(input.Root, source.Path, "encoding") || !s.mediaPathsAllowed(input.Root, source.Path, path.Join(parent, targetName)) {
		fail(w, r, "permission_denied")
		return
	}
	args := jobRequest{RootID: input.Root, Source: source.Path, SourceVersion: info.Version,
		TargetParent: parent, TargetName: targetName, MediaID: check.ID, MediaVersion: out.Version, RetainHours: input.RetainHours}
	if input.RetainHours > 0 && plan != nil {
		args.CleanupEpoch = plan.CleanupEpoch
	}
	s.submitPlacementJob(w, r, auth, args, root.Revision, input.RetryOf)
}

func (s *Server) submitPlacementJob(w http.ResponseWriter, r *http.Request, auth requestAuth, args jobRequest, revision, retryOf string) {
	body, err := json.Marshal(args)
	if err != nil {
		fail(w, r, "invalid_path")
		return
	}
	fingerprint := config.KeyHash(revision + string(body))
	job, created, err := s.store.SubmitMediaPlacement(r.Context(), store.Job{Owner: auth.principal.ID, RootRevision: revision, Request: body},
		args.RootID, args.MediaID, retryOf, fingerprint, s.config.MaxQueuedJobs)
	if err != nil {
		if errors.Is(err, store.ErrConflict) {
			fail(w, r, "idempotency_conflict")
			return
		}
		if errors.Is(err, store.ErrQueueFull) {
			fail(w, r, "queue_full")
			return
		}
		fail(w, r, "storage_failure")
		return
	}
	status := http.StatusOK
	if created {
		s.wakeJobs()
		status = http.StatusAccepted
	}
	send(w, status, job)
}

func (x *execution) placeVerifiedEncoding() error {
	if !x.server.mediaOperation(x.request.RootID, x.request.Source, "encoding") || !x.server.mediaPathsAllowed(x.request.RootID, x.request.Source, path.Join(x.request.TargetParent, x.request.TargetName)) {
		return files.ErrChanged
	}
	check, err := x.server.store.MediaReviewCheck(x.ctx, x.request.RootID, x.request.MediaID, x.job.Owner)
	if err != nil {
		return err
	}
	if !reviewableEncoding(check) || check.Report.Outcome == "input_failed" || !check.AutomaticReview() && x.request.RetainHours != 0 {
		return files.ErrChanged
	}
	observed, code := x.server.mediaReviewSource(x.ctx, check, x.root)
	if code != "" || observed.Path != x.request.Source {
		return files.ErrChanged
	}
	review, err := x.server.store.ReadMediaReview(x.ctx, check.ID)
	if err != nil || review.Decision == "rework" {
		return files.ErrChanged
	}
	out, err := x.server.store.GetMediaOutput(x.ctx, check)
	if err != nil || out.Version != x.request.MediaVersion {
		return files.ErrChanged
	}
	if x.request.AutoSaveSource {
		options := x.server.mediaFilters.Options().Resolve(x.request.RootID, observed.Path)
		parent, name, enabled := automaticTarget(options, observed.Path)
		if !enabled || check.Report.Outcome != "decoded" ||
			x.request.MediaWatchRevision != check.Inputs.Source.RootRevision ||
			x.request.TargetParent != parent || x.request.TargetName != name || !sharePathAllowed(path.Join(parent, name)) || x.request.RetainHours != 0 ||
			belowMinimum(options, observed.SizeBytes, out.SizeBytes) {
			return files.ErrChanged
		}
	}
	file, code := x.server.openVerifiedVideoOutput(check.ID, check.AttemptID, out)
	if code != "" {
		return files.ErrChanged
	}
	defer file.Close()
	return x.placeMediaFile(file, out.SizeBytes, out.SHA256, func() error {
		info, err := x.root.Stat(x.request.Source)
		if err != nil || info.Version != x.request.SourceVersion || !check.AutomaticReview() && info.Identity != observed.ReadIdentity {
			return files.ErrChanged
		}
		return nil
	})
}

func (x *execution) placeMediaFile(input io.Reader, size int64, digest string, checkSource func() error) error {
	if err := checkSource(); err != nil {
		return err
	}
	parent, err := x.root.Stat(x.request.TargetParent)
	if err != nil {
		return err
	}
	if !parent.Directory || parent.Identity == "" {
		return files.ErrChanged
	}
	directory := "."
	// Create an automatic save in the destination so the new file inherits
	// that directory's ACL and is only visible at its final name after readback.
	if !x.root.Remote && !x.usesAutomaticPlacementRoot() {
		directory, err = x.root.PrepareInternal("jobs", x.job.ID)
		if err != nil {
			return err
		}
		defer x.root.FS.Remove(directory)
	}
	temporary := x.root.TemporaryCopyPath(x.request.TargetParent, directory, "media-"+x.job.ID)
	if x.usesAutomaticPlacementRoot() {
		temporary = path.Join(x.request.TargetParent, files.UploadPrefix+"copy-media-"+x.job.ID)
	}
	x.result.Phase, x.result.Integrity = "copying", "sha256_readback"
	if err := x.copyToTemporary(input, temporary, size, checkSource); err != nil {
		return err
	}
	defer x.cleanupTemporary(temporary)
	version, err := x.verifyMediaFile(temporary, size, digest)
	if err != nil {
		return err
	}
	for n := 0; n < 1000; n++ {
		if err := x.check(); err != nil {
			return err
		}
		if err := checkSource(); err != nil {
			return err
		}
		current, err := x.root.Stat(temporary)
		if err != nil || current.Identity != x.result.TemporaryIdentity || current.Version != version {
			return files.ErrChanged
		}
		name := path.Join(x.request.TargetParent, numberedName(x.request.TargetName, n, false))
		x.result.TargetPath = name
		x.result.Phase = "publish_pending"
		if err := x.save(true); err != nil {
			return err
		}
		err = x.root.RenameExpected(temporary, name, parent.Identity, x.result.TemporaryIdentity)
		if errors.Is(err, os.ErrExist) {
			continue
		}
		if err != nil {
			return err
		}
		info, err := x.root.Stat(name)
		if err != nil || info.Identity != x.result.TemporaryIdentity || info.Size != size {
			return files.ErrOutcomeUncertain
		}
		if err = x.root.SyncDirectory(x.request.TargetParent); err != nil {
			return err
		}
		x.result.TargetIdentity, x.result.TargetVersion, x.result.Phase = info.Identity, info.Version, "copied"
		x.result.TargetModifiedMS = info.ModifiedMS
		x.job.ConfirmedItems, x.job.ConfirmedBytes = 1, size
		return nil
	}
	return os.ErrExist
}

func (x *execution) verifyMediaFile(name string, size int64, digest string) (string, error) {
	file, before, err := x.root.OpenRegular(name)
	if err != nil {
		return "", err
	}
	defer file.Close()
	if before.Identity != x.result.TemporaryIdentity || before.Size != size {
		return "", files.ErrChanged
	}
	sum := sha256.New()
	buffer := make([]byte, 256<<10)
	var total int64
	for {
		if err := x.check(); err != nil {
			return "", err
		}
		n, readErr := file.Read(buffer)
		total += int64(n)
		if total > size {
			return "", files.ErrChanged
		}
		_, _ = sum.Write(buffer[:n])
		if readErr != nil {
			if !errors.Is(readErr, io.EOF) {
				return "", readErr
			}
			break
		}
	}
	if total != size || hex.EncodeToString(sum.Sum(nil)) != digest {
		return "", files.ErrChanged
	}
	return before.Version, files.Changed(before, file)
}
