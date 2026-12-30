package store

import (
	"context"
	"encoding/json"
	"path"
)

type ReadObject struct {
	Identity string `json:"identity"`
	Version  string `json:"version"`
}

type VideoBinding struct {
	ReadObject    `json:"-"`
	VideoID       string     `json:"video_id"`
	Revision      int64      `json:"mapping_revision"`
	Current       bool       `json:"current"`
	Published     bool       `json:"published"`
	CurrentPath   string     `json:"-"`
	CurrentObject ReadObject `json:"-"`
	LocalRevision string     `json:"-"`
	PrivateOutput bool       `json:"-"`
}

func (s *Store) VideoBindings(ctx context.Context, root, readRevision string, objects []ReadObject) (map[ReadObject]VideoBinding, error) {
	bindings := make(map[ReadObject]VideoBinding, len(objects))
	if len(objects) == 0 {
		return bindings, nil
	}
	input, err := json.Marshal(objects)
	if err != nil {
		return nil, err
	}
	rows, err := s.db.QueryContext(ctx, `SELECT a.read_identity,a.read_version,v.id,v.mapping_revision,a.id=v.current_asset_id,
	 v.published_asset_id<>'',head.path,head.read_identity,head.read_version,head.root_revision,coalesce(p.check_id,'')<>''
	 FROM json_each(?) AS item
	 JOIN video_assets a ON a.root_id=? AND a.read_revision=? AND a.read_identity=json_extract(item.value,'$.identity')
	   AND a.read_version=json_extract(item.value,'$.version')
	 JOIN videos v ON v.id=a.video_id
	 JOIN video_assets head ON head.id=v.current_asset_id AND head.read_revision=a.read_revision AND head.root_revision=a.root_revision
	 LEFT JOIN video_publications p ON p.id=v.published_asset_id
	 ORDER BY a.id=v.current_asset_id`, string(input), root, readRevision)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var binding VideoBinding
		if err := rows.Scan(&binding.Identity, &binding.Version, &binding.VideoID, &binding.Revision, &binding.Current,
			&binding.Published, &binding.CurrentPath, &binding.CurrentObject.Identity, &binding.CurrentObject.Version,
			&binding.LocalRevision, &binding.PrivateOutput); err != nil {
			return nil, err
		}
		bindings[binding.ReadObject] = binding
	}
	return bindings, rows.Err()
}

func (s *Store) FileVideoReservation(ctx context.Context, output VideoAsset) (VideoReplacement, error) {
	return fileVideoReservation(ctx, s.db, output)
}

func fileVideoReservation(ctx context.Context, db publicationQuery, output VideoAsset) (VideoReplacement, error) {
	return scanVideoReplacement(db.QueryRowContext(ctx, "SELECT "+replacementColumns+` FROM video_replacements
	 WHERE root_id=? AND root_revision=? AND output_identity=? AND output_version=?
	   AND output_read_revision=? AND output_read_identity=? AND json_extract(output_json,'$.ReadVersion')=?
	   AND state='pending_media_check'`, output.RootID, output.RootRevision, output.Identity, output.Version,
		output.ReadRevision, output.ReadIdentity, output.ReadVersion))
}

// HasLocalShareBinding preserves the evidence format of a saved scoped
// registration or replacement. Ordinary SMB shares use their read identity.
func (s *Store) HasLocalShareBinding(ctx context.Context, a VideoAsset) (bool, error) {
	var found bool
	err := s.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM video_assets
	 WHERE root_id=? AND root_revision=? AND identity=? AND version=?
	  AND read_revision=? AND read_identity=? AND read_version=?)
	 OR EXISTS(SELECT 1 FROM video_replacements WHERE root_id=? AND root_revision=?
	  AND output_identity=? AND output_version=? AND output_read_revision=? AND output_read_identity=?
	  AND json_extract(output_json,'$.ReadVersion')=? AND state='pending_media_check')`,
		a.RootID, a.RootRevision, a.Identity, a.Version, a.ReadRevision, a.ReadIdentity, a.ReadVersion,
		a.RootID, a.RootRevision, a.Identity, a.Version, a.ReadRevision, a.ReadIdentity, a.ReadVersion).Scan(&found)
	return found, err
}

func (s *Store) FileVideoChoices(ctx context.Context, root, revision string, parents, stems []string) ([]Video, error) {
	basenames := make([]string, 0, len(stems))
	for _, stem := range stems {
		basenames = append(basenames, path.Base(stem))
	}
	names, err := json.Marshal(basenames)
	if err != nil {
		return nil, err
	}
	directories, err := json.Marshal(parents)
	if err != nil {
		return nil, err
	}
	paths, err := json.Marshal(stems)
	if err != nil {
		return nil, err
	}
	rows, err := s.db.QueryContext(ctx, `WITH matches(id) AS (
	 SELECT id FROM video_assets WHERE root_id=? AND root_revision=?
	  AND parent_identity IN (SELECT value FROM json_each(?))
	  AND lower(substr(name,-4)) IN ('.mov','.mp4')
	  AND substr(name,1,length(name)-4) IN (SELECT value FROM json_each(?))
	 UNION
	 SELECT id FROM video_assets WHERE root_id=? AND root_revision=?
	  AND state='location_pending' AND identity=read_identity AND version=read_version
	  AND lower(substr(path,-4)) IN ('.mov','.mp4')
	  AND substr(path,1,length(path)-4) IN (SELECT value FROM json_each(?))
	) SELECT `+videoColumns+videoJoin+` JOIN matches ON matches.id=a.id
	 ORDER BY a.name,v.id LIMIT 25`, root, revision, string(directories), string(names), root, revision, string(paths))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var choices []Video
	for rows.Next() {
		video, err := scanVideo(rows)
		if err != nil {
			return nil, err
		}
		choices = append(choices, video)
	}
	return choices, rows.Err()
}

// EnsureVideoForFile 按已核验的源片文件查找或自动登记稳定视频 ID，不触发对外发布。
func (s *Store) EnsureVideoForFile(ctx context.Context, creator string, asset VideoAsset, recordingID string, now int64) (Video, bool, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Video{}, false, err
	}
	defer tx.Rollback()
	if err = bindWatchRead(ctx, tx, asset); err != nil {
		return Video{}, false, err
	}
	bound, err := associationForAsset(ctx, tx, asset)
	if err != nil {
		return Video{}, false, err
	}
	if bound.VideoID != "" {
		v, err := scanVideo(tx.QueryRowContext(ctx, selectVideoInRoot, bound.VideoID, asset.RootID))
		if err != nil {
			return Video{}, false, err
		}
		return v, false, tx.Commit()
	}
	v, err := insertVideo(ctx, tx, creator, recordingID, asset, now)
	if err != nil {
		return Video{}, false, err
	}
	return v, true, tx.Commit()
}
