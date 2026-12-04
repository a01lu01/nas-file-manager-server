package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"

	"github.com/a01lu01/nas-file-manager-server/internal/media"
)

type MonitorInspection struct {
	LocalVersion string
	ReadVersion  string
	Revision     int
	CheckedMS    int64
	Result       media.Result
}

func scanMonitorCandidate(row scanner) (MonitorCandidate, error) {
	var body string
	if err := row.Scan(&body); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return MonitorCandidate{}, ErrNotFound
		}
		return MonitorCandidate{}, err
	}
	var item MonitorCandidate
	err := json.Unmarshal([]byte(body), &item)
	return item, err
}

func (s *Store) GetMonitorCandidate(ctx context.Context, root, revision, id string) (MonitorCandidate, error) {
	return scanMonitorCandidate(s.db.QueryRowContext(ctx,
		`SELECT record_json FROM monitor_candidates WHERE root_id=? AND revision=? AND id=?`, root, revision, id))
}

// SaveMonitorInspection updates only the inspected snapshot. A later monitor
// write must not acquire facts obtained from a different file version.
func (s *Store) SaveMonitorInspection(ctx context.Context, expected MonitorCandidate, inspection MonitorInspection) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	current, err := scanMonitorCandidate(tx.QueryRowContext(ctx,
		`SELECT record_json FROM monitor_candidates WHERE root_id=? AND revision=? AND id=?`, expected.RootID, expected.Revision, expected.ID))
	if err != nil {
		return err
	}
	if current.Identity != expected.Identity || current.Version != expected.Version || current.Path != expected.Path ||
		current.SizeBytes != expected.SizeBytes || current.ModifiedMS != expected.ModifiedMS ||
		current.State != "awaiting_verification" || inspection.LocalVersion != expected.Version {
		return ErrConflict
	}
	current.Inspection = &inspection
	body, err := json.Marshal(current)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `UPDATE monitor_candidates SET record_json=? WHERE id=?`, string(body), expected.ID)
	if err != nil {
		return err
	}
	return tx.Commit()
}
