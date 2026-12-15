package store

import (
	"context"
	"database/sql"
	"errors"
)

// A reservation is scoped to one attempt. Never infer the absence of a
// private file from a zero offset: creation and the first commit can race.
type OutputHold struct {
	MediaOutput
	Task, Attempt, Root, CheckState, Current, Video, Marker string
	Lease, Updated                                          int64
	Linked, Busy                                            bool
	Target, Revision, TargetVersion, TargetIdentity         string
	Placed                                                  int64
}
type OutputUsage struct {
	Count     int64 `json:"count"`
	Reserved  int64 `json:"reserved"`
	Written   int64 `json:"written"`
	Receiving int64 `json:"receiving"`
	Verified  int64 `json:"verified"`
}

func (s *Store) OutputUsage(ctx context.Context) (u OutputUsage, err error) {
	err = s.db.QueryRowContext(ctx, `SELECT count(*),coalesce(sum(size_bytes),0),coalesce(sum(committed_offset),0),
 coalesce(sum(iif(state='receiving',size_bytes,0)),0),coalesce(sum(iif(state='verified',size_bytes,0)),0) FROM media_outputs`).Scan(&u.Count, &u.Reserved, &u.Written, &u.Receiving, &u.Verified)
	return
}
func (h OutputHold) Retired(now int64) bool {
	return h.Attempt != h.Current || h.CheckState == "leased" && h.Lease <= now || h.CheckState == "cancelled" || h.CheckState == "invalidated" || h.CheckState == "attempts_exhausted" || h.CheckState == "queued"
}
func (h OutputHold) Empty(now int64) bool {
	return h.Retired(now) && h.State == "receiving" && h.Offset == 0 && h.Identity == "" && h.Version == "" && !h.Linked && !h.Busy
}
func (h OutputHold) Key() string { return "media_reclaim/" + h.Task + "/" + h.Attempt }

const holdColumns = `SELECT o.task_id,o.attempt_id,o.size_bytes,o.committed_offset,o.sha256,o.object_identity,o.version,o.state,
 m.root_id,m.video_id,m.state,m.attempt_id,m.lease_expires_ms,m.updated_ms,
 coalesce((SELECT value FROM metadata WHERE key='media_reclaim/'||o.task_id||'/'||o.attempt_id),''),
 EXISTS(SELECT 1 FROM videos v JOIN video_publications p ON v.published_asset_id=p.id WHERE p.check_id=o.task_id AND p.attempt_id=o.attempt_id),
 EXISTS(SELECT 1 FROM jobs j WHERE j.kind='media_place' AND j.state IN ('queued','running','stopping') AND json_extract(j.request_json,'$.media_id')=o.task_id)
 FROM media_outputs o JOIN media_checks m ON m.id=o.task_id AND m.kind='encoding' `

func scanHold(row scanner) (h OutputHold, err error) {
	err = row.Scan(&h.Task, &h.Attempt, &h.SizeBytes, &h.Offset, &h.SHA256, &h.Identity, &h.Version, &h.State,
		&h.Root, &h.Video, &h.CheckState, &h.Current, &h.Lease, &h.Updated, &h.Marker, &h.Linked, &h.Busy)
	return
}

// Require an independently placed and currently published NAS asset. A
// successful copy alone cannot retire an output still serving a share.
func placedHold(ctx context.Context, db publicationQuery, h *OutputHold) error {
	if h.State != "verified" || h.Linked || h.Busy || h.Current != h.Attempt || h.CheckState != "reported" {
		return nil
	}
	err := db.QueryRowContext(ctx, `SELECT a.path,a.read_revision,a.read_version,a.read_identity,max(j.updated_ms,p.created_ms)
 FROM videos v JOIN video_assets a ON a.id=v.current_asset_id AND a.video_id=v.id
 JOIN video_publications p ON p.id=v.published_asset_id AND p.video_id=v.id AND p.source_asset_id=a.id
 JOIN jobs j ON j.root_revision=a.read_revision AND j.kind='media_place' AND j.state='succeeded'
 WHERE a.root_id=? AND a.state='tracked' AND p.check_id='' AND p.version=a.read_version
 AND a.size_bytes=? AND json_extract(j.request_json,'$.media_id')=? AND json_extract(j.request_json,'$.media_version')=?
 AND json_extract(j.request_json,'$.root_id')=a.root_id AND json_extract(j.result_json,'$.target_path')=a.path
 AND json_extract(j.result_json,'$.target_version')=a.read_version AND json_extract(j.result_json,'$.target_identity')=a.read_identity
 ORDER BY j.updated_ms DESC LIMIT 1`, h.Root, h.SizeBytes, h.Task, h.Version).Scan(&h.Target, &h.Revision, &h.TargetVersion, &h.TargetIdentity, &h.Placed)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	return err
}
func (s *Store) OutputHolds(ctx context.Context, offset, limit int, expiredAt int64) ([]OutputHold, error) {
	q := holdColumns
	args := []any{}
	if expiredAt > 0 {
		q += `WHERE o.state='receiving' AND o.committed_offset=0 AND o.object_identity='' AND o.version='' AND
 (m.attempt_id<>o.attempt_id OR m.state IN ('queued','cancelled','invalidated','attempts_exhausted') OR (m.state='leased' AND m.lease_expires_ms<=?)) `
		args = append(args, expiredAt)
	}
	rows, err := s.db.QueryContext(ctx, q+"ORDER BY o.rowid DESC LIMIT ? OFFSET ?", append(args, limit, offset)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var list []OutputHold
	for rows.Next() {
		h, err := scanHold(rows)
		if err != nil {
			return nil, err
		}
		list = append(list, h)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for i := range list {
		if err := placedHold(ctx, s.db, &list[i]); err != nil {
			return nil, err
		}
	}
	return list, nil
}

const oneHold = holdColumns + "WHERE o.task_id=? AND o.attempt_id=?"

func (s *Store) OutputHold(ctx context.Context, task, attempt string) (OutputHold, error) {
	h, err := scanHold(s.db.QueryRowContext(ctx, oneHold, task, attempt))
	if err != nil {
		return h, err
	}
	return h, placedHold(ctx, s.db, &h)
}

// Revalidate the complete snapshot under the same transaction as releasing
// capacity. The callback only touches the local private directory. A durable
// intent left by a crash requires a fresh preview and explicit confirmation.
func (s *Store) ReclaimOutput(ctx context.Context, expected OutputHold, now int64, local func() error) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	h, err := scanHold(tx.QueryRowContext(ctx, oneHold, expected.Task, expected.Attempt))
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	if err = placedHold(ctx, tx, &h); err != nil {
		return err
	}
	if h != expected || h.Busy || h.Linked || (!h.Empty(now) && (h.Marker == "" || !(h.State == "receiving" && h.Retired(now) && h.Offset < h.SizeBytes || h.Placed > 0))) {
		return ErrConflict
	}
	if err = local(); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, "DELETE FROM media_outputs WHERE task_id=? AND attempt_id=?", h.Task, h.Attempt); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, "DELETE FROM metadata WHERE key=?", h.Key()); err != nil {
		return err
	}
	return tx.Commit()
}
