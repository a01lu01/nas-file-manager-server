package store

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

type HookSubscription struct{ ID, App, Event, Revision string }
type HookEvent struct {
	ID       string `json:"event_id"`
	Event    string `json:"event"`
	At       int64  `json:"occurred_ms"`
	Resource string `json:"resource_id"`
	Root     string `json:"root_id,omitempty"`
	Result   string `json:"result"`
}
type HookDelivery struct {
	HookEvent
	Hook     string `json:"subscription_id"`
	Revision string `json:"-"`
	Attempts int    `json:"attempts"`
	Status   string `json:"status"`
}

// Persist an outbox entry in the same transaction as each local state
// change. No remote call holds a database lock. Keys stay outside SQLite.
const hookSchema = `
CREATE TABLE IF NOT EXISTS oa_subscriptions (id TEXT,app TEXT,event TEXT,revision TEXT,PRIMARY KEY(id,event));
CREATE TABLE IF NOT EXISTS oa_outbox (
 id TEXT PRIMARY KEY, hook TEXT, revision TEXT, event TEXT, at_ms INTEGER,
 resource TEXT, root TEXT, result TEXT, attempts INTEGER DEFAULT 0,
 due INTEGER DEFAULT 0, status TEXT DEFAULT 'pending');
CREATE INDEX IF NOT EXISTS oa_delivery_due ON oa_outbox(status,due);
CREATE INDEX IF NOT EXISTS oa_history ON oa_outbox(hook,at_ms DESC);
CREATE TRIGGER IF NOT EXISTS oa_ready AFTER UPDATE OF state ON uploads
 WHEN new.state='ready' AND old.state<>'ready' AND EXISTS(SELECT 1 FROM oa_intake WHERE upload_id=new.id AND json_extract(policy,'$.commit_mode')='manual')
 BEGIN INSERT INTO oa_outbox(id,hook,revision,event,at_ms,resource,root,result)
 SELECT lower(hex(randomblob(16))),id,revision,event,new.updated_ms,new.id,new.root_id,'ready' FROM oa_subscriptions
 WHERE app=new.owner AND event='upload.ready'; END;
CREATE TRIGGER IF NOT EXISTS oa_uploaded AFTER UPDATE OF state ON uploads
 WHEN new.state='completed' AND old.state<>'completed'
 BEGIN INSERT INTO oa_outbox(id,hook,revision,event,at_ms,resource,root,result)
 SELECT lower(hex(randomblob(16))),id,revision,event,new.updated_ms,new.id,new.root_id,'completed' FROM oa_subscriptions
 WHERE app=new.owner AND event='upload.completed'; END;
CREATE TRIGGER IF NOT EXISTS oa_job AFTER UPDATE OF state ON jobs
 WHEN new.state='succeeded' AND old.state<>'succeeded' AND new.kind IN('delete','move')
 BEGIN INSERT INTO oa_outbox(id,hook,revision,event,at_ms,resource,root,result)
 SELECT lower(hex(randomblob(16))),id,revision,event,new.updated_ms,new.id,new.request_json->>'root_id','succeeded'
 FROM oa_subscriptions WHERE app=new.owner AND event=CASE WHEN new.kind='delete' THEN 'file.deleted'
 WHEN (CASE WHEN new.request_json->>'target_parent'='.' THEN '' ELSE (new.request_json->>'target_parent')||'/' END)
 =rtrim(new.request_json->>'source_path',replace(new.request_json->>'source_path','/',''))
 THEN 'file.renamed' ELSE 'file.moved' END; END;
CREATE TRIGGER IF NOT EXISTS oa_encoded AFTER UPDATE OF state ON media_outputs
 WHEN new.state='verified' AND old.state<>'verified'
 BEGIN INSERT INTO oa_outbox(id,hook,revision,event,at_ms,resource,root,result)
 SELECT lower(hex(randomblob(16))),s.id,s.revision,s.event,cast(unixepoch('subsec')*1000 AS integer),m.id,m.root_id,'verified'
 FROM oa_subscriptions s JOIN media_checks m ON m.id=new.task_id WHERE s.event='video.encoded'; END;
CREATE TRIGGER IF NOT EXISTS oa_replaced AFTER INSERT ON video_publications
 WHEN new.previous_id<>''
 BEGIN INSERT INTO oa_outbox(id,hook,revision,event,at_ms,resource,root,result)
 SELECT lower(hex(randomblob(16))),id,revision,event,new.created_ms,new.video_id,new.root_id,'published'
 FROM oa_subscriptions WHERE event='video.replaced'; END;
CREATE TRIGGER IF NOT EXISTS oa_account AFTER UPDATE OF value ON metadata
 WHEN new.key GLOB 'account_opening/*' OR new.key GLOB 'account_change/*'
 BEGIN
 INSERT INTO oa_outbox(id,hook,revision,event,at_ms,resource,root,result)
 SELECT lower(hex(randomblob(16))),id,revision,event,new.value->>'created_ms',new.value->>'$.account.id','','completed'
 FROM oa_subscriptions WHERE app=new.value->>'actor' AND event='account.created' AND new.key GLOB 'account_opening/*'
 AND new.value->>'state'='completed' AND old.value->>'state'<>'completed' AND new.value->>'$.account.id' IS NOT NULL;
 INSERT INTO oa_outbox(id,hook,revision,event,at_ms,resource,root,result)
 SELECT lower(hex(randomblob(16))),id,revision,event,cast(unixepoch('subsec')*1000 AS integer),new.value->>'id','',new.value->>'mail'
 FROM oa_subscriptions WHERE app=new.value->>'actor' AND event='mail.result'
 AND new.value->>'mail' IN('sent','failed','needs_verification') AND old.value->>'mail'<>new.value->>'mail'; END;
CREATE TRIGGER IF NOT EXISTS oa_batch AFTER UPDATE ON nas_account_batch_items
 BEGIN
 INSERT INTO oa_outbox(id,hook,revision,event,at_ms,resource,root,result)
 SELECT lower(hex(randomblob(16))),s.id,s.revision,s.event,new.updated_ms,new.account_id,'','completed'
 FROM oa_subscriptions s JOIN nas_account_batches b ON b.id=new.batch_id AND s.app=b.owner
 WHERE s.event='account.created' AND new.account_step='completed' AND old.account_step<>'completed' AND new.account_id<>'';
 INSERT INTO oa_outbox(id,hook,revision,event,at_ms,resource,root,result)
 SELECT lower(hex(randomblob(16))),s.id,s.revision,s.event,new.updated_ms,new.id,'',new.mail_step
 FROM oa_subscriptions s JOIN nas_account_batches b ON b.id=new.batch_id AND s.app=b.owner
 WHERE s.event='mail.result' AND new.mail_step IN ('sent','failed','needs_verification') AND new.mail_step<>old.mail_step; END;`

func (s *Store) ConfigureHooks(ctx context.Context, subs []HookSubscription) error {
	if len(subs) == 0 {
		var exists bool
		if e := s.db.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM sqlite_master WHERE name='oa_subscriptions')").Scan(&exists); e != nil || !exists {
			return e
		}
	}
	tx, e := s.db.BeginTx(ctx, nil)
	if e != nil {
		return e
	}
	defer tx.Rollback()
	if _, e = tx.ExecContext(ctx, hookSchema); e != nil {
		return e
	}
	if _, e = tx.ExecContext(ctx, "DELETE FROM oa_subscriptions"); e != nil {
		return e
	}
	for _, sub := range subs {
		if _, e = tx.ExecContext(ctx, "INSERT INTO oa_subscriptions VALUES(?,?,?,?)", sub.ID, sub.App, sub.Event, sub.Revision); e != nil {
			return e
		}
	}
	if _, e = tx.ExecContext(ctx, `UPDATE oa_outbox SET status='revoked' WHERE status='pending' AND NOT EXISTS(SELECT 1 FROM oa_subscriptions WHERE id=hook AND revision=oa_outbox.revision AND event=oa_outbox.event)`); e != nil {
		return e
	}
	return tx.Commit()
}
func (s *Store) EmitHook(ctx context.Context, app, hook, event, resource, result string) error {
	_, e := s.db.ExecContext(ctx, `INSERT INTO oa_outbox(id,hook,revision,event,at_ms,resource,root,result)
 SELECT lower(hex(randomblob(16))),id,revision,event,?,?,'',? FROM oa_subscriptions
 WHERE app=? AND (?='' OR id=?) AND event=?`, time.Now().UnixMilli(), resource, result, app, hook, hook, event)
	return e
}

const deliveryColumns = "id,hook,revision,event,at_ms,resource,root,result,attempts,status"

func scanDelivery(row scanner) (v HookDelivery, e error) {
	e = row.Scan(&v.ID, &v.Hook, &v.Revision, &v.Event, &v.At, &v.Resource, &v.Root, &v.Result, &v.Attempts, &v.Status)
	return
}
func (s *Store) NextHook(ctx context.Context, now int64) (HookDelivery, error) {
	row, e := scanDelivery(s.db.QueryRowContext(ctx, "SELECT "+deliveryColumns+" FROM oa_outbox WHERE status='pending' AND due<=? ORDER BY due,at_ms,id LIMIT 1", now))
	if errors.Is(e, sql.ErrNoRows) {
		return row, ErrNotFound
	}
	return row, e
}
func (s *Store) FinishHook(ctx context.Context, v HookDelivery, status string, next int64) error {
	_, e := s.db.ExecContext(ctx, "UPDATE oa_outbox SET status=?,due=?,attempts=attempts+1 WHERE id=? AND attempts=? AND status='pending'", status, next, v.ID, v.Attempts)
	return e
}
func (s *Store) HookHistory(ctx context.Context, id, rev string) ([]HookDelivery, error) {
	rows, e := s.db.QueryContext(ctx, "SELECT "+deliveryColumns+" FROM oa_outbox WHERE hook=? AND revision=? ORDER BY at_ms DESC,id DESC LIMIT 100", id, rev)
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	out := []HookDelivery{}
	for rows.Next() {
		v, e := scanDelivery(rows)
		if e != nil {
			return nil, e
		}
		out = append(out, v)
	}
	return out, rows.Err()
}
func (s *Store) TrimHooks(ctx context.Context, cutoff int64) error {
	_, e := s.db.ExecContext(ctx, `DELETE FROM oa_outbox WHERE at_ms<? OR id IN(SELECT id FROM oa_outbox ORDER BY at_ms DESC,id DESC LIMIT -1 OFFSET 10000)`, cutoff)
	return e
}
