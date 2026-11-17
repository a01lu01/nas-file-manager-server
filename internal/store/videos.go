package store

import (
	"context"
	"database/sql"
	"errors"
	"path"
	"time"

	"github.com/a01lu01/nas-file-manager-server/internal/media"
)

type VideoAsset struct {
	ID, VideoID, RootID, RootRevision                           string
	ParentIdentity, Name, Path                                  string
	Identity, Version                                           string
	ReadRevision, ReadParentIdentity, ReadIdentity, ReadVersion string
	SizeBytes, ModifiedMS                                       int64
	MediaType                                                   string
	HeaderCheckedMS                                             int64
	State, Reason                                               string
	CreatedMS, UpdatedMS                                        int64
}

type Video struct {
	ID, Creator                           string
	CurrentAssetID, PublishedAssetID      string
	MappingRevision, CreatedMS, UpdatedMS int64
	Asset                                 VideoAsset
}

const videoColumns = `v.id,v.creator,v.current_asset_id,v.published_asset_id,v.mapping_revision,v.created_ms,v.updated_ms,
 a.id,a.root_id,a.root_revision,a.parent_identity,a.name,a.path,a.identity,a.version,
 a.read_revision,a.read_parent_identity,a.read_identity,a.read_version,a.size_bytes,a.modified_ms,
 a.media_type,a.header_checked_ms,a.state,a.reason,a.created_ms,a.updated_ms`

const videoJoin = ` FROM videos v JOIN video_assets a ON a.id=v.current_asset_id `

func scanVideo(row scanner) (Video, error) {
	var v Video
	a := &v.Asset
	err := row.Scan(&v.ID, &v.Creator, &v.CurrentAssetID, &v.PublishedAssetID, &v.MappingRevision, &v.CreatedMS, &v.UpdatedMS,
		&a.ID, &a.RootID, &a.RootRevision, &a.ParentIdentity, &a.Name, &a.Path, &a.Identity, &a.Version,
		&a.ReadRevision, &a.ReadParentIdentity, &a.ReadIdentity, &a.ReadVersion, &a.SizeBytes, &a.ModifiedMS,
		&a.MediaType, &a.HeaderCheckedMS, &a.State, &a.Reason, &a.CreatedMS, &a.UpdatedMS)
	if errors.Is(err, sql.ErrNoRows) {
		return Video{}, ErrNotFound
	}
	a.VideoID = v.ID
	return v, err
}

func (s *Store) GetVideo(ctx context.Context, root, id string) (Video, error) {
	return scanVideo(s.db.QueryRowContext(ctx, "SELECT "+videoColumns+videoJoin+" WHERE a.root_id=? AND v.id=?", root, id))
}

func (s *Store) VideoForObject(ctx context.Context, root, revision, identity, version string) (Video, error) {
	return scanVideo(s.db.QueryRowContext(ctx, "SELECT "+videoColumns+videoJoin+
		" WHERE a.root_id=? AND a.root_revision=? AND a.identity=? AND a.version=?", root, revision, identity, version))
}

func (s *Store) ListVideos(ctx context.Context, root string, before int64, id string, limit int) ([]Video, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT "+videoColumns+videoJoin+` WHERE a.root_id=?
 AND (?=0 OR v.created_ms<? OR (v.created_ms=? AND v.id<?)) ORDER BY v.created_ms DESC,v.id DESC LIMIT ?`, root, before, before, before, id, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []Video{}
	for rows.Next() {
		item, err := scanVideo(rows)
		if err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return items, rows.Err()
}

// RegisterVideo binds a logical ID to a checked source version. The source is
// recorded independently of short-lived observations and event history.
func (s *Store) RegisterVideo(ctx context.Context, creator string, expected MonitorCandidate, asset VideoAsset) (Video, bool, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Video{}, false, err
	}
	defer tx.Rollback()
	if err = checkVideoCandidate(ctx, tx, expected, asset); err != nil {
		return Video{}, false, err
	}
	previous, err := scanVideo(tx.QueryRowContext(ctx, "SELECT "+videoColumns+videoJoin+
		" WHERE a.root_id=? AND a.root_revision=? AND a.identity=? AND a.version=?", asset.RootID, asset.RootRevision, asset.Identity, asset.Version))
	if err == nil {
		if previous.Asset.ReadRevision != asset.ReadRevision || previous.Asset.ReadIdentity != asset.ReadIdentity || previous.Asset.ReadVersion != asset.ReadVersion {
			return Video{}, false, ErrConflict
		}
		return previous, false, nil
	}
	if !errors.Is(err, ErrNotFound) {
		return Video{}, false, err
	}
	now := time.Now().UnixMilli()
	video := Video{ID: ID(), Creator: creator, MappingRevision: 1, CreatedMS: now, UpdatedMS: now}
	asset.ID, asset.VideoID = ID(), video.ID
	asset.State, asset.Reason = "tracked", ""
	asset.CreatedMS, asset.UpdatedMS = now, now
	video.CurrentAssetID, video.Asset = asset.ID, asset
	_, err = tx.ExecContext(ctx, `INSERT INTO videos(id,creator,current_asset_id,published_asset_id,mapping_revision,created_ms,updated_ms) VALUES(?,?,?,'',?,?,?)`, video.ID, creator, asset.ID, video.MappingRevision, now, now)
	if err != nil {
		return Video{}, false, err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO video_assets(id,video_id,root_id,root_revision,parent_identity,name,path,identity,version,
 read_revision,read_parent_identity,read_identity,read_version,size_bytes,modified_ms,media_type,header_checked_ms,state,reason,created_ms,updated_ms)
 VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,'tracked','',?,?)`, asset.ID, video.ID, asset.RootID, asset.RootRevision, asset.ParentIdentity, asset.Name, asset.Path, asset.Identity, asset.Version,
		asset.ReadRevision, asset.ReadParentIdentity, asset.ReadIdentity, asset.ReadVersion, asset.SizeBytes, asset.ModifiedMS, asset.MediaType, asset.HeaderCheckedMS, now, now)
	if err != nil {
		return Video{}, false, err
	}
	return video, true, tx.Commit()
}

func checkVideoCandidate(ctx context.Context, tx *sql.Tx, expected MonitorCandidate, asset VideoAsset) error {
	current, err := scanMonitorCandidate(tx.QueryRowContext(ctx, `SELECT record_json FROM monitor_candidates WHERE id=? AND root_id=? AND revision=?`, expected.ID, expected.RootID, expected.Revision))
	if err != nil {
		return err
	}
	inspection := current.Inspection
	if current.State != "awaiting_verification" || current.Identity != expected.Identity || current.Version != expected.Version || current.Path != expected.Path ||
		current.SizeBytes != expected.SizeBytes || current.ModifiedMS != expected.ModifiedMS || inspection == nil ||
		inspection.LocalVersion != asset.Version || inspection.ReadVersion != asset.ReadVersion || inspection.Revision != media.InspectionRevision || inspection.Result.Status != "header_recognized" || inspection.Result.Kind != "video" ||
		asset.RootID != current.RootID || asset.RootRevision != current.Revision || asset.Identity != current.Identity || asset.Version != current.Version ||
		asset.SizeBytes != current.SizeBytes || asset.ModifiedMS != current.ModifiedMS || asset.ParentIdentity == "" || asset.ReadParentIdentity == "" || asset.ReadIdentity == "" || asset.ReadRevision == "" ||
		asset.Path != current.Path || asset.Name != path.Base(current.Path) || asset.MediaType != inspection.Result.MediaType {
		return ErrConflict
	}
	return nil
}

// ConfirmVideoLocation uses a revision check so delayed responses cannot undo a
// newer rename or a deliberate recovery. Content identities remain immutable.
func (s *Store) ConfirmVideoLocation(ctx context.Context, expected Video, asset VideoAsset, explicit bool) (Video, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Video{}, err
	}
	defer tx.Rollback()
	current, err := scanVideo(tx.QueryRowContext(ctx, "SELECT "+videoColumns+videoJoin+" WHERE v.id=?", expected.ID))
	if err != nil {
		return Video{}, err
	}
	if current.MappingRevision != expected.MappingRevision || current.CurrentAssetID != expected.CurrentAssetID {
		return Video{}, ErrConflict
	}
	old := current.Asset
	if asset.Identity != old.Identity || asset.Version != old.Version || asset.ReadIdentity != old.ReadIdentity || asset.ReadVersion != old.ReadVersion ||
		asset.RootID != old.RootID || asset.RootRevision != old.RootRevision || asset.ReadRevision != old.ReadRevision ||
		asset.SizeBytes != old.SizeBytes || asset.ModifiedMS != old.ModifiedMS || asset.ParentIdentity == "" || asset.ReadParentIdentity == "" || asset.Name == "" {
		return Video{}, ErrConflict
	}
	if !explicit && old.State != "tracked" && old.State != "location_pending" {
		return current, nil
	}
	if !explicit && (asset.ParentIdentity != old.ParentIdentity || asset.Name != old.Name) {
		return Video{}, ErrConflict
	}
	if old.ParentIdentity == asset.ParentIdentity && old.ReadParentIdentity == asset.ReadParentIdentity && old.Name == asset.Name && old.Path == asset.Path && old.State == "tracked" {
		return current, nil
	}
	now := time.Now().UnixMilli()
	_, err = tx.ExecContext(ctx, `UPDATE video_assets SET parent_identity=?,read_parent_identity=?,name=?,path=?,state='tracked',reason='',updated_ms=? WHERE id=?`, asset.ParentIdentity, asset.ReadParentIdentity, asset.Name, asset.Path, now, old.ID)
	if err != nil {
		return Video{}, err
	}
	_, err = tx.ExecContext(ctx, `UPDATE videos SET mapping_revision=mapping_revision+1,updated_ms=? WHERE id=?`, now, current.ID)
	if err != nil {
		return Video{}, err
	}
	if err = tx.Commit(); err != nil {
		return Video{}, err
	}
	return s.GetVideo(ctx, asset.RootID, current.ID)
}

func (s *Store) MarkVideoState(ctx context.Context, expected Video, state, reason string) (Video, error) {
	if state != "needs_verification" && state != "missing" {
		return Video{}, ErrConflict
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Video{}, err
	}
	defer tx.Rollback()
	current, err := scanVideo(tx.QueryRowContext(ctx, "SELECT "+videoColumns+videoJoin+" WHERE v.id=?", expected.ID))
	if err != nil {
		return Video{}, err
	}
	if current.MappingRevision != expected.MappingRevision || current.CurrentAssetID != expected.CurrentAssetID {
		return Video{}, ErrConflict
	}
	if current.Asset.State == state && current.Asset.Reason == reason {
		return current, nil
	}
	now := time.Now().UnixMilli()
	if _, err = tx.ExecContext(ctx, `UPDATE video_assets SET state=?,reason=?,updated_ms=? WHERE id=?`, state, reason, now, current.CurrentAssetID); err != nil {
		return Video{}, err
	}
	if _, err = tx.ExecContext(ctx, `UPDATE videos SET mapping_revision=mapping_revision+1,updated_ms=? WHERE id=?`, now, current.ID); err != nil {
		return Video{}, err
	}
	if err = tx.Commit(); err != nil {
		return Video{}, err
	}
	return s.GetVideo(ctx, current.Asset.RootID, current.ID)
}
