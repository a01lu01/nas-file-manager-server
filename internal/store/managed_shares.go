package store

import (
	"context"
	"encoding/json"
)

type ShareCursor struct {
	CreatedMS int64
	ID, Kind  string
}

type ShareListFilter struct {
	Kind, Status string
	Now          int64
	After        ShareCursor
}

type ManagedShare struct {
	ID, RootID, Kind, Status, VideoID string
	Folder                            SharedFolder
	Image                             SharedImage
	CreatedMS, ExpiresMS, RevokedMS   int64
}

func (s *Store) ListManagedShares(ctx context.Context, owner string, roots []string, filter ShareListFilter, limit int) ([]ManagedShare, error) {
	allowed, err := json.Marshal(roots)
	if err != nil {
		return nil, err
	}
	rows, err := s.db.QueryContext(ctx, `WITH allowed AS (SELECT value FROM json_each(?)),
	 combined AS (
	  SELECT 'video' AS kind,id,root_id,video_id,'' AS path,'' AS root_revision,'' AS identity,
	         '' AS read_revision,'' AS read_identity,'' AS version,created_ms,expires_ms,revoked_ms
	  FROM video_shares WHERE (?2='' OR owner=?2) AND root_id IN (SELECT value FROM allowed)
	  UNION ALL
	  SELECT 'folder',id,root_id,'',path,root_revision,identity,read_revision,read_identity,'',created_ms,expires_ms,revoked_ms
	  FROM folder_shares WHERE (?2='' OR owner=?2) AND root_id IN (SELECT value FROM allowed)
	  UNION ALL
	  SELECT resource_kind,id,root_id,'',path,'','',read_revision,read_identity,version,created_ms,expires_ms,revoked_ms
	  FROM image_shares WHERE (?2='' OR owner=?2) AND root_id IN (SELECT value FROM allowed)
	 ),
	 labeled AS (
	  SELECT *,CASE WHEN revoked_ms<>0 THEN 'revoked' WHEN expires_ms<=? THEN 'expired' ELSE 'active' END AS status
	  FROM combined
	 )
	 SELECT kind,id,root_id,video_id,path,root_revision,identity,read_revision,read_identity,version,created_ms,expires_ms,revoked_ms,status
	 FROM labeled WHERE (?='' OR kind=?) AND (?='' OR status=?)
	   AND (?='' OR (created_ms,id,kind)<(?,?,?))
	 ORDER BY created_ms DESC,id DESC,kind DESC LIMIT ?`, string(allowed), owner, filter.Now,
		filter.Kind, filter.Kind, filter.Status, filter.Status,
		filter.After.ID, filter.After.CreatedMS, filter.After.ID, filter.After.Kind, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []ManagedShare{}
	for rows.Next() {
		var item ManagedShare
		folder := &item.Folder
		if err := rows.Scan(&item.Kind, &item.ID, &item.RootID, &item.VideoID, &folder.Path, &folder.RootRevision, &folder.Identity,
			&folder.ReadRevision, &folder.ReadIdentity, &item.Image.Version, &item.CreatedMS, &item.ExpiresMS, &item.RevokedMS, &item.Status); err != nil {
			return nil, err
		}
		if item.Kind == "image" || item.Kind == "office" || item.Kind == "file" {
			item.Image.Kind = item.Kind
			item.Image.RootID, item.Image.Path = item.RootID, folder.Path
			item.Image.ReadRevision, item.Image.ReadIdentity = folder.ReadRevision, folder.ReadIdentity
		}
		folder.RootID = item.RootID
		items = append(items, item)
	}
	return items, rows.Err()
}
