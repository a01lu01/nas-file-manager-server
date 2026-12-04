package store

import (
	"context"
	"database/sql"
	"errors"
)

var ErrVideoPublicationUnavailable = errors.New("video_publication_unavailable")

// VideoPublication binds a playback version to the original asset or an exact
// sealed encoding attempt. Its identity and content binding never change.
type VideoPublication struct {
	ID, VideoID, RootID, SourceAssetID     string
	CheckID, AttemptID, Version, MediaType string
	Actor, PreviousID                      string
	SizeBytes, MappingRevision, CreatedMS  int64
}

const publicationColumns = `id,video_id,root_id,source_asset_id,check_id,attempt_id,version,media_type,
 actor,previous_id,size_bytes,mapping_revision,created_ms`

func (s *Store) migrateVideoSharing() error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	_, err = tx.Exec(`CREATE TABLE IF NOT EXISTS video_publications(
	 id TEXT PRIMARY KEY,video_id TEXT NOT NULL,root_id TEXT NOT NULL,source_asset_id TEXT NOT NULL,
	 check_id TEXT NOT NULL,attempt_id TEXT NOT NULL,version TEXT NOT NULL,media_type TEXT NOT NULL,
	 actor TEXT NOT NULL,previous_id TEXT NOT NULL,size_bytes INTEGER NOT NULL,
	 mapping_revision INTEGER NOT NULL,created_ms INTEGER NOT NULL,UNIQUE(video_id,mapping_revision));
	 CREATE TABLE IF NOT EXISTS video_shares(
	 id TEXT PRIMARY KEY,owner TEXT NOT NULL,root_id TEXT NOT NULL,video_id TEXT NOT NULL,
	 created_ms INTEGER NOT NULL,expires_ms INTEGER NOT NULL,revoked_ms INTEGER NOT NULL DEFAULT 0);
	 CREATE INDEX IF NOT EXISTS video_shares_owner ON video_shares(owner,root_id,video_id,expires_ms) WHERE revoked_ms=0;
	 PRAGMA user_version=13;`)
	if err != nil {
		return err
	}
	return tx.Commit()
}

func scanVideoPublication(row scanner) (VideoPublication, error) {
	var p VideoPublication
	err := row.Scan(&p.ID, &p.VideoID, &p.RootID, &p.SourceAssetID, &p.CheckID, &p.AttemptID, &p.Version, &p.MediaType,
		&p.Actor, &p.PreviousID, &p.SizeBytes, &p.MappingRevision, &p.CreatedMS)
	if errors.Is(err, sql.ErrNoRows) {
		err = ErrNotFound
	}
	return p, err
}

const publicationLookup = "SELECT " + publicationColumns + " FROM video_publications WHERE id=? AND video_id=? AND root_id=?"

func (s *Store) GetVideoPublication(ctx context.Context, id, videoID, rootID string) (VideoPublication, error) {
	return scanVideoPublication(s.db.QueryRowContext(ctx, publicationLookup, id, videoID, rootID))
}

type publicationQuery interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

func lookupPublicationCandidate(ctx context.Context, db publicationQuery, owner string, v Video) (MediaCheck, MediaOutput, error) {
	check, err := scanMediaCheck(db.QueryRowContext(ctx, "SELECT "+mediaCheckColumns+
		` FROM media_checks WHERE owner=? AND root_id=? AND video_id=? ORDER BY sequence DESC LIMIT 1`, owner, v.Asset.RootID, v.ID))
	if errors.Is(err, ErrNotFound) {
		return reviewedEncoding(ctx, db, owner, v, "")
	}
	if err != nil {
		return MediaCheck{}, MediaOutput{}, err
	}
	if check.Kind != MediaKindEncode || check.State != "reported" || check.Report == nil || check.Report.Outcome != "decoded" ||
		check.MappingRevision != v.MappingRevision || check.SourceAssetID != v.CurrentAssetID || check.PublishedAssetID != v.PublishedAssetID ||
		check.Inputs.Source.ReadVersion != v.Asset.ReadVersion {
		return MediaCheck{}, MediaOutput{}, ErrVideoPublicationUnavailable
	}
	var current bool
	if err := db.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM media_checks WHERE id=? AND "+mediaCheckCurrent+")", check.ID).Scan(&current); err != nil {
		return MediaCheck{}, MediaOutput{}, err
	}
	if !current {
		return MediaCheck{}, MediaOutput{}, ErrVideoPublicationUnavailable
	}
	out, err := checkedEncodingOutput(ctx, db, check)
	return check, out, err
}

func checkedEncodingOutput(ctx context.Context, db publicationQuery, check MediaCheck) (MediaOutput, error) {
	out, err := scanMediaOutput(db.QueryRowContext(ctx, mediaOutputLookup, check.ID, check.AttemptID))
	if err != nil {
		return MediaOutput{}, err
	}
	evidence := check.Report.Evidence.Candidate
	if out.State != "verified" || out.Identity == "" || out.Version == "" || out.SizeBytes < 1 || out.Offset != out.SizeBytes ||
		out.Version != evidence.Version || out.SizeBytes != evidence.SizeBytes || out.SHA256 != evidence.TransferSHA {
		return MediaOutput{}, ErrVideoPublicationUnavailable
	}
	return out, nil
}

func (s *Store) PublicationCandidate(ctx context.Context, owner string, v Video) (MediaCheck, MediaOutput, error) {
	return lookupPublicationCandidate(ctx, s.db, owner, v)
}

func currentVideoForPublication(ctx context.Context, tx *sql.Tx, expected Video) (Video, error) {
	v, err := scanVideo(tx.QueryRowContext(ctx, "SELECT "+videoColumns+videoJoin+" WHERE v.id=? AND a.root_id=?", expected.ID, expected.Asset.RootID))
	if err != nil {
		return Video{}, err
	}
	if v.MappingRevision != expected.MappingRevision || v.CurrentAssetID != expected.CurrentAssetID ||
		v.PublishedAssetID != expected.PublishedAssetID || v.Asset.State != "tracked" {
		return Video{}, ErrConflict
	}
	return v, nil
}

// PublishVideo changes the pointer and records the previous version in the
// same transaction. Physical objects are left at their verified locations.
func (s *Store) PublishVideo(ctx context.Context, expected Video, actor, checkID string, checkedOutput MediaOutput, now int64) (VideoPublication, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return VideoPublication{}, err
	}
	defer tx.Rollback()
	v, err := currentVideoForPublication(ctx, tx, expected)
	if err != nil {
		return VideoPublication{}, err
	}
	if checkID == "" && v.PublishedAssetID != "" {
		previous, err := scanVideoPublication(tx.QueryRowContext(ctx, publicationLookup, v.PublishedAssetID, v.ID, v.Asset.RootID))
		if err != nil {
			return VideoPublication{}, err
		}
		if previous.CheckID == "" && previous.Version == v.Asset.ReadVersion && previous.SourceAssetID == v.CurrentAssetID {
			return previous, nil
		}
	}
	p := VideoPublication{
		ID: ID(), VideoID: v.ID, RootID: v.Asset.RootID, SourceAssetID: v.CurrentAssetID,
		Version: v.Asset.ReadVersion, MediaType: v.Asset.MediaType, SizeBytes: v.Asset.SizeBytes,
		Actor: actor, PreviousID: v.PublishedAssetID, MappingRevision: v.MappingRevision + 1, CreatedMS: now,
	}
	if checkID != "" {
		check, output, err := lookupPublicationCandidate(ctx, tx, actor, v)
		if err != nil {
			return VideoPublication{}, err
		}
		if check.ID != checkID || output != checkedOutput {
			return VideoPublication{}, ErrConflict
		}
		p.CheckID, p.AttemptID = check.ID, check.AttemptID
		p.Version, p.SizeBytes, p.MediaType = output.Version, output.SizeBytes, "video/mp4"
	}
	if err = insertPublication(ctx, tx, p); err != nil {
		return VideoPublication{}, err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE videos SET published_asset_id=?,mapping_revision=?,updated_ms=? WHERE id=?`,
		p.ID, p.MappingRevision, now, p.VideoID); err != nil {
		return VideoPublication{}, err
	}
	return p, tx.Commit()
}

func insertPublication(ctx context.Context, tx *sql.Tx, p VideoPublication) error {
	_, err := tx.ExecContext(ctx, "INSERT INTO video_publications("+publicationColumns+") VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?)",
		p.ID, p.VideoID, p.RootID, p.SourceAssetID, p.CheckID, p.AttemptID, p.Version, p.MediaType,
		p.Actor, p.PreviousID, p.SizeBytes, p.MappingRevision, p.CreatedMS)
	return err
}
