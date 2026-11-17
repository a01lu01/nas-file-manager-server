package store

import (
	"context"
	"database/sql"
	"path"
	"time"
)

// Event application is part of the monitor transaction and precedes history
// pruning. The catalog never depends on replaying retained UI history.
func applyVideoChange(ctx context.Context, tx *sql.Tx, change MonitorChange) error {
	if change.Directory {
		return nil
	}
	if change.Kind == "gap" {
		if change.Reason == "registration_window" {
			return nil
		}
		return changeVideoLocations(ctx, tx, `a.root_id=? AND a.root_revision=? AND a.created_ms<=? AND a.state IN ('tracked','location_pending')`,
			[]any{change.RootID, change.Revision, change.ObservedMS}, "needs_verification", change.Reason, "", "")
	}
	if change.OldPath == "" || change.OldParentIdentity == "" {
		return nil
	}
	where := `a.root_id=? AND a.root_revision=? AND a.parent_identity=? AND a.name=? AND a.created_ms<=? AND a.state IN ('tracked','location_pending')`
	args := []any{change.RootID, change.Revision, change.OldParentIdentity, path.Base(change.OldPath), change.ObservedMS}
	switch change.Kind {
	case "renamed", "moved":
		if change.NewPath == "" || change.NewParentIdentity == "" {
			return nil
		}
		if change.DestinationIdentity != "" {
			where += ` AND a.identity=? AND a.version=?`
			args = append(args, change.DestinationIdentity, change.DestinationVersion)
		}
		return changeVideoLocations(ctx, tx, where, args, "location_pending", "location_changed", change.NewParentIdentity, path.Base(change.NewPath))
	case "removed":
		return changeVideoLocations(ctx, tx, where, args, "missing", "source_missing", "", "")
	case "path_changed":
		return changeVideoLocations(ctx, tx, where, args, "needs_verification", "unpaired_move", "", "")
	}
	return nil
}

func applyVideoObservation(ctx context.Context, tx *sql.Tx, item MonitorCandidate) error {
	if item.State == "missing" {
		return nil
	}
	return changeVideoLocations(ctx, tx, `a.root_id=? AND a.root_revision=? AND a.identity=? AND a.version<>? AND a.created_ms<=? AND a.state IN ('tracked','location_pending')`,
		[]any{item.RootID, item.Revision, item.Identity, item.Version, item.ObservedMS}, "needs_verification", "source_changed", "", "")
}

func changeVideoLocations(ctx context.Context, tx *sql.Tx, where string, args []any, state, reason, parent, name string) error {
	selection := `SELECT a.id` + videoJoin + ` WHERE ` + where
	now := time.Now().UnixMilli()
	arguments := append([]any{now}, args...)
	if _, err := tx.ExecContext(ctx, `UPDATE videos SET mapping_revision=mapping_revision+1,updated_ms=? WHERE current_asset_id IN (`+selection+`)`, arguments...); err != nil {
		return err
	}
	statement := `UPDATE video_assets SET state=?,reason=?,updated_ms=? WHERE id IN (` + selection + `)`
	arguments = append([]any{state, reason, now}, args...)
	if parent != "" {
		statement = `UPDATE video_assets SET parent_identity=?,name=?,state=?,reason=?,updated_ms=? WHERE id IN (` + selection + `)`
		arguments = append([]any{parent, name, state, reason, now}, args...)
	}
	_, err := tx.ExecContext(ctx, statement, arguments...)
	return err
}
