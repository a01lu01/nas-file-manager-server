package store

import (
	"context"
	"encoding/json"
)

// Read only reports bound to the publication's immutable input. Never
// advertise the dimensions of the original as those of an encoded output.
func (s *Store) CourseEvidence(ctx context.Context, p VideoPublication) (duration int64, width, height int, err error) {
	q := `SELECT report_json FROM media_checks WHERE video_id=? AND root_id=? AND source_asset_id=? AND state='reported' AND report_json IS NOT NULL`
	args := []any{p.VideoID, p.RootID, p.SourceAssetID}
	if p.CheckID != "" {
		q += " AND id=? AND attempt_id=?"
		args = append(args, p.CheckID, p.AttemptID)
	}
	rows, e := s.db.QueryContext(ctx, q+" ORDER BY updated_ms DESC LIMIT 12", args...)
	if e != nil {
		return 0, 0, 0, e
	}
	defer rows.Close()
	for rows.Next() {
		var raw []byte
		if e = rows.Scan(&raw); e != nil {
			return 0, 0, 0, e
		}
		var rec MediaReportRecord
		if json.Unmarshal(raw, &rec) != nil {
			continue
		}
		src := rec.Evidence.Source
		if p.CheckID != "" {
			src = rec.Evidence.Candidate
		} else if rec.Assessment != nil {
			src = rec.Assessment.Source
		}
		if src.Version != p.Version || src.SizeBytes != p.SizeBytes || src.DurationMS <= 0 {
			continue
		}
		if duration == 0 {
			duration = src.DurationMS
		}
		if p.CheckID == "" && rec.Assessment != nil && rec.Assessment.Width > 0 && rec.Assessment.Height > 0 {
			return duration, rec.Assessment.Width, rec.Assessment.Height, nil
		}
	}
	return duration, 0, 0, rows.Err()
}

// Serialize the optimistic write with publication changes. Another device
// updating the same record or a replacement being published invalidates it.
func (s *Store) SaveCourseRecord(ctx context.Context, p VideoPublication, key, before, next string) (bool, error) {
	result, e := s.db.ExecContext(ctx, `INSERT INTO metadata(key,value)
 SELECT ?,? WHERE EXISTS(SELECT 1 FROM videos WHERE id=? AND published_asset_id=? AND current_asset_id=?)
 AND (?='' OR EXISTS(SELECT 1 FROM metadata WHERE key=? AND value=?))
 ON CONFLICT(key) DO UPDATE SET value=excluded.value WHERE metadata.value=?`,
		key, next, p.VideoID, p.ID, p.SourceAssetID, before, key, before, before)
	if e != nil {
		return false, e
	}
	n, e := result.RowsAffected()
	return n == 1, e
}
