package store

import (
	"context"
	"database/sql"
	"time"
)

// A reference is bound to an application, mount generation and object version.
// Move events only supply a candidate path. Readers always reopen and check the
// actual file, even after a paired, same-volume rename.
const oaReferenceSchema = `BEGIN;
CREATE TABLE IF NOT EXISTS oa_refs(
 id TEXT PRIMARY KEY,owner TEXT NOT NULL,root TEXT NOT NULL,revision TEXT NOT NULL,
 watch_root TEXT NOT NULL,watch_revision TEXT NOT NULL,name TEXT NOT NULL,identity TEXT NOT NULL,version TEXT NOT NULL,
 size INTEGER NOT NULL,created INTEGER NOT NULL,changed INTEGER NOT NULL,evidence TEXT NOT NULL,
 grant_id TEXT NOT NULL,UNIQUE(owner,root,revision,identity,version,grant_id));
CREATE INDEX IF NOT EXISTS oa_ref_watch ON oa_refs(watch_root,watch_revision,name);
CREATE INDEX IF NOT EXISTS oa_ref_location ON oa_refs(root,revision,name);
PRAGMA user_version=26;COMMIT;`

type OAReference struct {
	ID            string `json:"file_id"`
	Owner         string `json:"-"`
	Root          string `json:"root_id"`
	Revision      string `json:"-"`
	WatchRoot     string `json:"-"`
	WatchRevision string `json:"-"`
	Name          string `json:"path,omitempty"`
	Identity      string `json:"-"`
	Version       string `json:"version"`
	Size          int64  `json:"size_bytes"`
	Created       int64  `json:"created_ms"`
	Changed       int64  `json:"changed_ms"`
	Evidence      string `json:"evidence"`
	Grant         string `json:"-"`
	State         string `json:"state"`
}

const refFields = "id,owner,root,revision,watch_root,watch_revision,name,identity,version,size,created,changed,evidence,grant_id"

func scanReference(row scanner) (v OAReference, err error) {
	err = row.Scan(&v.ID, &v.Owner, &v.Root, &v.Revision, &v.WatchRoot, &v.WatchRevision, &v.Name, &v.Identity, &v.Version, &v.Size, &v.Created, &v.Changed, &v.Evidence, &v.Grant)
	return
}
func registerReference(ctx context.Context, tx *sql.Tx, v OAReference) (OAReference, error) {
	now := time.Now().UnixMilli()
	if v.ID == "" {
		v.ID = ID()
	}
	_, err := tx.ExecContext(ctx, "INSERT INTO oa_refs("+refFields+") VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?) ON CONFLICT(owner,root,revision,identity,version,grant_id) DO NOTHING", v.ID, v.Owner, v.Root, v.Revision, v.WatchRoot, v.WatchRevision, v.Name, v.Identity, v.Version, v.Size, now, now, "registered", v.Grant)
	if err != nil {
		return OAReference{}, err
	}
	return scanReference(tx.QueryRowContext(ctx, "SELECT "+refFields+" FROM oa_refs WHERE owner=? AND root=? AND revision=? AND identity=? AND version=? AND grant_id=?", v.Owner, v.Root, v.Revision, v.Identity, v.Version, v.Grant))
}
func (s *Store) BindReference(ctx context.Context, v OAReference) (OAReference, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return OAReference{}, err
	}
	defer tx.Rollback()
	item, err := registerReference(ctx, tx, v)
	if err != nil {
		return item, err
	}
	return item, tx.Commit()
}
func (s *Store) Reference(ctx context.Context, owner, id string) (OAReference, error) {
	return scanReference(s.db.QueryRowContext(ctx, "SELECT "+refFields+" FROM oa_refs WHERE owner=? AND id=?", owner, id))
}

type refExecutor interface {
	ExecContext(context.Context, string, ...any) (sql.Result, error)
}

func moveReferences(ctx context.Context, db refExecutor, c MonitorChange, local bool) error {
	if c.Kind != "renamed" && c.Kind != "moved" || c.NewPath == "" || c.OldPath == "" || c.NewPath == c.OldPath {
		return nil
	}
	scope := "watch_root=? AND watch_revision=?"
	evidence := "paired_move"
	if local {
		scope = "root=? AND revision=?"
		evidence = "verified_move"
	}
	args := []any{c.NewPath, c.OldPath, c.ObservedMS, evidence, c.RootID, c.Revision, c.ObservedMS, c.ObservedMS}
	where := "name=?"
	if c.Directory {
		where = "instr(name,?)=1"
		args = append(args, c.OldPath+"/")
	} else {
		args = append(args, c.OldPath)
		if c.DestinationIdentity != "" {
			where += " AND identity=? AND version=?"
			args = append(args, c.DestinationIdentity, c.DestinationVersion)
		}
	}
	_, err := db.ExecContext(ctx, "UPDATE oa_refs SET name=?||substr(name,length(?)+1),changed=?,evidence=? WHERE "+scope+" AND created<=? AND changed<=? AND "+where, args...)
	return err
}
func (s *Store) MoveReferences(ctx context.Context, change MonitorChange) error {
	return moveReferences(ctx, s.db, change, true)
}
