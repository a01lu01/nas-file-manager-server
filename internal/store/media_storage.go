package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"

	"github.com/a01lu01/nas-file-manager-server/internal/config"
)

// A reservation is scoped to one attempt. Never infer the absence of a
// private file from a zero offset: creation and the first commit can race.
type OutputHold struct {
	Owner, Decision, Writer string
	Saved, ApprovedAt       int64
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
 m.root_id,m.video_id,m.state,m.attempt_id,m.lease_expires_ms,m.updated_ms,m.owner,
 coalesce((SELECT value FROM metadata WHERE key='media_reclaim/'||o.task_id||'/'||o.attempt_id),''),
 EXISTS(SELECT 1 FROM videos v JOIN video_publications p ON v.published_asset_id=p.id WHERE p.check_id=o.task_id AND p.attempt_id=o.attempt_id),
 EXISTS(SELECT 1 FROM jobs j WHERE j.kind='media_place' AND j.state IN ('queued','running','stopping') AND json_extract(j.request_json,'$.media_id')=o.task_id)
 FROM media_outputs o JOIN media_checks m ON m.id=o.task_id AND m.kind='encoding' `

func scanHold(row scanner) (h OutputHold, err error) {
	err = row.Scan(&h.Task, &h.Attempt, &h.SizeBytes, &h.Offset, &h.SHA256, &h.Identity, &h.Version, &h.State,
		&h.Root, &h.Video, &h.CheckState, &h.Current, &h.Lease, &h.Updated, &h.Owner, &h.Marker, &h.Linked, &h.Busy)
	return
}

// A placement is usable for ordinary reclamation only after approval or
// independent publication. A share still referencing private bytes blocks both.
func placedHold(ctx context.Context, db publicationQuery, h *OutputHold) error {
	if h.State != "verified" || h.Linked || h.Busy || h.Current != h.Attempt || h.CheckState != "reported" {
		return nil
	}
	var decision string
	err := db.QueryRowContext(ctx, "SELECT value FROM metadata WHERE key=?", autoReviewPrefix+h.Task).Scan(&decision)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if err == nil {
		var review MediaReview
		if err = json.Unmarshal([]byte(decision), &review); err != nil {
			return err
		}
		if review.OutputVersion == h.Version {
			h.Decision = review.Decision
			if review.Decision == "approved" {
				h.ApprovedAt = review.DecidedMS
			}
		}
	}
	var target, revision, identity, version string
	err = db.QueryRowContext(ctx, `SELECT owner,root_revision,json_extract(result_json,'$.target_path'),
 json_extract(result_json,'$.target_identity'),json_extract(result_json,'$.target_version'),updated_ms FROM jobs
 WHERE kind='media_place' AND state='succeeded' AND confirmed_bytes=? AND confirmed_items=1
 AND json_extract(request_json,'$.root_id')=? AND json_extract(request_json,'$.media_id')=?
 AND json_extract(request_json,'$.media_version')=? AND json_extract(result_json,'$.phase')='copied'
 AND json_extract(result_json,'$.integrity')='sha256_readback' AND json_extract(result_json,'$.target_path')<>''
 AND json_extract(result_json,'$.target_identity')<>'' AND json_extract(result_json,'$.target_version')<>''
 ORDER BY updated_ms DESC,rowid DESC LIMIT 1`, h.SizeBytes, h.Root, h.Task, h.Version).Scan(&h.Writer, &revision, &target, &identity, &version, &h.Saved)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if h.ApprovedAt > 0 && h.Saved > 0 {
		h.Target, h.Revision, h.TargetIdentity, h.TargetVersion = target, revision, identity, version
		h.Placed = max(h.ApprovedAt, h.Saved)
		return nil
	}
	err = db.QueryRowContext(ctx, `SELECT a.path,a.read_revision,a.read_version,a.read_identity,max(j.updated_ms,p.created_ms)
 FROM videos v JOIN video_assets a ON a.id=v.current_asset_id AND a.video_id=v.id
 JOIN video_publications p ON p.id=v.published_asset_id AND p.video_id=v.id AND p.source_asset_id=a.id
 JOIN jobs j ON j.kind='media_place' AND j.state='succeeded'
 AND json_extract(j.request_json,'$.root_id')=a.root_id AND json_extract(j.result_json,'$.target_path')=a.path
 AND ((j.root_revision=a.read_revision AND json_extract(j.result_json,'$.target_version')=a.read_version
  AND json_extract(j.result_json,'$.target_identity')=a.read_identity)
 OR (j.owner=? AND json_extract(j.request_json,'$.auto_save_source')=1
  AND json_extract(j.request_json,'$.media_watch_revision')=a.root_revision
  AND json_extract(j.result_json,'$.target_version')=a.version AND json_extract(j.result_json,'$.target_identity')=a.identity))
 WHERE a.root_id=? AND a.state='tracked' AND p.check_id='' AND p.version=a.read_version
 AND a.size_bytes=? AND json_extract(j.request_json,'$.media_id')=? AND json_extract(j.request_json,'$.media_version')=?
 ORDER BY j.updated_ms DESC LIMIT 1`, AutomaticPlacementOwner, h.Root, h.SizeBytes, h.Task, h.Version).Scan(&h.Target, &h.Revision, &h.TargetVersion, &h.TargetIdentity, &h.Placed)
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
	return s.releaseOutput(ctx, expected, now, "", "", local)
}

// The settings revision is checked in the same transaction that frees the
// reservation, so saving a new policy suspends background work immediately.
func (s *Store) AutoReclaimOutput(ctx context.Context, expected OutputHold, now int64, revision string, local func() error) error {
	if revision == "" || expected.ApprovedAt == 0 || expected.Saved == 0 || expected.Placed == 0 {
		return ErrConflict
	}
	return s.releaseOutput(ctx, expected, now, revision, "", local)
}

func (s *Store) DiscardOutput(ctx context.Context, expected OutputHold, now int64, proof string, local func() error) error {
	if proof == "" || expected.Owner == assessmentOwner || expected.Owner == "" || expected.Marker != expected.Version || expected.Version == "" || expected.State != "verified" || expected.Offset != expected.SizeBytes || expected.Attempt != expected.Current || expected.CheckState != "reported" {
		return ErrConflict
	}
	return s.releaseOutput(ctx, expected, now, "", proof, local)
}

func (s *Store) releaseOutput(ctx context.Context, expected OutputHold, now int64, revision, proof string, local func() error) error {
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
	if h != expected || h.Busy || h.Linked || (proof == "" && !h.Empty(now) && (h.Marker == "" || !(h.State == "receiving" && h.Retired(now) && h.Offset < h.SizeBytes || h.Placed > 0))) {
		return ErrConflict
	}
	if revision != "" {
		var settings string
		if err = tx.QueryRowContext(ctx, "SELECT value FROM metadata WHERE key=?", settingsKey).Scan(&settings); err != nil || config.KeyHash(settings) != revision {
			return ErrConflict
		}
	}
	if h.State == "verified" {
		check, e := scanMediaCheck(tx.QueryRowContext(ctx, "SELECT "+mediaCheckColumns+" FROM media_checks WHERE id=? AND attempt_id=? AND state='reported'", h.Task, h.Attempt))
		if e != nil || check.Report == nil || check.Report.Assessment != nil || check.Report.Outcome != "decoded" && check.Report.Outcome != "needs_review" {
			return ErrConflict
		}
		if _, e = checkedEncodingOutput(ctx, tx, check); e != nil {
			return ErrConflict
		}
		state := "reclaimed"
		if proof != "" {
			state = "discarded"
		}
		if _, err = tx.ExecContext(ctx, `INSERT INTO metadata(key,value) VALUES(?,json_object('state',?,'proof',?,'bytes',?,'at',?,'automatic',?))`, OutputReleaseKey(h.Task, h.Attempt), state, proof, h.SizeBytes, now, revision != ""); err != nil {
			return err
		}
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

func OutputReleaseKey(task, attempt string) string { return "media_release/" + task + "/" + attempt }

// A stable sequence cursor bounds work even with many inaccessible shares.
type OutputRef struct {
	Task, Attempt string
	Sequence      int64
}

func (s *Store) AutoReclaimPage(ctx context.Context, after, cutoff int64) ([]OutputRef, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT m.id,m.attempt_id,m.sequence FROM media_checks m
 JOIN media_outputs o ON o.task_id=m.id AND o.attempt_id=m.attempt_id
 JOIN metadata r ON r.key='automatic_media_review/'||m.id
 WHERE m.sequence>? AND m.kind='encoding' AND m.state='reported' AND m.updated_ms<=?
 AND o.state='verified' AND json_extract(r.value,'$.decision')='approved'
 AND json_extract(r.value,'$.output_version')=o.version
 ORDER BY m.sequence LIMIT 16`, after, cutoff)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []OutputRef
	for rows.Next() {
		var item OutputRef
		if e := rows.Scan(&item.Task, &item.Attempt, &item.Sequence); e != nil {
			return nil, e
		}
		out = append(out, item)
	}
	return out, rows.Err()
}
