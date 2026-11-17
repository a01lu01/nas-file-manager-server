package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
)

type videoEventCursor struct {
	Revision string
	RunID    string
	Sequence uint64
}

func loadVideoEventCursor(ctx context.Context, tx *sql.Tx, state MonitorState) (videoEventCursor, error) {
	var body string
	err := tx.QueryRowContext(ctx, `SELECT value FROM metadata WHERE key=?`, "video_event_cursor/"+state.RootID).Scan(&body)
	cursor := videoEventCursor{Revision: state.Revision, RunID: state.RunID}
	if errors.Is(err, sql.ErrNoRows) {
		return cursor, nil
	}
	if err != nil {
		return cursor, err
	}
	var previous videoEventCursor
	if err = json.Unmarshal([]byte(body), &previous); err != nil {
		return cursor, err
	}
	if previous.Revision == state.Revision && previous.RunID == state.RunID {
		return previous, nil
	}
	return cursor, nil
}

func saveVideoEventCursor(ctx context.Context, tx *sql.Tx, root string, cursor videoEventCursor) error {
	body, err := json.Marshal(cursor)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO metadata(key,value) VALUES(?,?) ON CONFLICT(key) DO UPDATE SET value=excluded.value`, "video_event_cursor/"+root, string(body))
	return err
}
