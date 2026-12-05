package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/a01lu01/nas-file-manager-server/internal/media"
)

var (
	ErrVideoOutputInUse = errors.New("video_replacement_output_in_use")
	ErrVideoPending     = errors.New("video_replacement_pending")
	ErrVideoKept        = errors.New("video_replacement_kept")
)

const (
	VideoReplacementPending = "pending_media_check"
	VideoReplacementKept    = "kept_current"
)

type VideoReplacement struct {
	ID, VideoID, SourceAssetID, PublishedAssetID string
	MappingRevision                              int64
	Output                                       VideoAsset
	State, ProposedBy, KeptBy                    string
	CreatedMS, DecidedMS                         int64
}

const replacementColumns = `id,video_id,source_asset_id,published_asset_id,mapping_revision,output_json,state,proposed_by,kept_by,created_ms,decided_ms`
const latestReplacementSQL = "SELECT " + replacementColumns +
	" FROM video_replacements WHERE video_id=? AND root_id=? ORDER BY sequence DESC LIMIT 1"

func scanVideoReplacement(row scanner) (VideoReplacement, error) {
	var replacement VideoReplacement
	var snapshot []byte
	err := row.Scan(&replacement.ID, &replacement.VideoID, &replacement.SourceAssetID, &replacement.PublishedAssetID, &replacement.MappingRevision,
		&snapshot, &replacement.State, &replacement.ProposedBy, &replacement.KeptBy, &replacement.CreatedMS, &replacement.DecidedMS)
	if errors.Is(err, sql.ErrNoRows) {
		return VideoReplacement{}, ErrNotFound
	}
	if err != nil {
		return VideoReplacement{}, err
	}
	err = json.Unmarshal(snapshot, &replacement.Output)
	return replacement, err
}

func (s *Store) LatestVideoReplacement(ctx context.Context, root, videoID string) (VideoReplacement, error) {
	return scanVideoReplacement(s.db.QueryRowContext(ctx, latestReplacementSQL, videoID, root))
}

func (s *Store) WasVideoOutputKept(ctx context.Context, videoID string, item MonitorCandidate) (bool, error) {
	var kept bool
	err := s.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM video_replacements
	 WHERE video_id=? AND root_id=? AND root_revision=? AND output_identity=? AND output_version=? AND state='kept_current')`,
		videoID, item.RootID, item.Revision, item.Identity, item.Version).Scan(&kept)
	return kept, err
}

func videoOutputExists(ctx context.Context, tx *sql.Tx, output VideoAsset, includeAssets bool) (bool, error) {
	args := []any{output.RootID, output.RootRevision, output.Identity, output.RootID, output.ReadRevision, output.ReadIdentity}
	var exists bool
	if includeAssets {
		err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM video_assets WHERE root_id=? AND root_revision=? AND identity=?)
		 OR EXISTS(SELECT 1 FROM video_assets WHERE root_id=? AND read_revision=? AND read_identity=?)`, args...).Scan(&exists)
		if err != nil || exists {
			return exists, err
		}
	}
	err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM video_replacements
	 WHERE state='pending_media_check' AND root_id=? AND root_revision=? AND output_identity=?)
	 OR EXISTS(SELECT 1 FROM video_replacements
	 WHERE state='pending_media_check' AND root_id=? AND output_read_revision=? AND output_read_identity=?)`, args...).Scan(&exists)
	return exists, err
}

func checkReplacementVideo(ctx context.Context, tx *sql.Tx, expected Video) (Video, error) {
	current, err := scanVideo(tx.QueryRowContext(ctx, "SELECT "+videoColumns+videoJoin+" WHERE v.id=? AND a.root_id=?", expected.ID, expected.Asset.RootID))
	if err != nil {
		return Video{}, err
	}
	if current.MappingRevision != expected.MappingRevision || current.CurrentAssetID != expected.CurrentAssetID || current.PublishedAssetID != expected.PublishedAssetID {
		return Video{}, ErrConflict
	}
	return current, nil
}

func (s *Store) ProposeVideoReplacement(ctx context.Context, actor string, expected Video, item MonitorCandidate, output VideoAsset) (VideoReplacement, bool, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return VideoReplacement{}, false, err
	}
	defer tx.Rollback()
	current, err := checkReplacementVideo(ctx, tx, expected)
	if err != nil {
		return VideoReplacement{}, false, err
	}
	if output.RootID != current.Asset.RootID || output.RootRevision != current.Asset.RootRevision ||
		output.ReadRevision != current.Asset.ReadRevision || !media.IsMP4Candidate(output.Path, output.MediaType) {
		return VideoReplacement{}, false, ErrConflict
	}
	if _, err = checkedVideoCandidate(ctx, tx, item, output); err != nil {
		return VideoReplacement{}, false, err
	}
	previous, err := scanVideoReplacement(tx.QueryRowContext(ctx, "SELECT "+replacementColumns+
		" FROM video_replacements WHERE video_id=? AND root_revision=? AND output_identity=? AND output_version=?",
		current.ID, output.RootRevision, output.Identity, output.Version))
	if err == nil {
		if previous.State == VideoReplacementKept {
			return VideoReplacement{}, false, ErrVideoKept
		}
		if previous.MappingRevision != current.MappingRevision || previous.SourceAssetID != current.CurrentAssetID ||
			previous.PublishedAssetID != current.PublishedAssetID || previous.Output.ReadRevision != output.ReadRevision ||
			previous.Output.ReadIdentity != output.ReadIdentity || previous.Output.ReadVersion != output.ReadVersion {
			return VideoReplacement{}, false, ErrConflict
		}
		return previous, false, nil
	}
	if !errors.Is(err, ErrNotFound) {
		return VideoReplacement{}, false, err
	}
	var pending bool
	if err = tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM video_replacements WHERE video_id=? AND state='pending_media_check')", current.ID).Scan(&pending); err != nil {
		return VideoReplacement{}, false, err
	}
	if pending {
		return VideoReplacement{}, false, ErrVideoPending
	}
	taken, err := videoOutputExists(ctx, tx, output, true)
	if err != nil {
		return VideoReplacement{}, false, err
	}
	if taken {
		return VideoReplacement{}, false, ErrVideoOutputInUse
	}
	snapshot, err := json.Marshal(output)
	if err != nil {
		return VideoReplacement{}, false, err
	}
	result := VideoReplacement{ID: ID(), VideoID: current.ID, SourceAssetID: current.CurrentAssetID, PublishedAssetID: current.PublishedAssetID,
		MappingRevision: current.MappingRevision, Output: output, State: VideoReplacementPending, ProposedBy: actor, CreatedMS: time.Now().UnixMilli()}
	if _, err = tx.ExecContext(ctx, `INSERT INTO video_replacements(id,video_id,source_asset_id,published_asset_id,mapping_revision,root_id,
	 root_revision,output_identity,output_version,output_read_revision,output_read_identity,output_json,state,proposed_by,created_ms)
	 VALUES(?,?,?,?,?,?,?,?,?,?,?,?,'pending_media_check',?,?)`, result.ID, result.VideoID, result.SourceAssetID, result.PublishedAssetID, result.MappingRevision,
		output.RootID, output.RootRevision, output.Identity, output.Version, output.ReadRevision, output.ReadIdentity, snapshot, actor, result.CreatedMS); err != nil {
		return VideoReplacement{}, false, err
	}
	return result, true, tx.Commit()
}

func (s *Store) KeepVideoVersion(ctx context.Context, actor string, expected Video, replacementID string) (VideoReplacement, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return VideoReplacement{}, err
	}
	defer tx.Rollback()
	current, err := checkReplacementVideo(ctx, tx, expected)
	if err != nil {
		return VideoReplacement{}, err
	}
	result, err := scanVideoReplacement(tx.QueryRowContext(ctx, latestReplacementSQL, current.ID, current.Asset.RootID))
	if err != nil {
		return VideoReplacement{}, err
	}
	if result.ID != replacementID {
		return VideoReplacement{}, ErrConflict
	}
	if result.State == VideoReplacementKept {
		return result, nil
	}
	result.State, result.KeptBy, result.DecidedMS = VideoReplacementKept, actor, time.Now().UnixMilli()
	if _, err = tx.ExecContext(ctx, "UPDATE video_replacements SET state=?,kept_by=?,decided_ms=? WHERE id=?",
		result.State, result.KeptBy, result.DecidedMS, result.ID); err != nil {
		return VideoReplacement{}, err
	}
	return result, tx.Commit()
}

func (s *Store) ReopenVideoReplacement(ctx context.Context, actor string, expected Video, keptID, checkedID string, output VideoAsset) (VideoReplacement, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return VideoReplacement{}, err
	}
	defer tx.Rollback()
	video, err := checkReplacementVideo(ctx, tx, expected)
	if err != nil {
		return VideoReplacement{}, err
	}
	latest, err := scanVideoReplacement(tx.QueryRowContext(ctx, latestReplacementSQL, video.ID, video.Asset.RootID))
	if err != nil {
		return VideoReplacement{}, err
	}
	saved := latest.Output
	saved.Path = output.Path
	if latest.ID != checkedID || latest.SourceAssetID != video.CurrentAssetID || latest.PublishedAssetID != video.PublishedAssetID ||
		saved != output || !media.IsMP4Candidate(output.Path, output.MediaType) {
		return VideoReplacement{}, ErrConflict
	}
	if latest.ID != keptID {
		if latest.State != VideoReplacementPending || latest.MappingRevision != video.MappingRevision {
			return VideoReplacement{}, ErrConflict
		}
		var alreadyReopened bool
		err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM video_replacement_reopens WHERE kept_id=? AND reopened_id=?)`, keptID, latest.ID).Scan(&alreadyReopened)
		if err != nil {
			return VideoReplacement{}, err
		}
		if alreadyReopened {
			return latest, nil
		}
		return VideoReplacement{}, ErrConflict
	}
	if latest.State != VideoReplacementKept {
		return VideoReplacement{}, ErrConflict
	}
	taken, err := videoOutputExists(ctx, tx, output, true)
	if err != nil {
		return VideoReplacement{}, err
	}
	if taken {
		return VideoReplacement{}, ErrVideoOutputInUse
	}
	archived, err := json.Marshal(latest)
	if err != nil {
		return VideoReplacement{}, err
	}
	snapshot, err := json.Marshal(output)
	if err != nil {
		return VideoReplacement{}, err
	}
	result := latest
	result.ID, result.MappingRevision, result.Output = ID(), video.MappingRevision, output
	result.State, result.ProposedBy, result.KeptBy = VideoReplacementPending, actor, ""
	result.CreatedMS, result.DecidedMS = time.Now().UnixMilli(), 0
	if _, err = tx.ExecContext(ctx, `INSERT INTO video_replacement_reopens(kept_id,reopened_id,record_json) VALUES(?,?,?)`, latest.ID, result.ID, archived); err != nil {
		return VideoReplacement{}, err
	}
	if _, err = tx.ExecContext(ctx, `UPDATE video_replacements SET id=?,mapping_revision=?,output_json=?,state='pending_media_check',
	 proposed_by=?,kept_by='',created_ms=?,decided_ms=0 WHERE id=?`, result.ID, result.MappingRevision, snapshot, actor, result.CreatedMS, latest.ID); err != nil {
		return VideoReplacement{}, err
	}
	return result, tx.Commit()
}
