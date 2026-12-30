package server

import (
	"bytes"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/a01lu01/nas-file-manager-server/internal/files"
	"github.com/a01lu01/nas-file-manager-server/internal/store"
)

func TestMediaOutputRepairVerifyApplyIdempotentAndRollback(t *testing.T) {
	ctx := t.Context()
	dataDir := t.TempDir()
	outDir := filepath.Join(dataDir, "media-outputs")
	if err := os.Mkdir(outDir, 0o700); err != nil {
		t.Fatal(err)
	}

	// Initialize schema cleanly via store.Open, then close to seed historical drifted rows.
	st, err := store.Open(dataDir)
	if err != nil {
		t.Fatal(err)
	}
	st.Close()

	type sampleSpec struct {
		taskID    string
		attemptID string
		payload   []byte
		pubID     string
		withMail  bool
		withRev   bool
	}
	specs := []sampleSpec{
		{taskID: strings.Repeat("1", 32), attemptID: strings.Repeat("a", 32), payload: []byte("encoded-video-one"), pubID: strings.Repeat("p", 32), withMail: true},
		{taskID: strings.Repeat("2", 32), attemptID: strings.Repeat("b", 32), payload: []byte("encoded-video-two-longer"), withRev: true},
		{taskID: strings.Repeat("3", 32), attemptID: strings.Repeat("c", 32), payload: []byte("encoded-video-three")},
		{taskID: strings.Repeat("4", 32), attemptID: strings.Repeat("d", 32), payload: []byte("encoded-video-four")},
	}

	oldDir := filepath.Join(t.TempDir(), "old-outputs")
	if err := os.Mkdir(oldDir, 0o700); err != nil {
		t.Fatal(err)
	}

	type seeded struct {
		spec       sampleSpec
		oldIdent   string
		oldVersion string
		newIdent   string
		newVersion string
		digest     string
	}
	var items []seeded

	db, err := sql.Open("sqlite", filepath.Join(dataDir, "nfm.db"))
	if err != nil {
		t.Fatal(err)
	}

	for idx, sp := range specs {
		sum := sha256.Sum256(sp.payload)
		digest := hex.EncodeToString(sum[:])
		name := sp.taskID + "-" + sp.attemptID + ".mp4"
		oldFile := filepath.Join(oldDir, name)
		newFile := filepath.Join(outDir, name)
		if err := os.WriteFile(oldFile, sp.payload, 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(newFile, sp.payload, 0o600); err != nil {
			t.Fatal(err)
		}
		oldStat, err := os.Lstat(oldFile)
		if err != nil {
			t.Fatal(err)
		}
		newStat, err := os.Lstat(newFile)
		if err != nil {
			t.Fatal(err)
		}
		oldDesc := files.Describe(oldStat)
		newDesc := files.Describe(newStat)
		if oldDesc.Identity == newDesc.Identity && oldDesc.Version == newDesc.Version {
			t.Fatalf("expected distinct identity/version for copied file %d", idx)
		}

		videoID := strings.Repeat("v", 31) + string(rune('1'+idx))
		inputsJSON, err := json.Marshal(store.MediaCheckInputs{
			Source:    store.VideoAsset{ReadVersion: strings.Repeat("9", 64), SizeBytes: 100},
			Candidate: store.VideoAsset{ReadVersion: oldDesc.Version, SizeBytes: int64(len(sp.payload))},
		})
		if err != nil {
			t.Fatal(err)
		}
		reportJSON, err := json.Marshal(store.MediaReportRecord{
			Outcome:      "decoded",
			Observations: []string{},
			ReceivedMS:   2000,
			Evidence: store.MediaReport{
				SchemaVersion: 1,
				ToolVersion:   "ffmpeg-6",
				Source:        store.MediaInputEvidence{Version: strings.Repeat("9", 64), SizeBytes: 100, TransferSHA: digest, DiskSHA: digest, VideoTracks: 1, DurationMS: 1000, DecodedMS: 1000, VideoFrames: 30},
				Candidate:     store.MediaInputEvidence{Version: oldDesc.Version, SizeBytes: int64(len(sp.payload)), TransferSHA: digest, DiskSHA: digest, VideoTracks: 1, DurationMS: 1000, DecodedMS: 1000, VideoFrames: 30},
			},
		})
		if err != nil {
			t.Fatal(err)
		}

		// Live tasks bind the marshalled bytes directly. Also cover historical
		// TEXT values and mixed rows updated by earlier versions.
		var inValue, reportValue any = string(inputsJSON), string(reportJSON)
		if idx&1 != 0 {
			inValue = inputsJSON
		}
		if idx&2 != 0 {
			reportValue = reportJSON
		}
		if _, err := db.Exec(`INSERT INTO media_checks(id,owner,intent_key,root_id,video_id,replacement_id,source_asset_id,published_asset_id,mapping_revision,inputs_json,state,worker_id,attempt_id,lease_expires_ms,attempts,created_ms,updated_ms,report_json,kind)
		 VALUES(?,?,?,?,?,?,?,?,1,?,'reported','worker-1',?,0,1,1000,2000,?,'encoding')`,
			sp.taskID, "@media-assessment", "intent-"+sp.taskID, "root", videoID, "rep-"+sp.taskID, "src-"+sp.taskID, "",
			inValue, sp.attemptID, reportValue); err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec(`INSERT INTO media_outputs(task_id,attempt_id,size_bytes,sha256,committed_offset,object_identity,version,state)
		 VALUES(?,?,?,?,?,?,?,'verified')`,
			sp.taskID, sp.attemptID, len(sp.payload), digest, len(sp.payload), oldDesc.Identity, oldDesc.Version); err != nil {
			t.Fatal(err)
		}
		if sp.pubID != "" {
			if _, err := db.Exec(`INSERT INTO video_publications(id,video_id,root_id,source_asset_id,check_id,attempt_id,version,media_type,actor,previous_id,size_bytes,mapping_revision,created_ms)
			 VALUES(?,?,?,?,?,?,?,'video/mp4','nas-1039','',?,2,2100)`,
				sp.pubID, videoID, "root", "src-"+sp.taskID, sp.taskID, sp.attemptID, oldDesc.Version, len(sp.payload)); err != nil {
				t.Fatal(err)
			}
		}
		if sp.withMail {
			if _, err := db.Exec(`INSERT INTO media_review_mail(task_id,output_version,created_ms,state) VALUES(?,?,2200,'sent')`,
				sp.taskID, oldDesc.Version); err != nil {
				t.Fatal(err)
			}
		}
		if sp.withRev {
			revRaw, err := json.Marshal(store.MediaReview{
				Decision:      "approved",
				Actor:         "nas-1039",
				OutputVersion: oldDesc.Version,
				DecidedMS:     2300,
			})
			if err != nil {
				t.Fatal(err)
			}
			if _, err := db.Exec(`INSERT INTO metadata(key,value) VALUES(?,?)`,
				"automatic_media_review/"+sp.taskID, string(revRaw)); err != nil {
				t.Fatal(err)
			}
		}

		items = append(items, seeded{
			spec:       sp,
			oldIdent:   oldDesc.Identity,
			oldVersion: oldDesc.Version,
			newIdent:   newDesc.Identity,
			newVersion: newDesc.Version,
			digest:     digest,
		})
	}
	db.Close()

	// Confirm reading fails before repair with media_output_changed.
	st, err = store.Open(dataDir)
	if err != nil {
		t.Fatal(err)
	}
	mediaRoot, err := openMediaOutputStorage(dataDir)
	if err != nil {
		t.Fatal(err)
	}
	srv := &Server{store: st, mediaOutput: mediaRoot}
	check0 := store.MediaCheck{ID: items[0].spec.taskID, AttemptID: items[0].spec.attemptID}
	out0, err := st.GetMediaOutput(ctx, check0)
	if err != nil {
		t.Fatal(err)
	}
	if f, code := srv.openSealedMediaOutput(check0, out0); code != "media_output_changed" {
		if f != nil {
			f.Close()
		}
		t.Fatalf("expected media_output_changed before repair, got %q", code)
	}
	mediaRoot.Close()
	st.Close()

	checkStorageTypes := func() {
		t.Helper()
		conn, err := sql.Open("sqlite", filepath.Join(dataDir, "nfm.db"))
		if err != nil {
			t.Fatal(err)
		}
		defer conn.Close()
		types := [...]string{"text", "blob"}
		for i, item := range items {
			var left, right string
			if err := conn.QueryRow("SELECT typeof(inputs_json),typeof(report_json) FROM media_checks WHERE id=?", item.spec.taskID).Scan(&left, &right); err != nil {
				t.Fatal(err)
			}
			if left != types[i&1] || right != types[(i>>1)&1] {
				t.Fatalf("row %d: unexpected storage types %s, %s", i, left, right)
			}
		}
	}

	// 1. -check reports 4 repairable and does not mutate DB.
	var checkOut bytes.Buffer
	if err := runMediaOutputRepair(ctx, []string{"-data", dataDir, "-check"}, &checkOut); err != nil {
		t.Fatal(err)
	}
	var checkReport MediaOutputRepairReport
	if err := json.Unmarshal(checkOut.Bytes(), &checkReport); err != nil {
		t.Fatal(err)
	}
	if checkReport.Summary.Total != 4 || checkReport.Summary.Repairable != 4 || checkReport.RecordPath != "" {
		t.Fatalf("unexpected check summary: %+v", checkReport.Summary)
	}

	// Simulate a stale plan. Byte-for-byte comparison must still abort the
	// entire change, including the preceding media_outputs update.
	st, err = store.Open(dataDir)
	if err != nil {
		t.Fatal(err)
	}
	stale := checkReport.Changes[0]
	stale.OldCheckReportJSON += " "
	if err := st.ApplyMediaOutputRepair(ctx, stale); err != store.ErrConflict {
		t.Fatalf("stale repair: %v", err)
	}
	st.Close()
	checkStorageTypes()

	// 2. -apply updates all 4 rows, dependent tables, and writes 0600 rollback file.
	recordPath := filepath.Join(dataDir, "repair-record.json")
	var applyOut bytes.Buffer
	if err := runMediaOutputRepair(ctx, []string{"-data", dataDir, "-apply", "-record", recordPath}, &applyOut); err != nil {
		t.Fatal(err)
	}
	var applyReport MediaOutputRepairReport
	if err := json.Unmarshal(applyOut.Bytes(), &applyReport); err != nil {
		t.Fatal(err)
	}
	if applyReport.Summary.Repaired != 4 || applyReport.RecordPath != recordPath {
		t.Fatalf("unexpected apply report: %+v", applyReport.Summary)
	}
	recStat, err := os.Lstat(recordPath)
	if err != nil || recStat.Mode().Perm() != 0o600 {
		t.Fatalf("expected 0600 rollback file, stat=%v err=%v", recStat, err)
	}

	checkStorageTypes()
	// Verify openSealedMediaOutput and dependent tables now match new identity/version.
	st, err = store.Open(dataDir)
	if err != nil {
		t.Fatal(err)
	}
	mediaRoot, err = openMediaOutputStorage(dataDir)
	if err != nil {
		t.Fatal(err)
	}
	srv = &Server{store: st, mediaOutput: mediaRoot}
	for idx, item := range items {
		chk := store.MediaCheck{ID: item.spec.taskID, AttemptID: item.spec.attemptID}
		out, err := st.GetMediaOutput(ctx, chk)
		if err != nil {
			t.Fatal(err)
		}
		if out.Identity != item.newIdent || out.Version != item.newVersion {
			t.Fatalf("mismatch after repair: got (%s,%s) want (%s,%s)", out.Identity, out.Version, item.newIdent, item.newVersion)
		}
		f, code := srv.openSealedMediaOutput(chk, out)
		if code != "" {
			t.Fatalf("openSealedMediaOutput failed after repair: %s", code)
		}
		f.Close()
		if item.spec.pubID != "" {
			videoID := strings.Repeat("v", 31) + string(rune('1'+idx))
			pub, err := st.GetVideoPublication(ctx, item.spec.pubID, videoID, "root")
			if err != nil || pub.Version != item.newVersion {
				t.Fatalf("publication version not updated: pub=%+v err=%v", pub, err)
			}
		}
		if item.spec.withRev {
			rev, err := st.ReadMediaReview(ctx, item.spec.taskID)
			if err != nil || rev.OutputVersion != item.newVersion {
				t.Fatalf("review metadata not updated: rev=%+v err=%v", rev, err)
			}
		}
		if item.spec.withMail {
			mc, err := st.AutomaticMediaCheck(ctx, "root", item.spec.taskID)
			if err != nil || mc.Report == nil || mc.Report.Evidence.Candidate.Version != item.newVersion || mc.Inputs.Candidate.ReadVersion != item.newVersion {
				t.Fatalf("media_check not updated: mc=%+v err=%v", mc, err)
			}
		}
	}
	mediaRoot.Close()
	st.Close()

	// 3. Repeated -apply is idempotent (all ok, 0 repairable).
	var repeatOut bytes.Buffer
	if err := runMediaOutputRepair(ctx, []string{"-data", dataDir, "-apply"}, &repeatOut); err != nil {
		t.Fatal(err)
	}
	var repeatReport MediaOutputRepairReport
	if err := json.Unmarshal(repeatOut.Bytes(), &repeatReport); err != nil {
		t.Fatal(err)
	}
	if repeatReport.Summary.OK != 4 || repeatReport.Summary.Repaired != 0 || repeatReport.Summary.Repairable != 0 {
		t.Fatalf("expected idempotent ok=4, got %+v", repeatReport.Summary)
	}

	// 4. -rollback restores old identity, version, check, publication, mail, and review metadata.
	var rbOut bytes.Buffer
	if err := runMediaOutputRepair(ctx, []string{"-data", dataDir, "-rollback", recordPath}, &rbOut); err != nil {
		t.Fatal(err)
	}
	var rbReport MediaOutputRepairReport
	if err := json.Unmarshal(rbOut.Bytes(), &rbReport); err != nil {
		t.Fatal(err)
	}
	checkStorageTypes()
	if rbReport.Summary.RolledBack != 4 {
		t.Fatalf("expected rolled_back=4, got %+v", rbReport.Summary)
	}
	st, err = store.Open(dataDir)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	for idx, item := range items {
		out, err := st.GetMediaOutput(ctx, store.MediaCheck{ID: item.spec.taskID, AttemptID: item.spec.attemptID})
		if err != nil {
			t.Fatal(err)
		}
		if out.Identity != item.oldIdent || out.Version != item.oldVersion {
			t.Fatalf("rollback failed for %s: got (%s,%s) want (%s,%s)", item.spec.taskID, out.Identity, out.Version, item.oldIdent, item.oldVersion)
		}
		if item.spec.pubID != "" {
			videoID := strings.Repeat("v", 31) + string(rune('1'+idx))
			pub, err := st.GetVideoPublication(ctx, item.spec.pubID, videoID, "root")
			if err != nil || pub.Version != item.oldVersion {
				t.Fatalf("publication rollback failed: pub=%+v err=%v", pub, err)
			}
		}
		if item.spec.withRev {
			rev, err := st.ReadMediaReview(ctx, item.spec.taskID)
			if err != nil || rev.OutputVersion != item.oldVersion {
				t.Fatalf("review rollback failed: rev=%+v err=%v", rev, err)
			}
		}
	}
}

func TestMediaOutputRepairRejectsUnsafeOrCorruptedFiles(t *testing.T) {
	ctx := t.Context()
	dataDir := t.TempDir()
	outDir := filepath.Join(dataDir, "media-outputs")
	if err := os.Mkdir(outDir, 0o700); err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(dataDir)
	if err != nil {
		t.Fatal(err)
	}
	st.Close()

	payload := []byte("original-payload")
	sum := sha256.Sum256(payload)
	digest := hex.EncodeToString(sum[:])

	cases := []struct {
		taskID     string
		attemptID  string
		state      string
		setup      func(path string)
		wantStatus string
		wantReason string
	}{
		{
			taskID: strings.Repeat("5", 32), attemptID: strings.Repeat("e", 32), state: "verified",
			setup: func(p string) {
				if err := os.WriteFile(p, []byte("tampered-payload"), 0o600); err != nil {
					t.Fatal(err)
				}
			},
			wantStatus: "needs_manual_review", wantReason: "sha256_mismatch",
		},
		{
			taskID: strings.Repeat("6", 32), attemptID: strings.Repeat("f", 32), state: "verified",
			setup: func(p string) {
				real := filepath.Join(dataDir, "outside.mp4")
				if err := os.WriteFile(real, payload, 0o600); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(real, p); err != nil {
					t.Fatal(err)
				}
			},
			wantStatus: "needs_manual_review", wantReason: "unsupported_file_type",
		},
		{
			taskID: strings.Repeat("7", 32), attemptID: strings.Repeat("1", 32), state: "verified",
			setup: func(p string) {
				if err := os.WriteFile(p, payload, 0o644); err != nil {
					t.Fatal(err)
				}
				if err := os.Chmod(p, 0o644); err != nil {
					t.Fatal(err)
				}
			},
			wantStatus: "needs_manual_review", wantReason: "private_file_permissions",
		},
		{
			taskID: strings.Repeat("8", 32), attemptID: strings.Repeat("2", 32), state: "receiving",
			setup: func(p string) {
				if err := os.WriteFile(p, payload, 0o600); err != nil {
					t.Fatal(err)
				}
			},
			wantStatus: "skipped", wantReason: "state_not_verified",
		},
	}

	db, err := sql.Open("sqlite", filepath.Join(dataDir, "nfm.db"))
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range cases {
		p := filepath.Join(outDir, tc.taskID+"-"+tc.attemptID+".mp4")
		tc.setup(p)
		if _, err := db.Exec(`INSERT INTO media_outputs(task_id,attempt_id,size_bytes,sha256,committed_offset,object_identity,version,state)
		 VALUES(?,?,?,?,?,?,?,?)`,
			tc.taskID, tc.attemptID, len(payload), digest, len(payload), "1:999", strings.Repeat("8", 64), tc.state); err != nil {
			t.Fatal(err)
		}
	}
	db.Close()

	var out bytes.Buffer
	if err := runMediaOutputRepair(ctx, []string{"-data", dataDir, "-apply"}, &out); err != nil {
		t.Fatal(err)
	}
	var report MediaOutputRepairReport
	if err := json.Unmarshal(out.Bytes(), &report); err != nil {
		t.Fatal(err)
	}
	if report.Summary.Repaired != 0 || report.Summary.NeedsManualReview != 3 || report.Summary.Skipped != 1 || report.RecordPath != "" {
		t.Fatalf("unexpected refusal summary: %+v", report.Summary)
	}
	byTask := map[string]MediaOutputRepairItem{}
	for _, it := range report.Items {
		byTask[it.TaskID] = it
	}
	for _, tc := range cases {
		got := byTask[tc.taskID]
		if got.Status != tc.wantStatus || got.Reason != tc.wantReason {
			t.Fatalf("task %s: got (%s,%s) want (%s,%s)", tc.taskID, got.Status, got.Reason, tc.wantStatus, tc.wantReason)
		}
	}
}
