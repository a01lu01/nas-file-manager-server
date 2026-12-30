package server

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/a01lu01/nas-file-manager-server/internal/config"
	"github.com/a01lu01/nas-file-manager-server/internal/nas"
	"github.com/a01lu01/nas-file-manager-server/internal/store"
)

func (s *Server) runMediaReviewMail() {
	if err := s.store.MarkInterruptedReviewMail(s.jobContext); err != nil {
		slog.Warn("media_review_mail_recovery_pending")
	}

	mail := *s.config.SMTPSettings()
	timer := time.NewTicker(15 * time.Second)
	defer timer.Stop()
	for {
		select {
		case <-s.jobContext.Done():
			return
		case now := <-timer.C:
			s.processMediaReviewMail(s.jobContext, mail, now)
		}
	}
}

func (s *Server) processMediaReviewMail(parent context.Context, mail config.SMTP, now time.Time) {
	ctx, cancel := context.WithTimeout(parent, 15*time.Second)
	defer cancel()
	notice, err := s.store.ClaimMediaReviewMail(ctx, now.UnixMilli())
	if err != nil {
		if !errors.Is(err, store.ErrNotFound) && parent.Err() == nil {
			slog.Warn("media_review_mail_claim_failed")
		}
		return
	}
	state, code := s.submitMediaReviewMail(ctx, mail, notice)
	save, stop := context.WithTimeout(context.Background(), 3*time.Second)
	defer stop()
	if err := s.store.RecordMediaReviewMail(save, notice, state); err != nil {
		slog.Warn("media_review_mail_record_failed")
	} else if state == "needs_verification" || state == "failed" {
		slog.Warn("media_review_mail", "state", state, "code", code)
	}
}

func (s *Server) submitMediaReviewMail(ctx context.Context, mail config.SMTP, notice store.MediaReviewMail) (state, code string) {
	check, err := s.store.NoticeCheck(ctx, notice.TaskID)
	if err != nil || !reviewableEncoding(check) {
		return "failed", "review_task_unavailable"
	}
	to := s.mailDestination(ctx, check)
	if to == "" {
		return "not_sent", ""
	}
	review, err := s.store.ReadMediaReview(ctx, check.ID)
	if err != nil {
		return "failed", "review_state_unavailable"
	}
	if review.Decision != "" {
		return "not_sent", ""
	}
	out, err := s.store.GetMediaOutput(ctx, check)
	if err != nil || out.Version != notice.OutputVersion {
		return "failed", "review_output_unavailable"
	}
	file, failure := s.openVerifiedVideoOutput(check.ID, check.AttemptID, out)
	if failure != "" {
		return "failed", "review_output_unavailable"
	}
	file.Close()
	return nas.MailResult(nas.SendMediaReview(ctx, mail, to, s.config.PublicURL))
}
