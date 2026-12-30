package store

import (
	"context"
	"database/sql"
	"errors"

	"github.com/a01lu01/nas-file-manager-server/internal/media"
)

type VideoShareSelection struct {
	Asset              VideoAsset
	RecordingID        string
	VideoID            string
	MappingRevision    int64
	CheckID            string
	Output             MediaOutput
	RequireReservation bool
	KeepPublication    bool
	Creation           ShareCreation
}

type SharedVideo struct {
	VideoID         string
	MappingRevision int64
	Share           VideoShare
	LinkCreated     bool
}

func currentPublication(ctx context.Context, db publicationQuery, video Video) (VideoPublication, error) {
	if video.PublishedAssetID == "" {
		return VideoPublication{}, nil
	}
	return scanVideoPublication(db.QueryRowContext(ctx, publicationLookup,
		video.PublishedAssetID, video.ID, video.Asset.RootID))
}

// ShareEncoding accepts a sealed result tied to the exact registered source.
// A location-only change can leave that result usable, including source removal.
func (s *Store) ShareEncoding(ctx context.Context, actor string, video Video, checkID string) (MediaCheck, MediaOutput, error) {
	return shareEncoding(ctx, s.db, actor, video, checkID)
}

func shareEncoding(ctx context.Context, db publicationQuery, actor string, video Video, checkID string) (MediaCheck, MediaOutput, error) {
	check, err := scanMediaCheck(db.QueryRowContext(ctx, "SELECT "+mediaCheckColumns+
		" FROM media_checks WHERE id=? AND owner=? AND root_id=? AND video_id=?", checkID, actor, video.Asset.RootID, video.ID))
	if errors.Is(err, ErrNotFound) {
		return reviewedEncoding(ctx, db, actor, video, checkID)
	}
	if err != nil {
		return MediaCheck{}, MediaOutput{}, err
	}
	if check.Kind != MediaKindEncode || check.State != "reported" || check.Report == nil || check.Report.Outcome != "decoded" ||
		check.SourceAssetID != video.CurrentAssetID || check.Inputs.Source.ReadVersion != video.Asset.ReadVersion {
		return MediaCheck{}, MediaOutput{}, ErrVideoPublicationUnavailable
	}
	published, err := currentPublication(ctx, db, video)
	if err != nil {
		return MediaCheck{}, MediaOutput{}, err
	}
	if check.PublishedAssetID != video.PublishedAssetID && published.CheckID != check.ID {
		return MediaCheck{}, MediaOutput{}, ErrVideoPublicationUnavailable
	}
	output, err := checkedEncodingOutput(ctx, db, check)
	return check, output, err
}

const selectVideoInRoot = "SELECT " + videoColumns + videoJoin + " WHERE v.id=? AND a.root_id=?"

type assetAssociation struct {
	VideoID, AssetID, ReadRevision, ReadIdentity, ReadVersion string
}

func associationForAsset(ctx context.Context, tx *sql.Tx, asset VideoAsset) (assetAssociation, error) {
	var bound assetAssociation
	err := tx.QueryRowContext(ctx, `SELECT video_id,id,read_revision,read_identity,read_version FROM video_assets
	 WHERE root_id=? AND root_revision=? AND identity=? AND version=?`,
		asset.RootID, asset.RootRevision, asset.Identity, asset.Version).
		Scan(&bound.VideoID, &bound.AssetID, &bound.ReadRevision, &bound.ReadIdentity, &bound.ReadVersion)
	if errors.Is(err, sql.ErrNoRows) {
		return assetAssociation{}, nil
	}
	if err == nil && (bound.ReadRevision != asset.ReadRevision || bound.ReadIdentity != asset.ReadIdentity || bound.ReadVersion != asset.ReadVersion) {
		return assetAssociation{}, ErrConflict
	}
	return bound, err
}

// ShareVideoFile couples the publication pointer and link in a single write.
// The caller must have verified the selected file or sealed output first.
func (s *Store) ShareVideoFile(ctx context.Context, actor string, selected VideoShareSelection, now, expires int64) (SharedVideo, bool, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return SharedVideo{}, false, err
	}
	defer tx.Rollback()
	existingID, err := lookupShareCreation(ctx, tx, actor, "video", selected.Creation)
	if err != nil {
		return SharedVideo{}, false, err
	}
	if existingID != "" {
		share, err := scanVideoShare(tx.QueryRowContext(ctx, "SELECT "+shareColumns+" FROM video_shares WHERE id=? AND revoked_ms=0 AND expires_ms>?", existingID, now))
		if err != nil {
			return SharedVideo{}, false, err
		}
		v, err := scanVideo(tx.QueryRowContext(ctx, selectVideoInRoot, share.VideoID, share.RootID))
		return SharedVideo{VideoID: share.VideoID, MappingRevision: v.MappingRevision, Share: share}, false, err
	}
	v, updated, err := publishShareSelection(ctx, tx, actor, selected, now)
	if err != nil {
		return SharedVideo{}, false, err
	}
	if expires <= now {
		return SharedVideo{}, false, ErrVideoPublicationUnavailable
	}
	share, created, err := createVideoShare(ctx, tx, v, actor, now, expires, selected.Creation)
	if err != nil {
		return SharedVideo{}, false, err
	}
	result := SharedVideo{VideoID: v.ID, MappingRevision: v.MappingRevision, Share: share, LinkCreated: created}
	return result, created || updated, tx.Commit()
}

func publishShareSelection(ctx context.Context, tx *sql.Tx, actor string, selected VideoShareSelection, now int64) (Video, bool, error) {
	asset := selected.Asset
	var bound assetAssociation
	var err error
	id := selected.VideoID
	if selected.CheckID == "" {
		if err = bindWatchRead(ctx, tx, asset); err != nil {
			return Video{}, false, err
		}
		bound, err = associationForAsset(ctx, tx, asset)
		if err != nil {
			return Video{}, false, err
		}
		if id == "" {
			id = bound.VideoID
		}
	}
	var v Video
	if id == "" {
		v, err = insertVideo(ctx, tx, actor, selected.RecordingID, asset, now)
	} else {
		v, err = scanVideo(tx.QueryRowContext(ctx, selectVideoInRoot, id, asset.RootID))
	}
	if err != nil {
		return Video{}, false, err
	}
	if v.Asset.RootRevision != asset.RootRevision || v.Asset.ReadRevision != asset.ReadRevision {
		return Video{}, false, ErrConflict
	}

	previous, err := currentPublication(ctx, tx, v)
	if err != nil {
		return Video{}, false, err
	}
	if selected.CheckID != "" {
		check, output, err := shareEncoding(ctx, tx, actor, v, selected.CheckID)
		if err != nil {
			return Video{}, false, err
		}
		if output != selected.Output {
			return Video{}, false, ErrConflict
		}
		if previous.CheckID == check.ID && previous.Version == output.Version && previous.Actor == actor {
			return v, false, nil
		}
		if v.MappingRevision != selected.MappingRevision {
			return Video{}, false, ErrConflict
		}
		p := VideoPublication{SourceAssetID: v.CurrentAssetID, CheckID: check.ID, AttemptID: check.AttemptID,
			Version: output.Version, MediaType: "video/mp4", SizeBytes: output.SizeBytes}
		return writeSharePublication(ctx, tx, v, p, actor, now)
	}

	sameAsset := v.Asset.Identity == asset.Identity && v.Asset.Version == asset.Version &&
		v.Asset.ReadIdentity == asset.ReadIdentity && v.Asset.ReadVersion == asset.ReadVersion
	if sameAsset && previous.ID != "" && previous.SourceAssetID == v.CurrentAssetID &&
		(selected.KeepPublication || previous.CheckID == "" && (previous.Version == asset.ReadVersion || previous.Version == asset.Version)) {
		return v, false, nil
	}
	if (selected.VideoID != "" && v.MappingRevision != selected.MappingRevision) ||
		(selected.VideoID == "" && previous.ID != "") {
		return Video{}, false, ErrConflict
	}
	if !sameAsset {
		if selected.VideoID == "" || (bound.AssetID == "" && !media.IsMP4Candidate(asset.Path, asset.MediaType)) {
			return Video{}, false, ErrConflict
		}
		if bound.VideoID != "" && bound.VideoID != v.ID {
			return Video{}, false, ErrVideoOutputInUse
		}
	}
	if selected.RequireReservation {
		// A different source now occupies the old path. Confirm the exact saved
		// output and source asset under the same transaction as publication.
		reservation, err := fileVideoReservation(ctx, tx, asset)
		if errors.Is(err, ErrNotFound) {
			return Video{}, false, ErrConflict
		}
		if err != nil {
			return Video{}, false, err
		}
		if reservation.VideoID != v.ID || reservation.SourceAssetID != v.CurrentAssetID {
			return Video{}, false, ErrConflict
		}
	}
	if err := allowPlaybackAsset(ctx, tx, v.ID, asset); err != nil {
		return Video{}, false, err
	}
	if !sameAsset && bound.AssetID == "" {
		added, err := insertVideoAsset(ctx, tx, v.ID, asset, now)
		if err != nil {
			return Video{}, false, err
		}
		bound.AssetID = added.ID
	}
	asset.ID = v.CurrentAssetID
	if !sameAsset {
		asset.ID = bound.AssetID
	}
	if _, err := tx.ExecContext(ctx, `UPDATE video_assets SET parent_identity=?,read_parent_identity=?,path=?,name=?,state='tracked',reason='',updated_ms=? WHERE id=?`,
		asset.ParentIdentity, asset.ReadParentIdentity, asset.Path, asset.Name, now, asset.ID); err != nil {
		return Video{}, false, err
	}
	// The publication and asset retain the evidence of the adopted candidate.
	// Remove its active reservation so subsequent versions can be proposed.
	if _, err := tx.ExecContext(ctx, `DELETE FROM video_replacements WHERE video_id=? AND state='pending_media_check'
	 AND root_revision=? AND output_identity=? AND output_version=?`, v.ID, asset.RootRevision, asset.Identity, asset.Version); err != nil {
		return Video{}, false, err
	}
	v.CurrentAssetID, v.Asset = asset.ID, asset
	p := VideoPublication{SourceAssetID: asset.ID, Version: asset.ReadVersion, MediaType: asset.MediaType, SizeBytes: asset.SizeBytes}
	return writeSharePublication(ctx, tx, v, p, actor, now)
}

func allowPlaybackAsset(ctx context.Context, tx *sql.Tx, videoID string, a VideoAsset) error {
	var taken bool
	err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM video_assets WHERE video_id<>? AND root_id=? AND root_revision=? AND identity=?)
	  OR EXISTS(SELECT 1 FROM video_assets WHERE video_id<>? AND root_id=? AND read_revision=? AND read_identity=?)
	  OR EXISTS(SELECT 1 FROM video_replacements WHERE video_id<>? AND state='pending_media_check' AND root_id=? AND root_revision=? AND output_identity=?)
	  OR EXISTS(SELECT 1 FROM video_replacements WHERE video_id<>? AND state='pending_media_check' AND root_id=? AND output_read_revision=? AND output_read_identity=?)`,
		videoID, a.RootID, a.RootRevision, a.Identity, videoID, a.RootID, a.ReadRevision, a.ReadIdentity,
		videoID, a.RootID, a.RootRevision, a.Identity, videoID, a.RootID, a.ReadRevision, a.ReadIdentity).Scan(&taken)
	if err != nil {
		return err
	}
	if taken {
		return ErrVideoOutputInUse
	}
	return nil
}

func writeSharePublication(ctx context.Context, tx *sql.Tx, v Video, p VideoPublication, actor string, now int64) (Video, bool, error) {
	p.ID, p.VideoID, p.RootID, p.Actor = ID(), v.ID, v.Asset.RootID, actor
	p.PreviousID, p.MappingRevision, p.CreatedMS = v.PublishedAssetID, v.MappingRevision+1, now
	if err := insertPublication(ctx, tx, p); err != nil {
		return Video{}, false, err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE videos SET current_asset_id=?,published_asset_id=?,mapping_revision=?,updated_ms=? WHERE id=?`,
		v.CurrentAssetID, p.ID, p.MappingRevision, now, v.ID); err != nil {
		return Video{}, false, err
	}
	// Publishing the unchanged original for the first time is not a change
	// to the input of an in-flight encoding or verification.
	if p.PreviousID == "" && p.CheckID == "" {
		if _, err := tx.ExecContext(ctx, `UPDATE media_checks SET published_asset_id=?,mapping_revision=?
          WHERE video_id=? AND source_asset_id=? AND mapping_revision=? AND published_asset_id=''
            AND state IN ('queued','leased','reported')`, p.ID, p.MappingRevision, v.ID, p.SourceAssetID, v.MappingRevision); err != nil {
			return Video{}, false, err
		}
	}
	if _, err := tx.ExecContext(ctx, "DELETE FROM video_automatic_removals WHERE video_id=?", v.ID); err != nil {
		return Video{}, false, err
	}
	v.PublishedAssetID, v.MappingRevision, v.UpdatedMS = p.ID, p.MappingRevision, now
	return v, true, nil
}
