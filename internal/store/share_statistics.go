package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"time"
)

const ShareStatisticsDays = 30

type WatchingInterval struct {
	From int64 `json:"from_ms"`
	To   int64 `json:"to_ms"`
}

type ShareViewing struct {
	ID, Share, Media, Version, Title, Kind, Viewer, Name string
	Sequence, Duration, Active, Updated                  int64
	Intervals                                            []WatchingInterval
}

func (s *Store) migrateShareStatistics() error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var hasKind bool
	if err := tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM pragma_table_info('image_shares') WHERE name='resource_kind')`).Scan(&hasKind); err != nil {
		return err
	}
	if !hasKind {
		if _, err := tx.Exec(`ALTER TABLE image_shares ADD COLUMN resource_kind TEXT NOT NULL DEFAULT 'image'`); err != nil {
			return err
		}
	}
	_, err = tx.Exec(`CREATE TABLE IF NOT EXISTS share_viewings (
	  id TEXT PRIMARY KEY, share TEXT NOT NULL, media TEXT NOT NULL, version TEXT NOT NULL,
	  title TEXT NOT NULL, kind TEXT NOT NULL, viewer TEXT NOT NULL, name TEXT NOT NULL,
	  sequence INTEGER NOT NULL, duration INTEGER NOT NULL, active INTEGER NOT NULL,
	  intervals TEXT NOT NULL, updated_ms INTEGER NOT NULL
	);
	CREATE INDEX IF NOT EXISTS share_viewings_share ON share_viewings(share, updated_ms DESC, id);
	CREATE INDEX IF NOT EXISTS share_viewings_retention ON share_viewings(updated_ms);
	PRAGMA user_version=19;`)
	if err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) RecordShareViewing(ctx context.Context, v ShareViewing) error {
	body, err := json.Marshal(v.Intervals)
	if err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx, `INSERT INTO share_viewings
	  (id,share,media,version,title,kind,viewer,name,sequence,duration,active,intervals,updated_ms)
	  VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?)
	  ON CONFLICT(id) DO UPDATE SET sequence=excluded.sequence, active=excluded.active,
	    intervals=excluded.intervals, updated_ms=excluded.updated_ms
	  WHERE excluded.sequence>share_viewings.sequence AND excluded.active>=share_viewings.active
	    AND excluded.duration=share_viewings.duration`,
		v.ID, v.Share, v.Media, v.Version, v.Title, v.Kind, v.Viewer, v.Name, v.Sequence,
		v.Duration, v.Active, string(body), v.Updated)
	return err
}

func (s *Store) PruneShareViewings(ctx context.Context, now time.Time) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM share_viewings WHERE updated_ms<? OR rowid IN (
	 SELECT rowid FROM share_viewings ORDER BY updated_ms DESC,rowid DESC LIMIT -1 OFFSET 100000
	)`, now.AddDate(0, 0, -ShareStatisticsDays).UnixMilli())
	return err
}

func (s *Store) ShareViewings(ctx context.Context, share string, now time.Time, limit int) ([]ShareViewing, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT media,version,title,kind,viewer,name,duration,active,intervals
	  FROM share_viewings WHERE share=? AND updated_ms>=? ORDER BY updated_ms DESC,id LIMIT ?`,
		share, now.AddDate(0, 0, -ShareStatisticsDays).UnixMilli(), limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return readShareViewings(rows)
}

func readShareViewings(rows *sql.Rows) ([]ShareViewing, error) {
	items := []ShareViewing{}
	for rows.Next() {
		var v ShareViewing
		var data string
		if err := rows.Scan(&v.Media, &v.Version, &v.Title, &v.Kind, &v.Viewer, &v.Name, &v.Duration, &v.Active, &data); err != nil {
			return nil, err
		}
		if err := json.Unmarshal([]byte(data), &v.Intervals); err != nil {
			return nil, err
		}
		items = append(items, v)
	}
	return items, rows.Err()
}

// Authorization for historical statistics also applies to expired and revoked links.
func (s *Store) ShareStatisticsOwner(ctx context.Context, id string) (owner, root string, err error) {
	err = s.db.QueryRowContext(ctx, `SELECT owner,root_id FROM video_shares WHERE id=?
	  UNION ALL SELECT owner,root_id FROM folder_shares WHERE id=?`, id, id).Scan(&owner, &root)
	return
}
