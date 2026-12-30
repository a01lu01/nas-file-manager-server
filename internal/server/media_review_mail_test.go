package server

import (
	"crypto/sha256"
	"crypto/tls"
	"encoding/pem"
	"fmt"
	"net/http/httptest"
	"net/textproto"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/a01lu01/nas-file-manager-server/internal/config"
	"github.com/a01lu01/nas-file-manager-server/internal/store"
)

func TestReviewMailProcessesVerifiedReportAndRetriesOnlyMail(t *testing.T) {
	ctx := t.Context()
	now := time.Now()
	dir := t.TempDir()
	db, err := store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	output, err := openMediaOutputStorage(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer output.Close()
	mail, received := reviewMailSink(t)
	waitReceipt := func() {
		t.Helper()
		select {
		case err := <-received:
			if err != nil {
				t.Fatal(err)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("SMTP receipt not observed")
		}
	}
	const recipient = "review@example.invalid"
	state := store.MonitorState{RootID: "root", Revision: "revision", RunID: "run"}
	rule := config.AutomaticMedia{Dispatch: "automatic", Directory: "course", MinBytes: 1, SkipBitrateBPS: 4000,
		Profile: config.MediaEncodingProfile{Name: "course-avc", Revision: strings.Repeat("b", 64)}}
	policy := config.FileMonitoring{Roots: []config.MonitorRoot{{RootID: state.RootID, AutomaticMedia: &rule}}}
	policy.Defaults()
	s := &Server{
		config: config.Config{SMTP: &mail, FileMonitoring: &policy, PublicURL: "https://nfm.example.invalid/",
			MediaVerification: &config.MediaVerification{ReviewMailTo: recipient, Workers: []config.MediaVerificationWorker{{PrincipalID: "worker", RootIDs: []string{state.RootID}}}}},
		store: db, mediaOutput: output,
	}
	item := store.MonitorCandidate{ID: strings.Repeat("a", 64), RootID: state.RootID, Revision: state.Revision, Path: "course/session.mov",
		Identity: "media-file", Version: strings.Repeat("c", 64), SizeBytes: 100, ObservedMS: now.UnixMilli(), Signal: "closed", State: "awaiting_verification"}
	if _, err := db.SaveMonitorBatch(ctx, state, []store.MonitorCandidate{item}, nil, policy); err != nil {
		t.Fatal(err)
	}
	scope := store.MediaAssessmentScope{RootID: state.RootID, RootRevision: state.Revision, RuleRevision: rule.Revision(), Rule: rule}
	task, err := db.ClaimNewMediaAssessment(ctx, "worker", 1, []store.MediaAssessmentScope{scope}, now.UnixMilli(), now.Add(time.Minute).UnixMilli())
	if err != nil || task.ID == "" || task.Kind != store.MediaKindEncode {
		t.Fatal(task, err)
	}
	data := []byte("fixture encoded video")
	name := (mediaOutputAccess{check: task}).name()
	if err := os.WriteFile(filepath.Join(dir, "media-outputs", name), data, 0600); err != nil {
		t.Fatal(err)
	}
	info, err := output.Stat(name)
	if err != nil {
		t.Fatal(err)
	}
	digest := fmt.Sprintf("%x", sha256.Sum256(data))
	reservation, _, err := db.ReserveMediaOutput(ctx, task, info.Size, digest, 1024, now.UnixMilli())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.AdvanceMediaOutput(ctx, task, reservation, info.Size, info.Identity, info.Version, now.UnixMilli()); err != nil {
		t.Fatal(err)
	}
	evidence := func(version string, size int64) store.MediaInputEvidence {
		return store.MediaInputEvidence{Version: version, SizeBytes: size, TransferSHA: digest, DiskSHA: digest,
			VideoTracks: 1, DurationMS: 1000, DecodedMS: 1000, VideoFrames: 30}
	}
	report := store.MediaReport{SchemaVersion: 1, ToolVersion: "ffmpeg-fixture", LayoutDiffers: true,
		Source: evidence(task.Inputs.Source.ReadVersion, task.Inputs.Source.SizeBytes), Candidate: evidence(info.Version, info.Size)}
	options, _, allowed := s.reviewOptions(ctx, task)
	if !allowed || s.reviewRecipient(options, true) != recipient {
		t.Fatal("configured review destination unavailable")
	}
	effects := store.MediaReportEffects{Notify: true, IssuesOnly: true}
	for i := range 2 {
		saved, err := db.SaveMediaReportWithEffects(ctx, task.ID, "worker", task.AttemptID, report, now.Add(time.Duration(i)*time.Millisecond).UnixMilli(), effects)
		if err != nil || saved.Report == nil || saved.Report.Outcome != "needs_review" || saved.Report.ReceivedMS != now.UnixMilli() {
			t.Fatal(saved, err)
		}
	}
	if state, code := s.submitMediaReviewMail(ctx, mail, store.MediaReviewMail{TaskID: task.ID, OutputVersion: "stale"}); state != "failed" || code != "review_output_unavailable" {
		t.Fatal(state, code)
	}
	s.processMediaReviewMail(ctx, mail, now.Add(time.Second))
	waitReceipt()
	result, stamp, err := db.ReadMediaReviewMail(ctx, task.ID, info.Version)
	if err != nil || result != "failed" || stamp == 0 {
		t.Fatal(result, stamp, err)
	}
	retry := store.MediaReviewMail{TaskID: task.ID, OutputVersion: info.Version, CreatedMS: stamp}
	retryTime := now.Add(2 * time.Second)
	if err := db.RetryReviewMail(ctx, retry, retryTime.UnixMilli()); err != nil {
		t.Fatal(err)
	}
	s.processMediaReviewMail(ctx, mail, retryTime)
	waitReceipt()
	s.processMediaReviewMail(ctx, mail, now.Add(3*time.Second))
	result, stamp, err = db.ReadMediaReviewMail(ctx, task.ID, info.Version)
	if err != nil || result != "sent" || stamp != 0 {
		t.Fatal(result, stamp, err)
	}
	verified, err := db.NoticeCheck(ctx, task.ID)
	if err != nil || verified.AttemptID != task.AttemptID || verified.Report == nil || verified.Report.ReceivedMS != now.UnixMilli() {
		t.Fatal("mail retry changed the work result", verified, err)
	}
}

func reviewMailSink(t *testing.T) (config.SMTP, <-chan error) {
	t.Helper()
	cert := httptest.NewTLSServer(nil)
	defer cert.Close()
	ca := filepath.Join(t.TempDir(), "smtp-test-ca.pem")
	if err := os.WriteFile(ca, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: cert.Certificate().Raw}), 0600); err != nil {
		t.Fatal(err)
	}
	listener, err := tls.Listen("tcp", "127.0.0.1:0", &tls.Config{Certificates: cert.TLS.Certificates, MinVersion: tls.VersionTLS12})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { listener.Close() })
	results := make(chan error, 2)
	go func() {
		for _, reply := range []string{"550 test rejection", "250 accepted"} {
			conn, err := listener.Accept()
			if err != nil {
				results <- err
				return
			}
			err = conn.SetDeadline(time.Now().Add(5 * time.Second))
			if err == nil {
				err = emulateReviewMail(textproto.NewConn(conn), reply)
			}
			conn.Close()
			results <- err
		}
		listener.Close()
	}()
	return config.SMTP{Address: listener.Addr().String(), From: "sender@example.invalid", CAFile: ca, ImplicitTLS: true}, results
}

func emulateReviewMail(client *textproto.Conn, finalReply string) error {
	for _, step := range []struct{ reply, command string }{
		{"220 fixture", "EHLO "}, {"250 fixture", "MAIL FROM:<sender@example.invalid>"},
		{"250 accepted", "RCPT TO:<review@example.invalid>"}, {"250 accepted", "DATA"},
	} {
		if err := client.PrintfLine("%s", step.reply); err != nil {
			return err
		}
		line, err := client.ReadLine()
		if err != nil || !strings.HasPrefix(line, step.command) {
			return fmt.Errorf("SMTP step %q: %v", step.command, err)
		}
	}
	if err := client.PrintfLine("354 send"); err != nil {
		return err
	}
	if _, err := client.ReadDotBytes(); err != nil {
		return err
	}
	return client.PrintfLine("%s", finalReply)
}
