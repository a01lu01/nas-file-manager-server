package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
)

type GalleryAlbum struct {
	ID               string `json:"id"`
	Gallery          string `json:"gallery_id"`
	Directory        string `json:"directory"`
	Name             string `json:"name"`
	Cover            string `json:"cover"`
	Pages            int    `json:"pages"`
	AddedMS          int64  `json:"added_ms"`
	ModifiedMS       int64  `json:"modified_ms"`
	Favorite         bool   `json:"favorite"`
	Image            string `json:"image"`
	Page             int    `json:"page"`
	ReadMS           int64  `json:"read_ms"`
	Scope, NameOrder string `json:"-"`
}
type GalleryOrder struct {
	Sort, AfterID, Text   string
	Number                int64
	Descending, Favorites bool
}
type GalleryCursor struct {
	ID, Text string
	Number   int64
}

func (s *Store) migrateGalleryCatalog() error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	_, err = tx.Exec(`CREATE TABLE IF NOT EXISTS gallery_albums (
        owner TEXT NOT NULL, scope TEXT NOT NULL, id TEXT NOT NULL, gallery TEXT NOT NULL,
        directory TEXT NOT NULL, name TEXT NOT NULL, name_order TEXT NOT NULL,
        cover TEXT NOT NULL, pages INTEGER NOT NULL, added_ms INTEGER NOT NULL,
        modified_ms INTEGER NOT NULL, scan TEXT NOT NULL, PRIMARY KEY(owner,scope,id)
    );
    CREATE INDEX IF NOT EXISTS gallery_album_directories ON gallery_albums(owner,scope,directory);
    CREATE INDEX IF NOT EXISTS gallery_album_names ON gallery_albums(owner,scope,name_order,id);
    CREATE TABLE IF NOT EXISTS gallery_reading (
        owner TEXT NOT NULL, scope TEXT NOT NULL, id TEXT NOT NULL,
        favorite INTEGER NOT NULL DEFAULT 0, image TEXT NOT NULL DEFAULT '',
        page INTEGER NOT NULL DEFAULT 0, read_ms INTEGER NOT NULL DEFAULT 0,
        PRIMARY KEY(owner,scope,id)
    );
    CREATE TABLE IF NOT EXISTS gallery_indexes (
        owner TEXT NOT NULL, scope TEXT NOT NULL, sequence INTEGER NOT NULL,
        updated_ms INTEGER NOT NULL, PRIMARY KEY(owner,scope)
    );
    PRAGMA user_version=18;`)
	if err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) GalleryIndex(ctx context.Context, owner, scope string) (sequence, updated int64, err error) {
	err = s.db.QueryRowContext(ctx, "SELECT sequence,updated_ms FROM gallery_indexes WHERE owner=? AND scope=?", owner, scope).Scan(&sequence, &updated)
	if errors.Is(err, sql.ErrNoRows) {
		err = nil
	}
	return
}

func (s *Store) CompleteGalleryIndex(ctx context.Context, owner, scope string, sequence, now int64) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO gallery_indexes(owner,scope,sequence,updated_ms) VALUES(?,?,?,?)
        ON CONFLICT(owner,scope) DO UPDATE SET sequence=excluded.sequence,updated_ms=excluded.updated_ms`, owner, scope, sequence, now)
	return err
}

func (s *Store) SaveGalleryAlbum(ctx context.Context, owner, scan string, album GalleryAlbum) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(ctx, `DELETE FROM gallery_albums WHERE owner=? AND scope=? AND directory=? AND id<>?`,
		owner, album.Scope, album.Directory, album.ID); err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO gallery_albums(owner,scope,id,gallery,directory,name,name_order,cover,pages,added_ms,modified_ms,scan)
        VALUES(?,?,?,?,?,?,?,?,?,?,?,?) ON CONFLICT(owner,scope,id) DO UPDATE SET directory=excluded.directory,name=excluded.name,
        name_order=excluded.name_order,cover=excluded.cover,pages=excluded.pages,modified_ms=excluded.modified_ms,scan=excluded.scan`,
		owner, album.Scope, album.ID, album.Gallery, album.Directory, album.Name, album.NameOrder, album.Cover, album.Pages, album.AddedMS, album.ModifiedMS, scan)
	if err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) ReconcileGalleryDirectory(ctx context.Context, owner, scope, dir, scan string, recursive bool) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM gallery_albums WHERE owner=? AND scope=? AND scan <> ?
        AND (directory=? OR (? AND (?='.' OR substr(directory,1,length(?)+1)=?||'/')))`, owner, scope, scan, dir, recursive, dir, dir, dir)
	return err
}

const galleryFields = "a.id,a.gallery,a.directory,a.name,a.cover,a.pages,a.added_ms,a.modified_ms,a.scope,COALESCE(r.favorite,0),COALESCE(r.image,''),COALESCE(r.page,0),COALESCE(r.read_ms,0)"
const galleryJoin = " FROM gallery_albums a LEFT JOIN gallery_reading r ON r.owner=a.owner AND r.scope=a.scope AND r.id=a.id"

func scanGalleryAlbum(row scanner) (GalleryAlbum, error) {
	var a GalleryAlbum
	err := row.Scan(&a.ID, &a.Gallery, &a.Directory, &a.Name, &a.Cover, &a.Pages, &a.AddedMS, &a.ModifiedMS, &a.Scope, &a.Favorite, &a.Image, &a.Page, &a.ReadMS)
	if errors.Is(err, sql.ErrNoRows) {
		err = ErrNotFound
	}
	return a, err
}

func (s *Store) GalleryAlbum(ctx context.Context, owner, scope, id string) (GalleryAlbum, error) {
	return scanGalleryAlbum(s.db.QueryRowContext(ctx, "SELECT "+galleryFields+galleryJoin+" WHERE a.owner=? AND a.scope=? AND a.id=?", owner, scope, id))
}

func (s *Store) ListGalleryAlbums(ctx context.Context, owner string, scopes []string, order GalleryOrder, limit int) ([]GalleryAlbum, GalleryCursor, bool, error) {
	albums := []GalleryAlbum{}
	var cursor GalleryCursor
	if len(scopes) == 0 {
		return albums, cursor, false, nil
	}
	fields := map[string]string{"name": "a.name_order", "added": "a.added_ms", "updated": "a.modified_ms", "recent": "COALESCE(r.read_ms,0)", "progress": "MIN(10000,COALESCE(r.page,0)*10000/MAX(a.pages,1))"}
	field, ok := fields[order.Sort]
	if !ok {
		return nil, cursor, false, ErrConflict
	}
	sign, dir := ">", "ASC"
	if order.Descending {
		sign, dir = "<", "DESC"
	}
	var key any = order.Number
	if order.Sort == "name" {
		key = order.Text
	}
	args := []any{owner}
	for _, scope := range scopes {
		args = append(args, scope)
	}
	args = append(args, order.Favorites, order.AfterID, key, order.AfterID, limit+1)
	rows, err := s.db.QueryContext(ctx, "SELECT "+galleryFields+","+field+galleryJoin+
		" WHERE a.owner=? AND a.scope IN ("+strings.TrimSuffix(strings.Repeat("?,", len(scopes)), ",")+")"+
		" AND (NOT ? OR r.favorite=1) AND (?='' OR ("+field+",a.id) "+sign+" (?,?))"+
		" ORDER BY "+field+" "+dir+",a.id "+dir+" LIMIT ?", args...)
	if err != nil {
		return nil, cursor, false, err
	}
	defer rows.Close()
	more := false
	for rows.Next() {
		if len(albums) == limit {
			more = true
			break
		}
		var a GalleryAlbum
		var sortValue any
		if err := rows.Scan(&a.ID, &a.Gallery, &a.Directory, &a.Name, &a.Cover, &a.Pages, &a.AddedMS, &a.ModifiedMS, &a.Scope, &a.Favorite, &a.Image, &a.Page, &a.ReadMS, &sortValue); err != nil {
			return nil, cursor, false, err
		}
		cursor = GalleryCursor{ID: a.ID}
		switch v := sortValue.(type) {
		case string:
			cursor.Text = v
		case int64:
			cursor.Number = v
		}
		albums = append(albums, a)
	}
	return albums, cursor, more, rows.Err()
}

type GalleryReading struct {
	Favorite bool   `json:"favorite"`
	Image    string `json:"image"`
	Page     int    `json:"page"`
	ReadMS   int64  `json:"read_ms"`
}

func (s *Store) SetGalleryReading(ctx context.Context, owner, scope, id string, favorite *bool, page *int, image string, base *int64, now int64) (GalleryReading, bool, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return GalleryReading{}, false, err
	}
	defer tx.Rollback()
	var current GalleryReading
	err = tx.QueryRowContext(ctx, "SELECT COALESCE(r.favorite,0),COALESCE(r.image,''),COALESCE(r.page,0),COALESCE(r.read_ms,0)"+
		galleryJoin+" WHERE a.owner=? AND a.scope=? AND a.id=?", owner, scope, id).
		Scan(&current.Favorite, &current.Image, &current.Page, &current.ReadMS)
	if errors.Is(err, sql.ErrNoRows) {
		return current, false, ErrNotFound
	}
	if err != nil {
		return current, false, err
	}
	next := current
	if page != nil && (current.Page != *page || current.Image != image) {
		if base != nil && *base != current.ReadMS {
			return current, false, nil
		}
		next.Page, next.Image, next.ReadMS = *page, image, max(now, current.ReadMS+1)
	}
	if favorite != nil {
		next.Favorite = *favorite
	}
	if next != current {
		_, err := tx.ExecContext(ctx, `INSERT INTO gallery_reading(owner,scope,id,favorite,image,page,read_ms) VALUES(?,?,?,?,?,?,?)
			ON CONFLICT(owner,scope,id) DO UPDATE SET favorite=excluded.favorite,image=excluded.image,page=excluded.page,read_ms=excluded.read_ms`,
			owner, scope, id, next.Favorite, next.Image, next.Page, next.ReadMS)
		if err != nil {
			return current, false, err
		}
	}
	return next, true, tx.Commit()
}

func (s *Store) GalleryMonitorChanges(ctx context.Context, root, revision, dir string, since int64, limit int) ([]MonitorChange, error) {
	const clause = "(?='.' OR json_extract(record_json,'$.OldPath')=? OR json_extract(record_json,'$.NewPath')=? OR substr(json_extract(record_json,'$.OldPath'),1,length(?)+1)=?||'/' OR substr(json_extract(record_json,'$.NewPath'),1,length(?)+1)=?||'/')"
	rows, err := s.db.QueryContext(ctx, "SELECT sequence,record_json FROM monitor_changes WHERE root_id=? AND revision=? AND sequence>? AND "+clause+" ORDER BY sequence DESC LIMIT ?",
		root, revision, since, dir, dir, dir, dir, dir, dir, dir, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var result []MonitorChange
	for rows.Next() {
		var seq int64
		var body string
		if err := rows.Scan(&seq, &body); err != nil {
			return nil, err
		}
		var entry MonitorChange
		if err := json.Unmarshal([]byte(body), &entry); err != nil {
			return nil, err
		}
		entry.Sequence = seq
		result = append(result, entry)
	}
	return result, rows.Err()
}
