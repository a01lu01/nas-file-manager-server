package server

import (
	"context"
	"log/slog"
	"time"

	"github.com/a01lu01/nas-file-manager-server/internal/nas"
)

func (s *Server) runMediaReviewMail() {
	if err := s.store.MarkInterruptedReviewMail(s.jobContext); err != nil {
		slog.Warn("media_review_mail_recovery_pending")
	}

	mail := *s.config.Administration.Accounts.WelcomeMail
	timer := time.NewTicker(15 * time.Second)
	defer timer.Stop()
	for {
		select {
		case <-s.jobContext.Done():
			return
		case now := <-timer.C:
			ctx, cancel := context.WithTimeout(s.jobContext, 12*time.Second)
			notice, err := s.store.ClaimMediaReviewMail(ctx, now.UnixMilli())
			if err != nil {
				cancel()
				continue
			}
			check, e := s.store.NoticeCheck(ctx, notice.TaskID)
			to := s.mailDestination(ctx, check)
			sent := e == nil && to != "" && nas.SendMediaReview(ctx, mail, to, s.config.PublicURL) == nil
			cancel()
			save, stop := context.WithTimeout(context.Background(), 3*time.Second)
			if err := s.store.RecordMediaReviewMail(save, notice, sent); err != nil || !sent {
				slog.Warn("media_review_mail_needs_verification")
			}
			stop()
		}
	}
}
