package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
)

// MediaOutputRecord represents a row in media_outputs for offline identity verification and repair.
type MediaOutputRecord struct {
	TaskID    string `json:"task_id"`
	AttemptID string `json:"attempt_id"`
	SizeBytes int64  `json:"size_bytes"`
	Offset    int64  `json:"committed_offset"`
	SHA256    string `json:"sha256"`
	Identity  string `json:"object_identity"`
	Version   string `json:"version"`
	State     string `json:"state"`
}

// MediaOutputRepairChange captures the exact before/after database state for a single output repair.
type MediaOutputRepairChange struct {
	TaskID                string   `json:"task_id"`
	AttemptID             string   `json:"attempt_id"`
	SizeBytes             int64    `json:"size_bytes"`
	SHA256                string   `json:"sha256"`
	OldIdentity           string   `json:"old_identity"`
	NewIdentity           string   `json:"new_identity"`
	OldVersion            string   `json:"old_version"`
	NewVersion            string   `json:"new_version"`
	CheckUpdated          bool     `json:"check_updated,omitempty"`
	OldCheckInputsJSON    string   `json:"old_check_inputs_json,omitempty"`
	NewCheckInputsJSON    string   `json:"new_check_inputs_json,omitempty"`
	OldCheckReportJSON    string   `json:"old_check_report_json,omitempty"`
	NewCheckReportJSON    string   `json:"new_check_report_json,omitempty"`
	PublicationIDs        []string `json:"publication_ids,omitempty"`
	ReviewMailUpdated     bool     `json:"review_mail_updated,omitempty"`
	ReviewMetadataUpdated bool     `json:"review_metadata_updated,omitempty"`
	OldReviewJSON         string   `json:"old_review_json,omitempty"`
	NewReviewJSON         string   `json:"new_review_json,omitempty"`
}

// ListMediaOutputs returns all persisted media output rows ordered deterministically.
func (s *Store) ListMediaOutputs(ctx context.Context) ([]MediaOutputRecord, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT task_id,attempt_id,size_bytes,committed_offset,sha256,object_identity,version,state
	 FROM media_outputs ORDER BY task_id,attempt_id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var items []MediaOutputRecord
	for rows.Next() {
		var item MediaOutputRecord
		if err := rows.Scan(&item.TaskID, &item.AttemptID, &item.SizeBytes, &item.Offset, &item.SHA256, &item.Identity, &item.Version, &item.State); err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return items, rows.Err()
}

// PlanMediaOutputRepair gathers all dependent database references matching the output's old version.
func (s *Store) PlanMediaOutputRepair(ctx context.Context, rec MediaOutputRecord, newIdentity, newVersion string) (MediaOutputRepairChange, error) {
	change := MediaOutputRepairChange{
		TaskID:      rec.TaskID,
		AttemptID:   rec.AttemptID,
		SizeBytes:   rec.SizeBytes,
		SHA256:      rec.SHA256,
		OldIdentity: rec.Identity,
		NewIdentity: newIdentity,
		OldVersion:  rec.Version,
		NewVersion:  newVersion,
	}
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return MediaOutputRepairChange{}, err
	}
	defer tx.Rollback()

	if err := planCheckRepair(ctx, tx, &change); err != nil {
		return MediaOutputRepairChange{}, err
	}
	rows, err := tx.QueryContext(ctx, `SELECT id FROM video_publications WHERE check_id=? AND attempt_id=? AND version=? ORDER BY id`,
		rec.TaskID, rec.AttemptID, rec.Version)
	if err != nil {
		return MediaOutputRepairChange{}, err
	}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return MediaOutputRepairChange{}, err
		}
		change.PublicationIDs = append(change.PublicationIDs, id)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return MediaOutputRepairChange{}, err
	}
	rows.Close()

	var mailCount int
	if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM media_review_mail WHERE task_id=? AND output_version=?`,
		rec.TaskID, rec.Version).Scan(&mailCount); err != nil {
		return MediaOutputRepairChange{}, err
	}
	change.ReviewMailUpdated = mailCount > 0

	var rawReview string
	err = tx.QueryRowContext(ctx, `SELECT value FROM metadata WHERE key=?`, autoReviewPrefix+rec.TaskID).Scan(&rawReview)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return MediaOutputRepairChange{}, err
	}
	if err == nil && rawReview != "" {
		var review MediaReview
		if json.Unmarshal([]byte(rawReview), &review) == nil && review.OutputVersion == rec.Version {
			review.OutputVersion = newVersion
			updatedReview, err := json.Marshal(review)
			if err != nil {
				return MediaOutputRepairChange{}, err
			}
			change.ReviewMetadataUpdated = true
			change.OldReviewJSON = rawReview
			change.NewReviewJSON = string(updatedReview)
		}
	}
	return change, nil
}

func planCheckRepair(ctx context.Context, tx *sql.Tx, change *MediaOutputRepairChange) error {
	var inputsRaw, reportRaw string
	err := tx.QueryRowContext(ctx, `SELECT inputs_json,report_json FROM media_checks WHERE id=? AND attempt_id=?`,
		change.TaskID, change.AttemptID).Scan(&inputsRaw, &reportRaw)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	var inputs MediaCheckInputs
	if err := json.Unmarshal([]byte(inputsRaw), &inputs); err != nil {
		return err
	}
	var report MediaReportRecord
	hasReport := reportRaw != ""
	if hasReport {
		if err := json.Unmarshal([]byte(reportRaw), &report); err != nil {
			return err
		}
	}
	inputsChanged := inputs.Candidate.ReadVersion == change.OldVersion
	reportChanged := hasReport && report.Evidence.Candidate.Version == change.OldVersion
	if !inputsChanged && !reportChanged {
		return nil
	}
	change.CheckUpdated = true
	change.OldCheckInputsJSON = inputsRaw
	change.NewCheckInputsJSON = inputsRaw
	if inputsChanged {
		inputs.Candidate.ReadVersion = change.NewVersion
		encoded, err := json.Marshal(inputs)
		if err != nil {
			return err
		}
		change.NewCheckInputsJSON = string(encoded)
	}
	change.OldCheckReportJSON = reportRaw
	change.NewCheckReportJSON = reportRaw
	if reportChanged {
		report.Evidence.Candidate.Version = change.NewVersion
		encoded, err := json.Marshal(report)
		if err != nil {
			return err
		}
		change.NewCheckReportJSON = string(encoded)
	}
	return nil
}

// ApplyMediaOutputRepair atomically updates a verified output's object_identity, version, and dependent references.
func (s *Store) ApplyMediaOutputRepair(ctx context.Context, change MediaOutputRepairChange) error {
	return s.execMediaOutputRepair(ctx, change, false)
}

// RollbackMediaOutputRepair atomically restores a previously repaired output and its dependent references.
func (s *Store) RollbackMediaOutputRepair(ctx context.Context, change MediaOutputRepairChange) error {
	return s.execMediaOutputRepair(ctx, change, true)
}

func (s *Store) execMediaOutputRepair(ctx context.Context, change MediaOutputRepairChange, rollback bool) error {
	fromID, toID := change.OldIdentity, change.NewIdentity
	fromVer, toVer := change.OldVersion, change.NewVersion
	fromInputs, toInputs := change.OldCheckInputsJSON, change.NewCheckInputsJSON
	fromReport, toReport := change.OldCheckReportJSON, change.NewCheckReportJSON
	fromReview, toReview := change.OldReviewJSON, change.NewReviewJSON
	if rollback {
		fromID, toID = toID, fromID
		fromVer, toVer = toVer, fromVer
		fromInputs, toInputs = toInputs, fromInputs
		fromReport, toReport = toReport, fromReport
		fromReview, toReview = toReview, fromReview
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	res, err := tx.ExecContext(ctx, `UPDATE media_outputs SET object_identity=?,version=?
	 WHERE task_id=? AND attempt_id=? AND object_identity=? AND version=? AND state='verified'`,
		toID, toVer, change.TaskID, change.AttemptID, fromID, fromVer)
	if err != nil {
		return err
	}
	if err := expectRowsAffected(res, 1); err != nil {
		return err
	}

	if change.CheckUpdated {
		// Production jobs bind marshalled JSON as []byte. Historical rows may
		// use TEXT for either column. Match exact bytes and retain each column's
		// storage class in both directions, including rollback.
		res, err := tx.ExecContext(ctx, `UPDATE media_checks SET
         inputs_json=CASE typeof(inputs_json) WHEN 'blob' THEN CAST(? AS BLOB) ELSE ? END,
         report_json=CASE typeof(report_json) WHEN 'blob' THEN CAST(? AS BLOB) ELSE ? END
         WHERE id=? AND attempt_id=? AND CAST(inputs_json AS BLOB)=? AND CAST(report_json AS BLOB)=?`,
			toInputs, toInputs, toReport, toReport, change.TaskID, change.AttemptID, []byte(fromInputs), []byte(fromReport))
		if err != nil {
			return err
		}
		if err := expectRowsAffected(res, 1); err != nil {
			return err
		}
	}

	if len(change.PublicationIDs) > 0 {
		res, err := tx.ExecContext(ctx, `UPDATE video_publications SET version=?
		 WHERE check_id=? AND attempt_id=? AND version=?`,
			toVer, change.TaskID, change.AttemptID, fromVer)
		if err != nil {
			return err
		}
		if err := expectRowsAffected(res, int64(len(change.PublicationIDs))); err != nil {
			return err
		}
	}

	if change.ReviewMailUpdated {
		res, err := tx.ExecContext(ctx, `UPDATE media_review_mail SET output_version=?
		 WHERE task_id=? AND output_version=?`,
			toVer, change.TaskID, fromVer)
		if err != nil {
			return err
		}
		if err := expectRowsAffected(res, 1); err != nil {
			return err
		}
	}

	if change.ReviewMetadataUpdated {
		res, err := tx.ExecContext(ctx, `UPDATE metadata SET value=? WHERE key=? AND value=?`,
			toReview, autoReviewPrefix+change.TaskID, fromReview)
		if err != nil {
			return err
		}
		if err := expectRowsAffected(res, 1); err != nil {
			return err
		}
	}

	return tx.Commit()
}

func expectRowsAffected(res sql.Result, expected int64) error {
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n != expected {
		return ErrConflict
	}
	return nil
}
