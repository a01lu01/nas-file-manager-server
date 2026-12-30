package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"

	"github.com/a01lu01/nas-file-manager-server/internal/config"
)

type AutomaticRemoval struct {
	VideoID, RootID, Revision, AssetID, PublicationID, Path, EventID string
	ObservedMS                                                       int64
}

const removalColumns = "r.video_id,r.root_id,r.root_revision,r.asset_id,r.publication_id,r.source_path,r.event_id,r.observed_ms"
const validRemovalJoin = ` FROM video_automatic_removals r
 JOIN videos v ON v.id=r.video_id AND v.current_asset_id=r.asset_id AND v.published_asset_id=r.publication_id
 JOIN video_assets a ON a.id=r.asset_id AND a.path=r.source_path AND a.root_revision=r.root_revision
 JOIN video_publications p ON p.id=r.publication_id AND p.source_asset_id=a.id AND p.check_id=''
 WHERE EXISTS(SELECT 1 FROM video_shares s WHERE s.video_id=v.id AND s.root_id=r.root_id AND s.owner=p.actor
  AND s.revoked_ms=0 AND s.expires_ms>?)`

func scanAutomaticRemoval(row scanner) (AutomaticRemoval, error) {
	var removal AutomaticRemoval
	err := row.Scan(&removal.VideoID, &removal.RootID, &removal.Revision, &removal.AssetID, &removal.PublicationID,
		&removal.Path, &removal.EventID, &removal.ObservedMS)
	if errors.Is(err, sql.ErrNoRows) {
		err = ErrNotFound
	}
	return removal, err
}

func isRemoval(change MonitorChange) bool {
	return change.Kind == "removed" ||
		(change.Kind == "path_changed" && change.Reason == "unpaired_move" && change.NewPath == "")
}

func rememberAutomaticRemoval(ctx context.Context, tx *sql.Tx, change MonitorChange, rules *config.VideoRegistration) error {
	if !isRemoval(change) || change.Directory || change.OldPath == "" || change.OldParentIdentity == "" {
		return nil
	}
	sameDirectory, mapped := rules.AutomaticOutputStems(change.OldPath)
	if len(sameDirectory)+len(mapped) == 0 {
		return nil
	}
	_, err := tx.ExecContext(ctx, `INSERT INTO video_automatic_removals(video_id,root_id,root_revision,asset_id,publication_id,source_path,event_id,observed_ms)
	 SELECT v.id,a.root_id,a.root_revision,a.id,p.id,a.path,?,? FROM video_assets a
	 JOIN videos v ON v.current_asset_id=a.id
	 JOIN video_publications p ON p.id=v.published_asset_id AND p.source_asset_id=a.id AND p.check_id=''
	 WHERE a.root_id=? AND a.root_revision=? AND a.path=? AND a.created_ms<=? AND p.created_ms<=?
	   AND EXISTS(SELECT 1 FROM video_shares s WHERE s.video_id=v.id AND s.owner=p.actor AND s.root_id=a.root_id
	    AND s.revoked_ms=0 AND s.expires_ms>?)
	 ON CONFLICT(video_id) DO UPDATE SET root_revision=excluded.root_revision,asset_id=excluded.asset_id,
	  publication_id=excluded.publication_id,source_path=excluded.source_path,event_id=excluded.event_id,observed_ms=excluded.observed_ms
	 WHERE excluded.observed_ms>=video_automatic_removals.observed_ms`,
		change.ID, change.ObservedMS, change.RootID, change.Revision, change.OldPath, change.ObservedMS, change.ObservedMS, change.ObservedMS)
	return err
}

func (s *Store) AutomaticRemovals(ctx context.Context, root, revision, after string, now int64) ([]AutomaticRemoval, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT "+removalColumns+validRemovalJoin+`
	 AND r.root_id=? AND r.root_revision=? AND r.video_id>? ORDER BY r.video_id LIMIT 8`, now, root, revision, after)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var removals []AutomaticRemoval
	for rows.Next() {
		removal, err := scanAutomaticRemoval(rows)
		if err != nil {
			return nil, err
		}
		removals = append(removals, removal)
	}
	return removals, rows.Err()
}

func (s *Store) ForgetAutomaticRemoval(ctx context.Context, removal AutomaticRemoval) error {
	_, err := s.db.ExecContext(ctx, "DELETE FROM video_automatic_removals WHERE video_id=? AND event_id=?", removal.VideoID, removal.EventID)
	return err
}

func (s *Store) AutomaticReplacementCandidate(ctx context.Context, removal AutomaticRemoval, rules *config.VideoRegistration) (MonitorCandidate, error) {
	return automaticReplacementCandidate(ctx, s.db, removal, rules)
}

type automaticReplacementQuery interface {
	publicationQuery
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}

func automaticReplacementCandidate(ctx context.Context, db automaticReplacementQuery, removal AutomaticRemoval, rules *config.VideoRegistration) (MonitorCandidate, error) {
	sameDirectory, mapped := rules.AutomaticOutputStems(removal.Path)
	if len(sameDirectory)+len(mapped) == 0 {
		return MonitorCandidate{}, ErrNotFound
	}
	names, err := json.Marshal(slices.Concat(sameDirectory, mapped))
	if err != nil {
		return MonitorCandidate{}, err
	}
	preferred, err := json.Marshal(sameDirectory)
	if err != nil {
		return MonitorCandidate{}, err
	}
	rows, err := db.QueryContext(ctx, `SELECT record_json,
	  CASE WHEN substr(path,1,length(path)-4) IN (SELECT value FROM json_each(?)) THEN 0 ELSE 1 END AS priority
	 FROM monitor_candidates
	 WHERE root_id=? AND revision=? AND path<>?
	  AND lower(substr(path,-4)) IN ('.mov','.mp4') AND lower(substr(path,-4))='.mp4'
	  AND substr(path,1,length(path)-4) IN (SELECT value FROM json_each(?))
	  AND json_extract(record_json,'$.State')<>'missing' ORDER BY priority LIMIT 2`,
		string(preferred), removal.RootID, removal.Revision, removal.Path, string(names))
	if err != nil {
		return MonitorCandidate{}, err
	}
	var target MonitorCandidate
	bestPriority := -1
	matching := 0
	for rows.Next() {
		var body string
		var priority int
		if err := rows.Scan(&body, &priority); err != nil {
			rows.Close()
			return MonitorCandidate{}, err
		}
		if bestPriority < 0 {
			if err := json.Unmarshal([]byte(body), &target); err != nil {
				rows.Close()
				return MonitorCandidate{}, err
			}
			bestPriority = priority
		}
		if priority == bestPriority {
			matching++
		}
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return MonitorCandidate{}, err
	}
	if matching > 1 && rules.Managed(removal.Path) {
		return MonitorCandidate{}, ErrConflict
	}
	if matching != 1 || target.State != "awaiting_verification" || target.Recording == nil ||
		(!target.WriteClosed && target.Signal != "closed") {
		return MonitorCandidate{}, ErrNotFound
	}
	sources, err := json.Marshal(rules.AutomaticSourceStems(target.Path))
	if err != nil {
		return MonitorCandidate{}, err
	}
	var competing bool
	err = db.QueryRowContext(ctx, `SELECT EXISTS(
	 SELECT 1 FROM video_assets a JOIN videos v ON v.current_asset_id=a.id
	 WHERE a.root_id=? AND a.root_revision=? AND v.id<>? AND lower(substr(a.path,-4)) IN ('.mov','.mp4')
	  AND substr(a.path,1,length(a.path)-4) IN (SELECT value FROM json_each(?))
	) OR EXISTS(
	 SELECT 1 FROM monitor_candidates WHERE root_id=? AND revision=? AND path<>? AND path<>?
	  AND lower(substr(path,-4)) IN ('.mov','.mp4')
	  AND substr(path,1,length(path)-4) IN (SELECT value FROM json_each(?))
	  AND json_extract(record_json,'$.State')<>'missing'
	) OR EXISTS(
	 SELECT 1 FROM video_replacements WHERE video_id=? AND source_asset_id=? AND state IN ('pending_media_check','kept_current')
	)`, removal.RootID, removal.Revision, removal.VideoID, string(sources),
		removal.RootID, removal.Revision, removal.Path, target.Path, string(sources), removal.VideoID, removal.AssetID).Scan(&competing)
	if err != nil {
		return MonitorCandidate{}, err
	}
	if competing {
		return MonitorCandidate{}, ErrConflict
	}
	return target, nil
}

// AutomaticallyReplaceVideo advances an existing publication and records the
// removal that authorized the transfer. The caller has checked live access
// and both namespaces. The write creates no share and changes no share token.
func (s *Store) AutomaticallyReplaceVideo(ctx context.Context, job AutomaticRemoval, expected Video, actor string,
	candidate MonitorCandidate, asset VideoAsset, rules *config.VideoRegistration, now int64) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	current, err := scanAutomaticRemoval(tx.QueryRowContext(ctx, "SELECT "+removalColumns+validRemovalJoin+
		" AND r.video_id=? AND p.actor=?", now, job.VideoID, actor))
	if err != nil {
		return err
	}
	if current != job || expected.ID != job.VideoID || expected.CurrentAssetID != job.AssetID ||
		expected.PublishedAssetID != job.PublicationID || asset.RootID != job.RootID || asset.RootRevision != job.Revision {
		return ErrConflict
	}
	target, err := automaticReplacementCandidate(ctx, tx, job, rules)
	if err != nil {
		return err
	}
	if target.ID != candidate.ID || target.Version != candidate.Version || target.Path != candidate.Path ||
		asset.Path != target.Path || asset.MediaType != "video/mp4" ||
		(asset.ReadIdentity == expected.Asset.ReadIdentity && asset.ReadVersion == expected.Asset.ReadVersion) {
		return ErrConflict
	}
	updated, changed, err := publishShareSelection(ctx, tx, actor, VideoShareSelection{
		Asset: asset, VideoID: job.VideoID, MappingRevision: expected.MappingRevision,
	}, now)
	if err != nil {
		return err
	}
	if !changed {
		return ErrConflict
	}
	_, err = tx.ExecContext(ctx, "INSERT INTO metadata(key,value) VALUES(?,?)", "video_automatic_replacement/"+updated.PublishedAssetID, job.EventID)
	if err != nil {
		return err
	}
	return tx.Commit()
}
