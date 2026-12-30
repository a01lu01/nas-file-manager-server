package store

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

func (s *Store) migrateOAHistory() error {
	_, err := s.db.Exec(`BEGIN;
 CREATE TABLE IF NOT EXISTS oa_changes(
 seq INTEGER PRIMARY KEY AUTOINCREMENT,owner TEXT NOT NULL,request_id TEXT UNIQUE NOT NULL,at_ms INTEGER NOT NULL,actor TEXT NOT NULL,ticket TEXT NOT NULL,
 operation TEXT NOT NULL,target TEXT NOT NULL,summary TEXT NOT NULL,outcome TEXT NOT NULL,job_id TEXT NOT NULL DEFAULT '');
 CREATE INDEX IF NOT EXISTS oa_changes_owner ON oa_changes(owner,seq);
 CREATE INDEX IF NOT EXISTS oa_changes_actor ON oa_changes(owner,actor,seq);
 CREATE INDEX IF NOT EXISTS oa_changes_ticket ON oa_changes(owner,ticket,seq);
 CREATE TABLE IF NOT EXISTS oa_logins(account_id TEXT PRIMARY KEY,at_ms INTEGER NOT NULL,channel TEXT NOT NULL);
 PRAGMA user_version=24;COMMIT;`)
	return err
}

type OAChange struct {
	Seq       int64  `json:"seq"`
	Request   string `json:"request_id"`
	Time      int64  `json:"at_ms"`
	Actor     string `json:"actor,omitempty"`
	Ticket    string `json:"ticket,omitempty"`
	Operation string `json:"operation"`
	Target    string `json:"target"`
	Summary   string `json:"summary"`
	Outcome   string `json:"outcome"`
	Job       string `json:"job_id,omitempty"`
}
type OAHistoryFilter struct {
	Actor, Ticket, Target string
	From, Until, Before   int64
}

func (s *Store) BeginOAChange(ctx context.Context, owner string, e OAChange) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO oa_changes(owner,request_id,at_ms,actor,ticket,operation,target,summary,outcome) VALUES(?,?,?,?,?,?,?,?,'uncertain')`,
		owner, e.Request, time.Now().UnixMilli(), e.Actor, e.Ticket, e.Operation, e.Target, e.Summary)
	return err
}
func (s *Store) EndOAChange(ctx context.Context, e OAChange) error {
	_, err := s.db.ExecContext(ctx, `UPDATE oa_changes SET outcome=?,job_id=?,summary=? WHERE request_id=?`, e.Outcome, e.Job, e.Summary, e.Request)
	return err
}
func (s *Store) OAHistory(ctx context.Context, owner string, f OAHistoryFilter) ([]OAChange, error) {
	query := `SELECT c.seq,c.request_id,c.at_ms,c.actor,c.ticket,c.operation,c.target,c.summary,COALESCE(j.state,c.outcome),c.job_id FROM oa_changes c LEFT JOIN jobs j ON j.id=c.job_id AND j.owner=c.owner AND j.kind='acl' WHERE c.owner=?`
	args := []any{owner}
	for _, condition := range []struct{ field, value string }{{"actor", f.Actor}, {"ticket", f.Ticket}, {"target", f.Target}} {
		if condition.value != "" {
			query += " AND c." + condition.field + "=?"
			args = append(args, condition.value)
		}
	}
	query += ` AND c.at_ms>=? AND (?=0 OR c.at_ms<=?) AND (?=0 OR c.seq<?) ORDER BY c.seq DESC LIMIT 101`
	args = append(args, f.From, f.Until, f.Until, f.Before, f.Before)
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []OAChange{}
	for rows.Next() {
		var e OAChange
		if err := rows.Scan(&e.Seq, &e.Request, &e.Time, &e.Actor, &e.Ticket, &e.Operation, &e.Target, &e.Summary, &e.Outcome, &e.Job); err != nil {
			return nil, err
		}
		items = append(items, e)
	}
	return items, rows.Err()
}

func (s *Store) RememberLogin(ctx context.Context, id, channel string, at int64) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO oa_logins VALUES(?,?,?) ON CONFLICT(account_id) DO UPDATE SET channel=excluded.channel,at_ms=excluded.at_ms WHERE excluded.at_ms>at_ms`, id, at, channel)
	return err
}
func (s *Store) LastLogin(ctx context.Context, id string) (int64, string, error) {
	var at int64
	var source string
	err := s.db.QueryRowContext(ctx, `SELECT at_ms,channel FROM oa_logins WHERE account_id=?`, id).Scan(&at, &source)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, "", nil
	}
	return at, source, err
}
