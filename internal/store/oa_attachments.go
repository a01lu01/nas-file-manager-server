package store

import (
	"context"
	"database/sql"
	"time"
)

const oaAttachmentSchema = `BEGIN;
CREATE TABLE IF NOT EXISTS oa_attachment_history(
 owner TEXT NOT NULL,attachment TEXT NOT NULL,number INTEGER NOT NULL,upload_id TEXT UNIQUE NOT NULL,
 file_id TEXT NOT NULL,restored_from INTEGER NOT NULL,completed INTEGER NOT NULL,
 PRIMARY KEY(owner,attachment,number));
PRAGMA user_version=27;COMMIT;`

// Each successful upload has its own no-replace file. It is the retained
// version, not a pointer to a mutable 'current' name or an extra hidden copy.
func appendAttachment(ctx context.Context, tx *sql.Tx, u Upload) error {
	if u.Identity == "" || u.FinalVersion == "" || u.FinalPath == "" {
		return ErrConflict
	}
	p := u.Policy
	v, err := registerReference(ctx, tx, OAReference{Owner: u.Owner, Root: u.RootID, Revision: u.RootRevision, WatchRoot: p.WatchRoot, WatchRevision: p.WatchRevision, Name: u.FinalPath, Identity: u.Identity, Version: u.FinalVersion, Size: u.ExpectedSize, Grant: p.Grant})
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO oa_attachment_history(owner,attachment,number,upload_id,file_id,restored_from,completed)
 SELECT ?,?,coalesce(max(number),0)+1,?,?,?,? FROM oa_attachment_history WHERE owner=? AND attachment=?
 ON CONFLICT(upload_id) DO NOTHING`, u.Owner, p.Attachment, u.ID, v.ID, p.RestoredFrom, time.Now().UnixMilli(), u.Owner, p.Attachment)
	return err
}

type AttachmentVersion struct {
	OAReference
	Number    int64  `json:"number"`
	Upload    string `json:"upload_id"`
	Restored  int64  `json:"restored_from,omitempty"`
	Completed int64  `json:"completed_ms"`
	Current   bool   `json:"current"`
}

func (s *Store) AttachmentVersions(ctx context.Context, owner, attachment string, number, before int64) ([]AttachmentVersion, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT r.id,r.owner,r.root,r.revision,r.name,r.identity,r.version,r.size,r.grant_id,r.created,r.changed,r.evidence,
 h.number,h.upload_id,h.restored_from,h.completed,h.number=(SELECT max(number) FROM oa_attachment_history WHERE owner=? AND attachment=?)
 FROM oa_attachment_history h JOIN oa_refs r ON r.id=h.file_id AND r.owner=h.owner
 WHERE h.owner=? AND h.attachment=? AND (?=0 OR h.number=?) AND (?=0 OR h.number<?)
 ORDER BY h.number DESC LIMIT 100`, owner, attachment, owner, attachment, number, number, before, before)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []AttachmentVersion{}
	for rows.Next() {
		var v AttachmentVersion
		if err := rows.Scan(&v.ID, &v.Owner, &v.Root, &v.Revision, &v.Name, &v.Identity, &v.Version, &v.Size, &v.Grant, &v.Created, &v.Changed, &v.Evidence, &v.Number, &v.Upload, &v.Restored, &v.Completed, &v.Current); err != nil {
			return nil, err
		}
		items = append(items, v)
	}
	return items, rows.Err()
}
