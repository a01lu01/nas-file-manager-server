package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"path"
	"strings"

	"github.com/a01lu01/nas-file-manager-server/internal/config"
)

// WatchRemoval carries the last exact source seen before a deletion. Unlike a
// publication, it is temporary evidence and cannot cross a monitoring gap.
type WatchRemoval struct {
	AutomaticRemoval
	Source   MonitorCandidate
	Parent   string
	Mapping  int64
	MovedOut bool
}

const WatchPublisher = "nfm-watch"

func moveWatchedPath(ctx context.Context, tx *sql.Tx, c MonitorChange) error {
	if (c.Kind != "moved" && c.Kind != "renamed") || c.OldPath == "" || c.NewPath == "" || c.OldParentIdentity == "" || c.NewParentIdentity == "" {
		return nil
	}
	// Local assets keep the parent inode separately. Preserve the full path
	// too, so a later deletion is bound to the new location.
	if c.Directory {
		_, err := tx.ExecContext(ctx, `UPDATE video_assets SET path=?||substr(path,length(?)+1)
          WHERE root_id=? AND root_revision=? AND path>=? AND path<? AND created_ms<=?
          AND identity<>read_identity AND state IN ('tracked','location_pending')
          AND id IN (SELECT current_asset_id FROM videos)`, c.NewPath, c.OldPath, c.RootID, c.Revision, c.OldPath+"/", c.OldPath+"0", c.ObservedMS)
		return err
	}
	_, err := tx.ExecContext(ctx, `UPDATE video_assets SET path=? WHERE root_id=? AND root_revision=? AND path=? AND parent_identity=?
       AND identity=? AND version=? AND created_ms<=? AND state IN ('tracked','location_pending') AND identity<>read_identity`,
		c.NewPath, c.RootID, c.Revision, c.OldPath, c.OldParentIdentity, c.DestinationIdentity, c.DestinationVersion, c.ObservedMS)
	return err
}

func (j WatchRemoval) matchesRemoval(a VideoAsset) bool {
	if j.MovedOut {
		return a.State == "needs_verification" && a.Reason == "unpaired_move"
	}
	return a.State == "missing"
}

func rememberWatchRemoval(ctx context.Context, tx *sql.Tx, state MonitorState, c MonitorChange, old MonitorCandidate, rules *config.VideoRegistration) error {
	if c.Kind == "gap" {
		_, err := tx.ExecContext(ctx, "DELETE FROM watch_removals WHERE root_id=?", state.RootID)
		return err
	}
	if !isRemoval(c) || c.Directory || c.OldParentIdentity == "" || !rules.Managed(c.OldPath) ||
		state.ReconciliationPending || state.State != "watching" || c.RunID != state.RunID || old.Recording == nil ||
		old.Recording.RunID != state.RunID || old.Recording.GapCount != state.GapCount || old.State != "awaiting_verification" ||
		old.ObservedMS > c.ObservedMS || old.SizeBytes <= 0 || old.Identity == "" || old.Version == "" {
		return nil
	}
	job := WatchRemoval{AutomaticRemoval: AutomaticRemoval{VideoID: old.Recording.ID, RootID: c.RootID, Revision: c.Revision,
		Path: c.OldPath, EventID: c.ID, ObservedMS: c.ObservedMS}, Source: old, Parent: c.OldParentIdentity, MovedOut: c.Kind == "path_changed"}
	v, err := scanVideo(tx.QueryRowContext(ctx, "SELECT "+videoColumns+videoJoin+` WHERE a.root_id=? AND a.root_revision=? AND a.identity=? AND a.version=?`, c.RootID, c.Revision, old.Identity, old.Version))
	if err == nil {
		if v.Asset.Path != c.OldPath || v.Asset.ParentIdentity != job.Parent || !job.matchesRemoval(v.Asset) || v.Asset.CreatedMS > c.ObservedMS {
			return nil
		}
		p, e := currentPublication(ctx, tx, v)
		if e != nil {
			return e
		}
		if p.ID != "" && (p.CheckID != "" || p.SourceAssetID != v.CurrentAssetID || p.CreatedMS > c.ObservedMS) {
			return nil
		}
		job.VideoID, job.AssetID, job.PublicationID, job.Mapping = v.ID, v.CurrentAssetID, p.ID, v.MappingRevision
	} else if !errors.Is(err, ErrNotFound) {
		return err
	}
	body, err := json.Marshal(job)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO watch_removals(root_id,event_id,run_id,gap,video_id,evidence)
        VALUES(?,?,?,?,?,?) ON CONFLICT(root_id,video_id) DO UPDATE SET event_id=excluded.event_id,run_id=excluded.run_id,
        gap=excluded.gap,evidence=excluded.evidence,reason=''`, state.RootID, c.ID, state.RunID, state.GapCount, job.VideoID, string(body))
	return err
}

func (s *Store) WatchRemovals(ctx context.Context, st MonitorState, after string) ([]WatchRemoval, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT evidence FROM watch_removals WHERE root_id=? AND run_id=? AND gap=? AND event_id>? AND reason='' ORDER BY event_id LIMIT 8`, st.RootID, st.RunID, st.GapCount, after)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var jobs []WatchRemoval
	for rows.Next() {
		var raw string
		var j WatchRemoval
		if err := rows.Scan(&raw); err != nil {
			return nil, err
		}
		if err := json.Unmarshal([]byte(raw), &j); err != nil {
			return nil, err
		}
		jobs = append(jobs, j)
	}
	return jobs, rows.Err()
}

func (s *Store) WatchReview(ctx context.Context, j WatchRemoval, reason string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(ctx, `UPDATE watch_removals SET reason=? WHERE event_id=? AND reason=''`, reason, j.EventID); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `UPDATE video_assets SET reason=? WHERE id=? AND (state='missing' OR (state='needs_verification' AND reason='unpaired_move'))
        AND EXISTS (SELECT 1 FROM videos WHERE current_asset_id=? AND mapping_revision=?)`, reason, j.AssetID, j.AssetID, j.Mapping); err != nil {
		return err
	}
	return tx.Commit()
}

func localWatchAsset(item MonitorCandidate, parent string) VideoAsset {
	return VideoAsset{RootID: item.RootID, RootRevision: item.Revision, Identity: item.Identity, Version: item.Version, Name: path.Base(item.Path), Path: item.Path,
		ParentIdentity: parent, ReadParentIdentity: parent, ReadRevision: "watch:" + item.Revision, ReadIdentity: "watch:" + item.Identity, ReadVersion: item.Version,
		SizeBytes: item.SizeBytes, ModifiedMS: item.ModifiedMS, MediaType: config.RecordingMediaType(item.Path)}
}

// The local object proof is sufficient for tracking, never for NAS access.
// Upgrade the read fields only after the caller has opened and verified both
// objects. Re-checking an SMB-only legacy binding preserves its ID.
func bindWatchRead(ctx context.Context, tx *sql.Tx, a VideoAsset) error {
	if a.Identity == a.ReadIdentity || strings.HasPrefix(a.ReadIdentity, "watch:") {
		return nil
	}
	_, err := tx.ExecContext(ctx, `UPDATE video_assets SET read_identity=?,read_revision=?,read_version=?,read_parent_identity=?
        WHERE root_id=? AND root_revision=? AND identity=? AND version=? AND size_bytes=? AND modified_ms=?
        AND read_identity='watch:'||identity AND (read_revision='watch:'||root_revision OR read_revision=?)`,
		a.ReadIdentity, a.ReadRevision, a.ReadVersion, a.ReadParentIdentity, a.RootID, a.RootRevision, a.Identity, a.Version, a.SizeBytes, a.ModifiedMS, a.ReadRevision)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `UPDATE video_assets SET identity=?,version=?,parent_identity=?
        WHERE root_id=? AND root_revision=? AND identity=read_identity AND version=read_version AND read_revision=? AND read_identity=? AND read_version=?
        AND size_bytes=? AND modified_ms=? AND path=?`, a.Identity, a.Version, a.ParentIdentity, a.RootID, a.RootRevision, a.ReadRevision, a.ReadIdentity, a.ReadVersion, a.SizeBytes, a.ModifiedMS, a.Path)
	return err
}

func (s *Store) AdoptWatchOutput(ctx context.Context, j WatchRemoval, c MonitorCandidate, parent string, rules *config.VideoRegistration, now int64) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	raw, err := json.Marshal(j)
	if err != nil {
		return err
	}
	var live bool
	if err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM watch_removals WHERE event_id=? AND evidence=? AND reason='')`, j.EventID, string(raw)).Scan(&live); err != nil {
		return err
	}
	if !live || j.Source.Recording == nil || parent == "" || !rules.Managed(c.Path) || !rules.Managed(j.Path) || c.Identity == j.Source.Identity || c.SizeBytes < 1 {
		return ErrConflict
	}
	exact, err := automaticReplacementCandidate(ctx, tx, j.AutomaticRemoval, rules)
	if err != nil {
		return err
	}
	if exact.Recording == nil || (j.MovedOut && exact.StableSinceMS > j.ObservedMS) || exact.Recording.RunID != j.Source.Recording.RunID || exact.Recording.GapCount != j.Source.Recording.GapCount ||
		exact.Path != c.Path || exact.Identity != c.Identity || exact.Version != c.Version || exact.ID != c.ID {
		return ErrConflict
	}
	var occupied bool
	if err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM video_assets WHERE root_id=? AND root_revision=? AND identity=? AND version=?)
       OR EXISTS(SELECT 1 FROM video_replacements WHERE root_id=? AND root_revision=? AND output_identity=? AND output_version=?)
       OR EXISTS(SELECT 1 FROM monitor_candidates WHERE id=? AND json_extract(record_json,'$.State')<>'missing' AND (path<>? OR json_extract(record_json,'$.Version')<>?))`,
		j.RootID, j.Revision, c.Identity, c.Version, j.RootID, j.Revision, c.Identity, c.Version, j.Source.ID, j.Path, j.Source.Version).Scan(&occupied); err != nil {
		return err
	}
	if occupied {
		return ErrConflict
	}
	var v Video
	if j.AssetID == "" {
		v, err = insertVideo(ctx, tx, WatchPublisher, j.VideoID, localWatchAsset(j.Source, j.Parent), j.ObservedMS)
		if err != nil {
			return err
		}
		if v.ID != j.VideoID {
			return ErrConflict
		}
	} else {
		v, err = scanVideo(tx.QueryRowContext(ctx, selectVideoInRoot, j.VideoID, j.RootID))
		if err != nil {
			return err
		}
		if !j.matchesRemoval(v.Asset) || v.CurrentAssetID != j.AssetID || v.MappingRevision != j.Mapping || v.PublishedAssetID != j.PublicationID {
			return ErrConflict
		}
	}
	a := localWatchAsset(exact, parent)
	a.ReadRevision = v.Asset.ReadRevision
	updated, changed, err := publishShareSelection(ctx, tx, WatchPublisher, VideoShareSelection{Asset: a, VideoID: v.ID, MappingRevision: v.MappingRevision}, now)
	if err != nil {
		return err
	}
	if !changed {
		return ErrConflict
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO metadata(key,value) VALUES(?,?)`, "video_automatic_replacement/"+updated.PublishedAssetID, j.EventID); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `DELETE FROM watch_removals WHERE event_id=?`, j.EventID); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) ConfirmWatchRead(ctx context.Context, expected Video, asset VideoAsset) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = bindWatchRead(ctx, tx, asset); err != nil {
		return err
	}
	current, err := scanVideo(tx.QueryRowContext(ctx, selectVideoInRoot, expected.ID, asset.RootID))
	if err != nil {
		return err
	}
	if current.CurrentAssetID != expected.CurrentAssetID || current.MappingRevision != expected.MappingRevision ||
		current.Asset.Identity != asset.Identity || current.Asset.Version != asset.Version ||
		current.Asset.ReadIdentity != asset.ReadIdentity || current.Asset.ReadVersion != asset.ReadVersion ||
		current.Asset.ReadRevision != asset.ReadRevision {
		return ErrConflict
	}
	return tx.Commit()
}
