package server

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"syscall"
	"time"

	"github.com/a01lu01/nas-file-manager-server/internal/config"
	"github.com/a01lu01/nas-file-manager-server/internal/files"
	"github.com/a01lu01/nas-file-manager-server/internal/store"
)

// MediaOutputRepairItem reports the verification or repair result for one media_outputs row.
type MediaOutputRepairItem struct {
	TaskID                string   `json:"task_id"`
	AttemptID             string   `json:"attempt_id"`
	File                  string   `json:"file"`
	Status                string   `json:"status"`
	Reason                string   `json:"reason,omitempty"`
	OldIdentity           string   `json:"old_identity,omitempty"`
	NewIdentity           string   `json:"new_identity,omitempty"`
	OldVersion            string   `json:"old_version,omitempty"`
	NewVersion            string   `json:"new_version,omitempty"`
	SizeBytes             int64    `json:"size_bytes"`
	SHA256                string   `json:"sha256,omitempty"`
	CheckUpdated          bool     `json:"check_updated,omitempty"`
	PublicationIDs        []string `json:"publication_ids,omitempty"`
	ReviewMailUpdated     bool     `json:"review_mail_updated,omitempty"`
	ReviewMetadataUpdated bool     `json:"review_metadata_updated,omitempty"`
}

// MediaOutputRepairSummary counts outcomes across all evaluated records.
type MediaOutputRepairSummary struct {
	Total             int `json:"total"`
	OK                int `json:"ok"`
	Repairable        int `json:"repairable"`
	Repaired          int `json:"repaired"`
	RolledBack        int `json:"rolled_back"`
	Skipped           int `json:"skipped"`
	NeedsManualReview int `json:"needs_manual_review"`
}

// MediaOutputRepairReport is the JSON payload emitted by repair-media-outputs and stored for rollback.
type MediaOutputRepairReport struct {
	Version    string                          `json:"version"`
	Revision   string                          `json:"revision"`
	Mode       string                          `json:"mode"`
	CreatedMS  int64                           `json:"created_ms"`
	RecordPath string                          `json:"record_path,omitempty"`
	Summary    MediaOutputRepairSummary        `json:"summary"`
	Items      []MediaOutputRepairItem         `json:"items"`
	Changes    []store.MediaOutputRepairChange `json:"changes,omitempty"`
}

// RunMediaOutputRepair handles the `nfm-server repair-media-outputs` subcommand.
func RunMediaOutputRepair(ctx context.Context, args []string) error {
	return runMediaOutputRepair(ctx, args, os.Stdout)
}

func runMediaOutputRepair(ctx context.Context, args []string, out io.Writer) error {
	flags := flag.NewFlagSet("repair-media-outputs", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	dataDir := flags.String("data", "/var/lib/nfm", "state directory containing nfm.db and media-outputs")
	checkMode := flags.Bool("check", false, "verify media outputs without modifying the database")
	applyMode := flags.Bool("apply", false, "apply verified identity repairs and write a rollback record")
	rollbackFile := flags.String("rollback", "", "rollback record JSON file produced by -apply")
	recordFile := flags.String("record", "", "path to write the 0600 rollback record during -apply")
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return fmt.Errorf("invalid_arguments")
	}
	if flags.NArg() != 0 {
		return fmt.Errorf("invalid_arguments")
	}
	selected := 0
	for _, set := range []bool{*checkMode, *applyMode, *rollbackFile != ""} {
		if set {
			selected++
		}
	}
	if selected > 1 || (*recordFile != "" && !*applyMode) {
		return fmt.Errorf("invalid_arguments")
	}

	st, err := store.Open(*dataDir)
	if err != nil {
		return err
	}
	defer st.Close()

	var report MediaOutputRepairReport
	switch {
	case *rollbackFile != "":
		report, err = rollbackMediaOutputs(ctx, st, *rollbackFile)
	default:
		report, err = verifyAndRepairMediaOutputs(ctx, st, *dataDir, *applyMode, *recordFile)
	}
	if err != nil {
		return err
	}
	encoder := json.NewEncoder(out)
	encoder.SetIndent("", "  ")
	return encoder.Encode(report)
}

func openExistingMediaOutputStorage(data string) (*files.Root, error) {
	name := filepath.Join(data, "media-outputs")
	info, err := os.Lstat(name)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if !info.IsDir() || info.Mode().Perm() != 0o700 {
		return nil, files.ErrPrivatePermissions
	}
	owner, _, ok := files.LocalOwnership(info)
	if !ok || owner != uint32(os.Geteuid()) {
		return nil, files.ErrPrivatePermissions
	}
	return files.Open(config.Root{ID: "media-output", Backend: "delegated_local", Path: name})
}

func verifyAndRepairMediaOutputs(ctx context.Context, st *store.Store, dataDir string, apply bool, recordPath string) (MediaOutputRepairReport, error) {
	mode := "check"
	if apply {
		mode = "apply"
	}
	now := time.Now().UnixMilli()
	report := MediaOutputRepairReport{
		Version:   Version,
		Revision:  BuildRevision,
		Mode:      mode,
		CreatedMS: now,
		Items:     []MediaOutputRepairItem{},
	}

	mediaRoot, err := openExistingMediaOutputStorage(dataDir)
	if err != nil {
		return report, err
	}
	if mediaRoot != nil {
		defer mediaRoot.Close()
	}

	records, err := st.ListMediaOutputs(ctx)
	if err != nil {
		return report, err
	}
	var planned []store.MediaOutputRepairChange
	for _, rec := range records {
		item, change := inspectMediaOutputRecord(ctx, st, mediaRoot, rec)
		report.Items = append(report.Items, item)
		if change != nil {
			planned = append(planned, *change)
		}
	}

	if apply && len(planned) > 0 {
		if recordPath == "" {
			recordPath = filepath.Join(dataDir, fmt.Sprintf("media-output-repair-%d.json", now))
		}
		rollbackPayload := MediaOutputRepairReport{
			Version:   Version,
			Revision:  BuildRevision,
			Mode:      "apply",
			CreatedMS: now,
			Changes:   planned,
		}
		if err := writePrivateJSON(recordPath, rollbackPayload); err != nil {
			return report, err
		}
		report.RecordPath = recordPath
		report.Changes = planned
		for i, change := range planned {
			if err := st.ApplyMediaOutputRepair(ctx, change); err != nil {
				return report, err
			}
			for j := range report.Items {
				if report.Items[j].TaskID == change.TaskID && report.Items[j].AttemptID == change.AttemptID && report.Items[j].Status == "repairable" {
					report.Items[j].Status = "repaired"
				}
			}
			_ = i
		}
	} else {
		report.Changes = planned
	}

	report.Summary = summarizeRepairItems(report.Items)
	return report, nil
}

func inspectMediaOutputRecord(ctx context.Context, st *store.Store, mediaRoot *files.Root, rec store.MediaOutputRecord) (MediaOutputRepairItem, *store.MediaOutputRepairChange) {
	name := rec.TaskID + "-" + rec.AttemptID + ".mp4"
	item := MediaOutputRepairItem{
		TaskID:      rec.TaskID,
		AttemptID:   rec.AttemptID,
		File:        name,
		OldIdentity: rec.Identity,
		OldVersion:  rec.Version,
		SizeBytes:   rec.SizeBytes,
		SHA256:      rec.SHA256,
	}
	if rec.State != "verified" {
		item.Status = "skipped"
		item.Reason = "state_not_verified"
		return item, nil
	}
	if rec.SizeBytes <= 0 || rec.Offset != rec.SizeBytes || rec.Identity == "" || rec.Version == "" {
		item.Status = "skipped"
		item.Reason = "incomplete_output"
		return item, nil
	}
	if mediaRoot == nil {
		item.Status = "needs_manual_review"
		item.Reason = "file_missing"
		return item, nil
	}
	fi, err := mediaRoot.FS.Lstat(name)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			item.Status = "needs_manual_review"
			item.Reason = "file_missing"
			return item, nil
		}
		item.Status = "needs_manual_review"
		item.Reason = files.Code(err)
		return item, nil
	}
	if !fi.Mode().IsRegular() {
		item.Status = "needs_manual_review"
		item.Reason = "unsupported_file_type"
		return item, nil
	}
	owner, nlink, ok := files.LocalOwnership(fi)
	if !ok || owner != uint32(os.Geteuid()) || nlink != 1 || fi.Mode().Perm()&0o077 != 0 {
		item.Status = "needs_manual_review"
		item.Reason = "private_file_permissions"
		return item, nil
	}
	if fi.Size() != rec.SizeBytes {
		item.Status = "needs_manual_review"
		item.Reason = "size_mismatch"
		return item, nil
	}
	digest, openedInfo, err := hashVerifiedRegularFile(mediaRoot, name, fi)
	if err != nil {
		item.Status = "needs_manual_review"
		item.Reason = files.Code(err)
		return item, nil
	}
	if digest != rec.SHA256 {
		item.Status = "needs_manual_review"
		item.Reason = "sha256_mismatch"
		return item, nil
	}
	item.NewIdentity = openedInfo.Identity
	item.NewVersion = openedInfo.Version
	if openedInfo.Identity == rec.Identity && openedInfo.Version == rec.Version {
		item.Status = "ok"
		return item, nil
	}
	change, err := st.PlanMediaOutputRepair(ctx, rec, openedInfo.Identity, openedInfo.Version)
	if err != nil {
		item.Status = "needs_manual_review"
		item.Reason = "storage_failure"
		return item, nil
	}
	item.Status = "repairable"
	item.Reason = "identity_changed_sha256_verified"
	item.CheckUpdated = change.CheckUpdated
	item.PublicationIDs = change.PublicationIDs
	item.ReviewMailUpdated = change.ReviewMailUpdated
	item.ReviewMetadataUpdated = change.ReviewMetadataUpdated
	return item, &change
}

func hashVerifiedRegularFile(mediaRoot *files.Root, name string, expectedInfo os.FileInfo) (string, files.Info, error) {
	f, opened, err := mediaRoot.OpenRegular(name)
	if err != nil {
		return "", files.Info{}, err
	}
	defer f.Close()
	if opened != files.Describe(expectedInfo) {
		return "", files.Info{}, files.ErrChanged
	}
	h := sha256.New()
	if _, err := io.CopyBuffer(h, f, make([]byte, 64<<10)); err != nil {
		return "", files.Info{}, err
	}
	after, err := f.Stat()
	if err != nil {
		return "", files.Info{}, err
	}
	described := files.Describe(after)
	if described != opened {
		return "", files.Info{}, files.ErrChanged
	}
	return hex.EncodeToString(h.Sum(nil)), described, nil
}

func rollbackMediaOutputs(ctx context.Context, st *store.Store, recordPath string) (MediaOutputRepairReport, error) {
	info, err := os.Lstat(recordPath)
	if err != nil {
		return MediaOutputRepairReport{}, err
	}
	if !info.Mode().IsRegular() {
		return MediaOutputRepairReport{}, files.ErrUnsupported
	}
	owner, _, ok := files.LocalOwnership(info)
	if !ok || owner != uint32(os.Geteuid()) || info.Mode().Perm()&0o077 != 0 {
		return MediaOutputRepairReport{}, files.ErrPrivatePermissions
	}
	raw, err := os.ReadFile(recordPath)
	if err != nil {
		return MediaOutputRepairReport{}, err
	}
	var saved MediaOutputRepairReport
	if err := json.Unmarshal(raw, &saved); err != nil {
		return MediaOutputRepairReport{}, fmt.Errorf("invalid_repair_record")
	}
	report := MediaOutputRepairReport{
		Version:    Version,
		Revision:   BuildRevision,
		Mode:       "rollback",
		CreatedMS:  time.Now().UnixMilli(),
		RecordPath: recordPath,
		Items:      make([]MediaOutputRepairItem, 0, len(saved.Changes)),
		Changes:    saved.Changes,
	}
	for i := len(saved.Changes) - 1; i >= 0; i-- {
		change := saved.Changes[i]
		if err := st.RollbackMediaOutputRepair(ctx, change); err != nil {
			return report, err
		}
		report.Items = append(report.Items, MediaOutputRepairItem{
			TaskID:                change.TaskID,
			AttemptID:             change.AttemptID,
			File:                  change.TaskID + "-" + change.AttemptID + ".mp4",
			Status:                "rolled_back",
			OldIdentity:           change.NewIdentity,
			NewIdentity:           change.OldIdentity,
			OldVersion:            change.NewVersion,
			NewVersion:            change.OldVersion,
			SizeBytes:             change.SizeBytes,
			SHA256:                change.SHA256,
			CheckUpdated:          change.CheckUpdated,
			PublicationIDs:        change.PublicationIDs,
			ReviewMailUpdated:     change.ReviewMailUpdated,
			ReviewMetadataUpdated: change.ReviewMetadataUpdated,
		})
	}
	report.Summary = summarizeRepairItems(report.Items)
	return report, nil
}

func writePrivateJSON(path string, value any) error {
	payload, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return err
	}
	payload = append(payload, '\n')
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, ".nfm-repair-*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			tmp.Close()
			os.Remove(tmpName)
		}
	}()
	if err := tmp.Chmod(0o600); err != nil {
		return err
	}
	if _, err := tmp.Write(payload); err != nil {
		return err
	}
	if err := tmp.Sync(); err != nil {
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpName, path); err != nil {
		return err
	}
	cleanup = false
	if d, err := os.OpenFile(dir, os.O_RDONLY|syscall.O_DIRECTORY, 0); err == nil {
		_ = d.Sync()
		d.Close()
	}
	return nil
}

func summarizeRepairItems(items []MediaOutputRepairItem) MediaOutputRepairSummary {
	s := MediaOutputRepairSummary{Total: len(items)}
	for _, item := range items {
		switch item.Status {
		case "ok":
			s.OK++
		case "repairable":
			s.Repairable++
		case "repaired":
			s.Repaired++
		case "rolled_back":
			s.RolledBack++
		case "skipped":
			s.Skipped++
		case "needs_manual_review":
			s.NeedsManualReview++
		}
	}
	return s
}
