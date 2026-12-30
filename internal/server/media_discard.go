package server

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"time"

	"github.com/a01lu01/nas-file-manager-server/internal/config"
	"github.com/a01lu01/nas-file-manager-server/internal/files"
	"github.com/a01lu01/nas-file-manager-server/internal/store"
)

type discardPreview struct {
	Attempt   string `json:"attempt"`
	SavedPath string `json:"saved_path,omitempty"`
	Placed    bool   `json:"placed"`
	Reason    string `json:"reason"`
	Proof     string `json:"proof,omitempty"`
}

func (s *Server) discardPlan(h store.OutputHold) (discardPreview, outputPlan) {
	d := discardPreview{Attempt: h.Attempt, Placed: h.Saved > 0, Reason: "check"}
	p := outputPlan{Task: h.Task, Attempt: h.Attempt, Size: h.SizeBytes, Written: h.Offset, Reason: "discard"}
	name := holdName(h)
	s.outputMu.Lock()
	reading := s.outputReaders[name] > 0
	s.outputMu.Unlock()
	switch {
	case h.Linked:
		d.Reason = "published"
	case h.Busy:
		d.Reason = "placing"
	case reading:
		d.Reason = "reading"
	case name != "" && h.Owner != "" && h.Owner != store.AutomaticPlacementOwner && h.State == "verified" && h.Identity != "" && h.SizeBytes > 0 && h.SizeBytes == h.Offset && h.CheckState == "reported" && h.Attempt == h.Current && validVideoToken(h.Version, 64) && (h.Marker == "" || h.Marker == h.Version):
		_, v, err := s.holdFile(h)
		if err == nil && v == h.Version {
			p.Version = v
		} else if errors.Is(err, os.ErrNotExist) && h.Marker == h.Version {
			p.Reason = "resume"
		} else {
			return d, p
		}
		// An interruption between unlink and commit must accept the original
		// confirmation. All other changes require a fresh preview.
		h.Marker = ""
		d.Reason = "ready"
		d.Proof = config.KeyHash(fmt.Sprintf("discard-v1/%#v", h))
		p.Proof = d.Proof
	}
	return d, p
}

func (s *Server) discardMediaOutput(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Root    string `json:"root_id"`
		Attempt string `json:"attempt"`
		Proof   string `json:"proof"`
		Confirm bool   `json:"confirm"`
	}
	if !decode(w, r, &body) {
		return
	}
	auth, _, ok := s.mediaManagerAccess(w, r, body.Root)
	if !ok {
		return
	}
	if !s.settingsAllowed(auth) {
		fail(w, r, "permission_denied")
		return
	}
	if s.mediaOutput == nil || !body.Confirm || !validVideoToken(body.Attempt, 32) || !validVideoToken(body.Proof, 64) {
		fail(w, r, "invalid_request")
		return
	}
	ctx, cancel := files.Deadline(r.Context())
	defer cancel()
	task := r.PathValue("id")
	check, err := s.store.MediaReviewCheck(ctx, body.Root, task, auth.principal.ID)
	if err != nil {
		mediaCheckFailure(w, r, err)
		return
	}
	if check.AutomaticReview() || check.Owner != auth.principal.ID {
		fail(w, r, "permission_denied")
		return
	}
	if !reviewableEncoding(check) || check.Report.Outcome != "decoded" && check.Report.Outcome != "needs_review" {
		fail(w, r, "media_output_not_ready")
		return
	}
	if check.AttemptID != body.Attempt {
		fail(w, r, "precondition_failed")
		return
	}
	release, err := s.uploadLocks.acquire(ctx, "media-output-"+(mediaOutputAccess{check: check}).name())
	if err != nil {
		fail(w, r, "timeout")
		return
	}
	defer release()
	h, err := s.store.OutputHold(ctx, task, body.Attempt)
	if errors.Is(err, store.ErrNotFound) || errors.Is(err, sql.ErrNoRows) {
		raw, e := s.store.ReadMetadata(ctx, store.OutputReleaseKey(task, body.Attempt))
		var receipt struct{ State, Proof string }
		if e == nil && json.Unmarshal([]byte(raw), &receipt) == nil && receipt.State == "discarded" && receipt.Proof == body.Proof {
			send(w, 200, map[string]any{"released": 0, "discarded": true})
			return
		}
		fail(w, r, "precondition_failed")
		return
	}
	if err != nil {
		fail(w, r, "storage_failure")
		return
	}
	root, closeRoot, err := s.openRoot(ctx, auth.principal, body.Root)
	if err != nil {
		fail(w, r, files.Code(err))
		return
	}
	_, code := s.mediaReviewSource(ctx, check, root)
	closeRoot()
	if code != "" {
		fail(w, r, code)
		return
	}
	if !s.videoManagementActive(auth, body.Root) || h.Owner != auth.principal.ID || h.Root != body.Root {
		fail(w, r, "permission_denied")
		return
	}
	d, p := s.discardPlan(h)
	if d.Reason == "reading" || d.Reason == "placing" {
		fail(w, r, "active_transfer")
		return
	}
	if d.Reason != "ready" {
		fail(w, r, "media_output_not_ready")
		return
	}
	if d.Proof != body.Proof || s.releasePrivateOutput(ctx, h, p, time.Now().UnixMilli(), "", body.Proof) != nil {
		fail(w, r, "precondition_failed")
		return
	}
	send(w, 200, map[string]any{"released": h.SizeBytes, "discarded": true})
}
