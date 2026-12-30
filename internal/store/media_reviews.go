package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
)

const autoReviewPrefix = "automatic_media_review/"

type MediaReview struct {
	Decision      string `json:"decision"`
	Actor         string `json:"actor"`
	OutputVersion string `json:"output_version"`
	DecidedMS     int64  `json:"decided_ms"`
}

func (s *Store) AutomaticMediaChecks(ctx context.Context, root string, limit int) ([]MediaCheck, error) {
	return s.AutomaticMediaPage(ctx, root, limit, 0)
}

func (s *Store) AutomaticMediaPage(ctx context.Context, root string, limit, offset int) ([]MediaCheck, error) {
	return s.mediaReviewPage(ctx, root, "", limit, offset)
}

// MediaReviewPage includes the requesting owner's reported encoding results
// alongside the automatic workflow. Other owners' manual jobs stay private.
func (s *Store) MediaReviewPage(ctx context.Context, root, owner string, limit, offset int) ([]MediaCheck, error) {
	return s.mediaReviewPage(ctx, root, owner, limit, offset)
}

func (s *Store) mediaReviewPage(ctx context.Context, root, owner string, limit, offset int) ([]MediaCheck, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT "+mediaCheckColumns+` FROM media_checks
	 WHERE root_id=? AND NOT EXISTS(SELECT 1 FROM metadata WHERE key='media_release/'||media_checks.id||'/'||media_checks.attempt_id)
 AND (owner=? OR (?!='' AND owner=? AND kind='encoding' AND state='reported'
	 AND json_extract(nullif(report_json,''),'$.outcome') IN ('decoded','needs_review')
	 AND EXISTS(SELECT 1 FROM media_outputs WHERE task_id=media_checks.id AND attempt_id=media_checks.attempt_id AND state='verified')))
	 ORDER BY sequence DESC LIMIT ? OFFSET ?`, root, assessmentOwner, owner, owner, limit, offset)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var checks []MediaCheck
	for rows.Next() {
		item, err := scanMediaCheck(rows)
		if err != nil {
			return nil, err
		}
		checks = append(checks, item)
	}
	return checks, rows.Err()
}

func (s *Store) MediaReviewCheck(ctx context.Context, root, id, owner string) (MediaCheck, error) {
	return scanMediaCheck(s.db.QueryRowContext(ctx, "SELECT "+mediaCheckColumns+` FROM media_checks
	 WHERE root_id=? AND id=? AND (owner=? OR (?!='' AND owner=? AND kind='encoding'))`,
		root, id, assessmentOwner, owner, owner))
}

func (c MediaCheck) AutomaticReview() bool { return c.Owner == assessmentOwner }

func (s *Store) AutomaticMediaCheck(ctx context.Context, root, id string) (MediaCheck, error) {
	return scanMediaCheck(s.db.QueryRowContext(ctx, "SELECT "+mediaCheckColumns+" FROM media_checks WHERE owner=? AND root_id=? AND id=?", assessmentOwner, root, id))
}

func (s *Store) ReadMediaReview(ctx context.Context, id string) (MediaReview, error) {
	var review MediaReview
	var raw string
	err := s.db.QueryRowContext(ctx, "SELECT value FROM metadata WHERE key=?", autoReviewPrefix+id).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return review, nil
	}
	if err != nil {
		return review, err
	}
	return review, json.Unmarshal([]byte(raw), &review)
}

func (s *Store) SaveMediaReview(ctx context.Context, check MediaCheck, review MediaReview) error {
	if !check.AutomaticReview() && check.Owner != review.Actor {
		return ErrNotFound
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	current, err := scanMediaCheck(tx.QueryRowContext(ctx, "SELECT "+mediaCheckColumns+" FROM media_checks WHERE id=? AND owner=? AND root_id=? AND state='reported' AND "+mediaCheckCurrent, check.ID, check.Owner, check.RootID))
	if err != nil {
		return err
	}
	if current.Kind != MediaKindEncode || current.Report == nil || current.Report.Assessment != nil || current.AttemptID != check.AttemptID {
		return ErrConflict
	}
	output, err := checkedEncodingOutput(ctx, tx, current)
	if err != nil {
		return err
	}
	if review.OutputVersion != output.Version || review.Decision == "approved" && current.Report.Outcome != "decoded" && current.Report.Outcome != "needs_review" {
		return ErrConflict
	}
	raw, err := json.Marshal(review)
	if err != nil {
		return err
	}
	result, err := tx.ExecContext(ctx, "INSERT INTO metadata(key,value) VALUES(?,?) ON CONFLICT(key) DO NOTHING", autoReviewPrefix+check.ID, string(raw))
	if err != nil {
		return err
	}
	inserted, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if inserted == 0 {
		var recorded string
		if err := tx.QueryRowContext(ctx, "SELECT value FROM metadata WHERE key=?", autoReviewPrefix+check.ID).Scan(&recorded); err != nil {
			return err
		}
		var previous MediaReview
		if err := json.Unmarshal([]byte(recorded), &previous); err != nil {
			return err
		}
		if previous.Actor != review.Actor || previous.OutputVersion != review.OutputVersion || previous.Decision != review.Decision {
			return ErrConflict
		}
	}
	return tx.Commit()
}

func reviewedEncoding(ctx context.Context, db publicationQuery, owner string, video Video, checkID string) (MediaCheck, MediaOutput, error) {
	check, err := scanMediaCheck(db.QueryRowContext(ctx, "SELECT "+mediaCheckColumns+` FROM media_checks
      WHERE owner=? AND root_id=? AND kind='encoding' AND state='reported' AND (?='' OR id=?)
        AND json_extract(inputs_json,'$.Source.RootRevision')=?
        AND json_extract(inputs_json,'$.Source.Identity')=?
        AND json_extract(inputs_json,'$.Source.Version')=?
        AND json_extract(report_json,'$.outcome') IN ('decoded','needs_review')
        AND EXISTS (SELECT 1 FROM metadata m WHERE m.key=?||media_checks.id
          AND json_extract(m.value,'$.actor')=? AND json_extract(m.value,'$.decision')='approved')
        AND NOT EXISTS (SELECT 1 FROM video_replacements r
          WHERE r.video_id=? AND r.root_id=? AND r.state='pending_media_check')
        AND `+mediaCheckCurrent+" ORDER BY sequence DESC LIMIT 1",
		assessmentOwner, video.Asset.RootID, checkID, checkID, video.Asset.RootRevision, video.Asset.Identity, video.Asset.Version,
		autoReviewPrefix, owner, video.ID, video.Asset.RootID))
	if err != nil {
		return MediaCheck{}, MediaOutput{}, err
	}
	output, err := checkedEncodingOutput(ctx, db, check)
	return check, output, err
}

func (s *Store) NoticeCheck(ctx context.Context, id string) (MediaCheck, error) {
	return scanMediaCheck(s.db.QueryRowContext(ctx, "SELECT "+mediaCheckColumns+" FROM media_checks WHERE owner=? AND id=?", assessmentOwner, id))
}
