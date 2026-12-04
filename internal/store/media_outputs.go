package store

import (
	"context"
	"database/sql"
	"errors"
)

var ErrMediaOutputChanged = errors.New("media_output_changed")

type MediaOutput struct {
	SizeBytes int64  `json:"size_bytes"`
	Offset    int64  `json:"offset"`
	SHA256    string `json:"sha256"`
	Identity  string `json:"-"`
	Version   string `json:"version,omitempty"`
	State     string `json:"state"`
}

func (s *Store) migrateMediaOutputs() error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var found bool
	if err := tx.QueryRow("SELECT EXISTS(SELECT 1 FROM pragma_table_info('media_checks') WHERE name='kind')").Scan(&found); err != nil {
		return err
	}
	if !found {
		if _, err := tx.Exec("ALTER TABLE media_checks ADD COLUMN kind TEXT NOT NULL DEFAULT 'verification' CHECK(kind IN ('verification','encoding'))"); err != nil {
			return err
		}
	}
	if _, err := tx.Exec(`CREATE TABLE IF NOT EXISTS media_outputs(
	 task_id TEXT NOT NULL,attempt_id TEXT NOT NULL,size_bytes INTEGER NOT NULL CHECK(size_bytes>0),sha256 TEXT NOT NULL,
	 committed_offset INTEGER NOT NULL DEFAULT 0 CHECK(committed_offset>=0 AND committed_offset<=size_bytes),
	 object_identity TEXT NOT NULL DEFAULT '',version TEXT NOT NULL DEFAULT '',
	 state TEXT NOT NULL DEFAULT 'receiving' CHECK(state IN ('receiving','ready','verified')),
	 PRIMARY KEY(task_id,attempt_id));
	 PRAGMA user_version=12;`); err != nil {
		return err
	}
	return tx.Commit()
}

const mediaOutputLookup = `SELECT size_bytes,committed_offset,sha256,object_identity,version,state
 FROM media_outputs WHERE task_id=? AND attempt_id=?`

func scanMediaOutput(row scanner) (MediaOutput, error) {
	var out MediaOutput
	err := row.Scan(&out.SizeBytes, &out.Offset, &out.SHA256, &out.Identity, &out.Version, &out.State)
	if errors.Is(err, sql.ErrNoRows) {
		return out, ErrNotFound
	}
	return out, err
}

func (s *Store) GetMediaOutput(ctx context.Context, check MediaCheck) (MediaOutput, error) {
	return scanMediaOutput(s.db.QueryRowContext(ctx, mediaOutputLookup, check.ID, check.AttemptID))
}

func (s *Store) ReserveMediaOutput(ctx context.Context, check MediaCheck, size int64, digest string, capacity, now int64) (MediaOutput, bool, error) {
	if check.Kind != MediaKindEncode || size <= 0 || !validMediaDigest(digest) {
		return MediaOutput{}, false, ErrConflict
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return MediaOutput{}, false, err
	}
	defer tx.Rollback()
	var current bool
	if err := tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM media_checks WHERE "+activeMediaLease+")",
		check.ID, check.WorkerID, check.AttemptID, now).Scan(&current); err != nil {
		return MediaOutput{}, false, err
	}
	if !current {
		return MediaOutput{}, false, ErrMediaLeaseLost
	}
	existing, err := scanMediaOutput(tx.QueryRowContext(ctx, mediaOutputLookup, check.ID, check.AttemptID))
	if err == nil {
		if existing.SizeBytes != size || existing.SHA256 != digest {
			return MediaOutput{}, false, ErrConflict
		}
		return existing, false, nil
	}
	if !errors.Is(err, ErrNotFound) {
		return MediaOutput{}, false, err
	}
	var reserved int64
	if err := tx.QueryRowContext(ctx, "SELECT COALESCE(sum(size_bytes),0) FROM media_outputs").Scan(&reserved); err != nil {
		return MediaOutput{}, false, err
	}
	if reserved > capacity || size > capacity-reserved {
		return MediaOutput{}, false, ErrQueueFull
	}
	if _, err := tx.ExecContext(ctx, "INSERT INTO media_outputs(task_id,attempt_id,size_bytes,sha256) VALUES(?,?,?,?)",
		check.ID, check.AttemptID, size, digest); err != nil {
		return MediaOutput{}, false, err
	}
	return MediaOutput{SizeBytes: size, SHA256: digest, State: "receiving"}, true, tx.Commit()
}

func (s *Store) AdvanceMediaOutput(ctx context.Context, check MediaCheck, previous MediaOutput, offset int64, identity, version string, now int64) (MediaOutput, error) {
	if previous.State != "receiving" || offset < previous.Offset || offset > previous.SizeBytes || identity == "" ||
		previous.Identity != "" && previous.Identity != identity || (offset == previous.SizeBytes) != (version != "") {
		return MediaOutput{}, ErrMediaOutputChanged
	}
	state := "receiving"
	if version != "" {
		state = "ready"
	}
	result, err := s.db.ExecContext(ctx, `UPDATE media_outputs SET committed_offset=?,object_identity=?,version=?,state=?
	 WHERE task_id=? AND attempt_id=? AND committed_offset=? AND object_identity=? AND state='receiving'
	 AND EXISTS(SELECT 1 FROM media_checks WHERE `+activeMediaLease+`)`,
		offset, identity, version, state, check.ID, check.AttemptID, previous.Offset, previous.Identity,
		check.ID, check.WorkerID, check.AttemptID, now)
	if err != nil {
		return MediaOutput{}, err
	}
	rows, err := result.RowsAffected()
	if err != nil {
		return MediaOutput{}, err
	}
	if rows != 1 {
		return MediaOutput{}, ErrMediaLeaseLost
	}
	previous.Offset, previous.Identity, previous.Version, previous.State = offset, identity, version, state
	return previous, nil
}
