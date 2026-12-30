package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"
)

// AccountBatchShare 描述批量开户条目中需要授予的共享目录权限。
type AccountBatchShare struct {
	Share      string `json:"share"`
	Permission string `json:"permission"`
}

// AccountBatchItemInput 是写入批量开户任务时的单条输入。
type AccountBatchItemInput struct {
	NoticeDigest    string              `json:"notification_digest,omitempty"`
	IncludePassword bool                `json:"include_initial_password,omitempty"`
	Username        string              `json:"username"`
	Email           string              `json:"email,omitempty"`
	Description     string              `json:"description,omitempty"`
	Groups          []string            `json:"groups,omitempty"`
	Shares          []AccountBatchShare `json:"shares,omitempty"`
}

// AccountBatchItem 表示持久化存储中的批量开户单条记录及各步骤状态。
type AccountBatchItem struct {
	NoticeDigest string              `json:"-"`
	ID           string              `json:"id"`
	BatchID      string              `json:"batch_id"`
	Position     int                 `json:"position"`
	Username     string              `json:"username"`
	Email        string              `json:"email,omitempty"`
	Description  string              `json:"description,omitempty"`
	Groups       []string            `json:"groups,omitempty"`
	Shares       []AccountBatchShare `json:"shares,omitempty"`
	State        string              `json:"state"`
	AccountID    string              `json:"account_id,omitempty"`
	AccountStep  string              `json:"account_step"`
	GroupsStep   string              `json:"groups_step"`
	SharesStep   string              `json:"shares_step"`
	MailStep     string              `json:"mail_step"`
	ErrorCode    string              `json:"error_code,omitempty"`
	CreatedMS    int64               `json:"created_ms"`
	UpdatedMS    int64               `json:"updated_ms"`
}

// AccountBatch 表示一次持久化的批量开户任务及其汇总进度。
type AccountBatch struct {
	ID              string             `json:"id"`
	Owner           string             `json:"-"`
	State           string             `json:"state"`
	CancelRequested bool               `json:"cancel_requested"`
	TotalItems      int                `json:"total_items"`
	CompletedItems  int                `json:"completed_items"`
	FailedItems     int                `json:"failed_items"`
	CreatedMS       int64              `json:"created_ms"`
	UpdatedMS       int64              `json:"updated_ms"`
	Items           []AccountBatchItem `json:"items,omitempty"`
}

func (s *Store) ensureAccountBatches() error {
	_, err := s.db.Exec(`
	CREATE TABLE IF NOT EXISTS nas_account_batches (
		id TEXT PRIMARY KEY,
		owner TEXT NOT NULL,
		idempotency_key TEXT NOT NULL,
		fingerprint TEXT NOT NULL,
		state TEXT NOT NULL,
		cancel_requested INTEGER NOT NULL DEFAULT 0,
		total_items INTEGER NOT NULL,
		completed_items INTEGER NOT NULL DEFAULT 0,
		failed_items INTEGER NOT NULL DEFAULT 0,
		created_ms INTEGER NOT NULL,
		updated_ms INTEGER NOT NULL,
		UNIQUE(owner, idempotency_key)
	);
	CREATE INDEX IF NOT EXISTS nas_account_batches_owner ON nas_account_batches(owner, created_ms DESC);
	CREATE TABLE IF NOT EXISTS nas_account_batch_items (
		id TEXT PRIMARY KEY,
		batch_id TEXT NOT NULL,
		position INTEGER NOT NULL,
		username TEXT NOT NULL,
		email TEXT NOT NULL DEFAULT '',
		description TEXT NOT NULL DEFAULT '',
		groups_json TEXT NOT NULL DEFAULT '[]',
		shares_json TEXT NOT NULL DEFAULT '[]',
		state TEXT NOT NULL,
		account_id TEXT NOT NULL DEFAULT '',
		account_step TEXT NOT NULL DEFAULT 'pending',
		groups_step TEXT NOT NULL DEFAULT 'pending',
		shares_step TEXT NOT NULL DEFAULT 'pending',
		mail_step TEXT NOT NULL DEFAULT 'not_sent',
		error_code TEXT NOT NULL DEFAULT '',
		created_ms INTEGER NOT NULL,
		updated_ms INTEGER NOT NULL
	);
	CREATE INDEX IF NOT EXISTS nas_account_batch_items_batch ON nas_account_batch_items(batch_id, position ASC);
	CREATE INDEX IF NOT EXISTS nas_account_batch_items_queue ON nas_account_batch_items(state, created_ms ASC, position ASC);
	`)
	if err != nil {
		return err
	}
	// This optional table is initialized independently of the core schema.
	// Keep only the digest, including an explicit opt-out. Never persist a
	// submitted template or an initial credential for a queued job.
	var present int
	if err = s.db.QueryRow("SELECT count(*) FROM pragma_table_info('nas_account_batch_items') WHERE name='notice_digest'").Scan(&present); err != nil {
		return err
	}
	if present == 0 {
		if _, err = s.db.Exec("ALTER TABLE nas_account_batch_items ADD COLUMN notice_digest TEXT NOT NULL DEFAULT ''"); err != nil {
			return err
		}
	}
	ctx := context.Background()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	rows, err := tx.QueryContext(ctx, "SELECT id FROM nas_account_batches WHERE state IN ('running','stopping')")
	if err != nil {
		return err
	}
	var interrupted []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return err
		}
		interrupted = append(interrupted, id)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	now := time.Now().UnixMilli()
	// Older versions kept the item running while sending, after completing the DSM steps.
	_, err = tx.ExecContext(ctx, `
	UPDATE nas_account_batch_items
	SET state=CASE WHEN account_step='completed' AND groups_step IN ('completed','skipped')
		AND shares_step IN ('completed','skipped') AND state='running' THEN 'completed' ELSE state END,
		mail_step='needs_verification', updated_ms=MAX(updated_ms+1,?)
	WHERE mail_step='sending'`, now)
	if err != nil {
		return err
	}
	// 进程异常重启时，将执行中的条目安全收敛为 failed(process_interrupted)，避免永久卡在 running。
	_, err = tx.ExecContext(ctx, `
	UPDATE nas_account_batch_items
	SET state='failed', error_code=CASE WHEN error_code='' THEN 'process_interrupted' ELSE error_code END, updated_ms=?
	WHERE state='running'`, now)
	if err != nil {
		return err
	}
	for _, id := range interrupted {
		if err := reconcileBatchSummary(ctx, tx, id, now); err != nil {
			return err
		}
	}
	return tx.Commit()
}

const accountBatchColumns = `id,owner,state,cancel_requested,total_items,completed_items,failed_items,created_ms,updated_ms`
const accountBatchItemColumns = `id,batch_id,position,username,email,description,groups_json,shares_json,state,account_id,account_step,groups_step,shares_step,mail_step,error_code,created_ms,updated_ms,notice_digest`

func scanAccountBatch(row scanner) (AccountBatch, error) {
	var b AccountBatch
	err := row.Scan(&b.ID, &b.Owner, &b.State, &b.CancelRequested, &b.TotalItems, &b.CompletedItems, &b.FailedItems, &b.CreatedMS, &b.UpdatedMS)
	if errors.Is(err, sql.ErrNoRows) {
		err = ErrNotFound
	}
	return b, err
}

func scanAccountBatchItem(row scanner) (AccountBatchItem, error) {
	var item AccountBatchItem
	var groupsRaw, sharesRaw string
	err := row.Scan(&item.ID, &item.BatchID, &item.Position, &item.Username, &item.Email, &item.Description,
		&groupsRaw, &sharesRaw, &item.State, &item.AccountID, &item.AccountStep, &item.GroupsStep,
		&item.SharesStep, &item.MailStep, &item.ErrorCode, &item.CreatedMS, &item.UpdatedMS, &item.NoticeDigest)
	if errors.Is(err, sql.ErrNoRows) {
		return item, ErrNotFound
	}
	if err != nil {
		return item, err
	}
	if groupsRaw != "" && groupsRaw != "null" {
		_ = json.Unmarshal([]byte(groupsRaw), &item.Groups)
	}
	if sharesRaw != "" && sharesRaw != "null" {
		_ = json.Unmarshal([]byte(sharesRaw), &item.Shares)
	}
	return item, nil
}

func loadAccountBatchItems(ctx context.Context, q interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}, batchID string) ([]AccountBatchItem, error) {
	rows, err := q.QueryContext(ctx, "SELECT "+accountBatchItemColumns+" FROM nas_account_batch_items WHERE batch_id=? ORDER BY position ASC", batchID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []AccountBatchItem{}
	for rows.Next() {
		item, err := scanAccountBatchItem(rows)
		if err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return items, rows.Err()
}

// FindAccountBatchByKey 按幂等键只读查找已有批量开户任务（指纹冲突时返回 ErrConflict）。
func (s *Store) FindAccountBatchByKey(ctx context.Context, owner, key, fingerprint string) (AccountBatch, bool, error) {
	var existingID, existingFingerprint string
	err := s.db.QueryRowContext(ctx, "SELECT id,fingerprint FROM nas_account_batches WHERE owner=? AND idempotency_key=?", owner, key).Scan(&existingID, &existingFingerprint)
	if errors.Is(err, sql.ErrNoRows) {
		return AccountBatch{}, false, nil
	}
	if err != nil {
		return AccountBatch{}, false, err
	}
	if existingFingerprint != fingerprint {
		return AccountBatch{}, false, ErrConflict
	}
	batch, err := scanAccountBatch(s.db.QueryRowContext(ctx, "SELECT "+accountBatchColumns+" FROM nas_account_batches WHERE id=?", existingID))
	if err != nil {
		return AccountBatch{}, false, err
	}
	batch.Items, err = loadAccountBatchItems(ctx, s.db, batch.ID)
	if err != nil {
		return AccountBatch{}, false, err
	}
	return batch, true, nil
}

// CreateAccountBatch 以幂等方式创建持久化批量开户任务与子条目。
func (s *Store) CreateAccountBatch(ctx context.Context, owner, key, fingerprint string, inputs []AccountBatchItemInput) (AccountBatch, bool, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return AccountBatch{}, false, err
	}
	defer tx.Rollback()

	var existingID, existingFingerprint string
	err = tx.QueryRowContext(ctx, "SELECT id,fingerprint FROM nas_account_batches WHERE owner=? AND idempotency_key=?", owner, key).Scan(&existingID, &existingFingerprint)
	if err == nil {
		if existingFingerprint != fingerprint {
			return AccountBatch{}, false, ErrConflict
		}
		batch, err := scanAccountBatch(tx.QueryRowContext(ctx, "SELECT "+accountBatchColumns+" FROM nas_account_batches WHERE id=?", existingID))
		if err != nil {
			return AccountBatch{}, false, err
		}
		batch.Items, err = loadAccountBatchItems(ctx, tx, batch.ID)
		return batch, false, err
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return AccountBatch{}, false, err
	}

	now := time.Now().UnixMilli()
	batch := AccountBatch{
		ID:         ID(),
		Owner:      owner,
		State:      "queued",
		TotalItems: len(inputs),
		CreatedMS:  now,
		UpdatedMS:  now,
		Items:      make([]AccountBatchItem, 0, len(inputs)),
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO nas_account_batches(id,owner,idempotency_key,fingerprint,state,cancel_requested,total_items,completed_items,failed_items,created_ms,updated_ms)
		VALUES(?,?,?,?,?,0,?,0,0,?,?)`, batch.ID, owner, key, fingerprint, batch.State, batch.TotalItems, now, now)
	if err != nil {
		return AccountBatch{}, false, err
	}

	for index, input := range inputs {
		groupsJSON, _ := json.Marshal(input.Groups)
		if len(input.Groups) == 0 {
			groupsJSON = []byte("[]")
		}
		sharesJSON, _ := json.Marshal(input.Shares)
		if len(input.Shares) == 0 {
			sharesJSON = []byte("[]")
		}
		groupsStep := "pending"
		if len(input.Groups) == 0 {
			groupsStep = "skipped"
		}
		sharesStep := "pending"
		if len(input.Shares) == 0 {
			sharesStep = "skipped"
		}
		item := AccountBatchItem{
			NoticeDigest: input.NoticeDigest,
			ID:           ID(),
			BatchID:      batch.ID,
			Position:     index,
			Username:     input.Username,
			Email:        input.Email,
			Description:  input.Description,
			Groups:       input.Groups,
			Shares:       input.Shares,
			State:        "queued",
			AccountStep:  "pending",
			GroupsStep:   groupsStep,
			SharesStep:   sharesStep,
			MailStep:     "not_sent",
			CreatedMS:    now,
			UpdatedMS:    now,
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO nas_account_batch_items(id,batch_id,position,username,email,description,groups_json,shares_json,state,account_id,account_step,groups_step,shares_step,mail_step,error_code,created_ms,updated_ms,notice_digest)
			VALUES(?,?,?,?,?,?,?,?,?,'',?,?,?,?,'',?,?,?)`,
			item.ID, item.BatchID, item.Position, item.Username, item.Email, item.Description,
			string(groupsJSON), string(sharesJSON), item.State, item.AccountStep, item.GroupsStep,
			item.SharesStep, item.MailStep, now, now, item.NoticeDigest)
		if err != nil {
			return AccountBatch{}, false, err
		}
		batch.Items = append(batch.Items, item)
	}
	if err = tx.Commit(); err != nil {
		return AccountBatch{}, false, err
	}
	return batch, true, nil
}

// GetAccountBatch 查询指定批次及其逐条明细。
func (s *Store) GetAccountBatch(ctx context.Context, id, owner string) (AccountBatch, error) {
	batch, err := scanAccountBatch(s.db.QueryRowContext(ctx, "SELECT "+accountBatchColumns+" FROM nas_account_batches WHERE id=? AND owner=?", id, owner))
	if err != nil {
		return AccountBatch{}, err
	}
	batch.Items, err = loadAccountBatchItems(ctx, s.db, batch.ID)
	return batch, err
}

func (s *Store) GetAccountBatchItem(ctx context.Context, batchID, itemID, owner string) (AccountBatchItem, error) {
	return scanAccountBatchItem(s.db.QueryRowContext(ctx, `
		SELECT `+accountBatchItemColumns+` FROM nas_account_batch_items WHERE id=? AND batch_id=?
		AND EXISTS(SELECT 1 FROM nas_account_batches WHERE id=? AND owner=?)`, itemID, batchID, batchID, owner))
}

// StartAccountBatchMailRetry consumes the attempt stamp before contacting SMTP.
func (s *Store) StartAccountBatchMailRetry(ctx context.Context, item AccountBatchItem) error {
	res, err := s.db.ExecContext(ctx, `
		UPDATE nas_account_batch_items SET mail_step='sending', updated_ms=MAX(updated_ms+1,?)
		WHERE id=? AND batch_id=? AND state='completed' AND updated_ms=? AND mail_step=?`,
		time.Now().UnixMilli(), item.ID, item.BatchID, item.UpdatedMS, item.MailStep)
	if err != nil {
		return err
	}
	affected, err := res.RowsAffected()
	if err == nil && affected != 1 {
		return ErrConflict
	}
	return err
}

func (s *Store) FinishAccountBatchMail(item AccountBatchItem, state string) (AccountBatchItem, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	result, err := scanAccountBatchItem(s.db.QueryRowContext(ctx, `
		UPDATE nas_account_batch_items SET mail_step=?, updated_ms=MAX(updated_ms+1,?)
		WHERE id=? AND batch_id=? AND state='completed' AND mail_step='sending'
		RETURNING `+accountBatchItemColumns, state, time.Now().UnixMilli(), item.ID, item.BatchID))
	if errors.Is(err, ErrNotFound) {
		err = ErrConflict
	}
	return result, err
}

// ListAccountBatches 列出当前主体最近的批量开户任务（不含完整子条目以控制响应体积）。
func (s *Store) ListAccountBatches(ctx context.Context, owner string, limit int) ([]AccountBatch, error) {
	if limit <= 0 || limit > 100 {
		limit = 50
	}
	rows, err := s.db.QueryContext(ctx, "SELECT "+accountBatchColumns+" FROM nas_account_batches WHERE owner=? ORDER BY created_ms DESC, id DESC LIMIT ?", owner, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	batches := []AccountBatch{}
	for rows.Next() {
		batch, err := scanAccountBatch(rows)
		if err != nil {
			return nil, err
		}
		batches = append(batches, batch)
	}
	return batches, rows.Err()
}

// ClaimNextAccountBatchItem 原子领取下一条待执行的批量开户子条目。
func (s *Store) ClaimNextAccountBatchItem(ctx context.Context) (AccountBatch, AccountBatchItem, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return AccountBatch{}, AccountBatchItem{}, err
	}
	defer tx.Rollback()

	item, err := scanAccountBatchItem(tx.QueryRowContext(ctx, `
		SELECT `+accountBatchItemColumns+` FROM nas_account_batch_items
		WHERE state='queued' AND batch_id IN (
			SELECT id FROM nas_account_batches WHERE state IN ('queued','running') AND cancel_requested=0
		)
		ORDER BY created_ms ASC, position ASC LIMIT 1`))
	if err != nil {
		return AccountBatch{}, AccountBatchItem{}, err
	}
	now := time.Now().UnixMilli()
	if _, err = tx.ExecContext(ctx, "UPDATE nas_account_batch_items SET state='running', updated_ms=? WHERE id=?", now, item.ID); err != nil {
		return AccountBatch{}, AccountBatchItem{}, err
	}
	if _, err = tx.ExecContext(ctx, "UPDATE nas_account_batches SET state='running', updated_ms=? WHERE id=? AND state='queued'", now, item.BatchID); err != nil {
		return AccountBatch{}, AccountBatchItem{}, err
	}
	item.State = "running"
	item.UpdatedMS = now
	batch, err := scanAccountBatch(tx.QueryRowContext(ctx, "SELECT "+accountBatchColumns+" FROM nas_account_batches WHERE id=?", item.BatchID))
	if err != nil {
		return AccountBatch{}, AccountBatchItem{}, err
	}
	if err = tx.Commit(); err != nil {
		return AccountBatch{}, AccountBatchItem{}, err
	}
	return batch, item, nil
}

func reconcileBatchSummary(ctx context.Context, tx *sql.Tx, batchID string, now int64) error {
	var cancelRequested bool
	if err := tx.QueryRowContext(ctx, "SELECT cancel_requested FROM nas_account_batches WHERE id=?", batchID).Scan(&cancelRequested); err != nil {
		return err
	}
	var total, completed, failed, stopped, queued, running int
	rows, err := tx.QueryContext(ctx, "SELECT state, count(*) FROM nas_account_batch_items WHERE batch_id=? GROUP BY state", batchID)
	if err != nil {
		return err
	}
	for rows.Next() {
		var st string
		var cnt int
		if err := rows.Scan(&st, &cnt); err != nil {
			rows.Close()
			return err
		}
		total += cnt
		switch st {
		case "completed":
			completed = cnt
		case "failed":
			failed = cnt
		case "stopped":
			stopped = cnt
		case "queued":
			queued = cnt
		case "running":
			running = cnt
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}

	nextState := "queued"
	switch {
	case running > 0:
		if cancelRequested {
			nextState = "stopping"
		} else {
			nextState = "running"
		}
	case queued > 0 && !cancelRequested:
		if completed > 0 || failed > 0 || stopped > 0 {
			nextState = "running"
		} else {
			nextState = "queued"
		}
	case cancelRequested || stopped > 0:
		if completed > 0 || failed > 0 {
			nextState = "partial"
		} else {
			nextState = "stopped"
		}
	case failed == 0 && completed == total:
		nextState = "completed"
	case completed == 0 && failed == total:
		nextState = "failed"
	default:
		nextState = "partial"
	}

	_, err = tx.ExecContext(ctx, `UPDATE nas_account_batches SET state=?, completed_items=?, failed_items=?, updated_ms=? WHERE id=?`,
		nextState, completed, failed, now, batchID)
	return err
}

// UpdateAccountBatchItem 持久化单条目的执行进度并重算所属批次汇总状态。
func (s *Store) UpdateAccountBatchItem(ctx context.Context, item AccountBatchItem) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	now := time.Now().UnixMilli()
	res, err := tx.ExecContext(ctx, `UPDATE nas_account_batch_items
		SET state=?, account_id=?, account_step=?, groups_step=?, shares_step=?, mail_step=?, error_code=?, updated_ms=?
		WHERE id=? AND batch_id=?`,
		item.State, item.AccountID, item.AccountStep, item.GroupsStep, item.SharesStep, item.MailStep, item.ErrorCode, now, item.ID, item.BatchID)
	if err != nil {
		return err
	}
	affected, _ := res.RowsAffected()
	if affected == 0 {
		return ErrNotFound
	}
	if err = reconcileBatchSummary(ctx, tx, item.BatchID, now); err != nil {
		return err
	}
	return tx.Commit()
}

// CancelAccountBatch 请求停止批次：未开始的排队条目立即标记 stopped，正在执行的条目允许完成当前步骤。
func (s *Store) CancelAccountBatch(ctx context.Context, id, owner string) (AccountBatch, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return AccountBatch{}, err
	}
	defer tx.Rollback()

	batch, err := scanAccountBatch(tx.QueryRowContext(ctx, "SELECT "+accountBatchColumns+" FROM nas_account_batches WHERE id=? AND owner=?", id, owner))
	if err != nil {
		return AccountBatch{}, err
	}
	now := time.Now().UnixMilli()
	if _, err = tx.ExecContext(ctx, "UPDATE nas_account_batches SET cancel_requested=1, updated_ms=? WHERE id=?", now, id); err != nil {
		return AccountBatch{}, err
	}
	if _, err = tx.ExecContext(ctx, "UPDATE nas_account_batch_items SET state='stopped', updated_ms=? WHERE batch_id=? AND state='queued'", now, id); err != nil {
		return AccountBatch{}, err
	}
	if err = reconcileBatchSummary(ctx, tx, id, now); err != nil {
		return AccountBatch{}, err
	}
	batch, err = scanAccountBatch(tx.QueryRowContext(ctx, "SELECT "+accountBatchColumns+" FROM nas_account_batches WHERE id=?", id))
	if err != nil {
		return AccountBatch{}, err
	}
	batch.Items, err = loadAccountBatchItems(ctx, tx, id)
	if err != nil {
		return AccountBatch{}, err
	}
	return batch, tx.Commit()
}

// RetryAccountBatchItem 将单条 failed 或 stopped 条目重新入队，保留已完成的步骤状态以保证幂等续跑。
func (s *Store) RetryAccountBatchItem(ctx context.Context, batchID, itemID, owner string) (AccountBatch, AccountBatchItem, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return AccountBatch{}, AccountBatchItem{}, err
	}
	defer tx.Rollback()

	batch, err := scanAccountBatch(tx.QueryRowContext(ctx, "SELECT "+accountBatchColumns+" FROM nas_account_batches WHERE id=? AND owner=?", batchID, owner))
	if err != nil {
		return AccountBatch{}, AccountBatchItem{}, err
	}
	item, err := scanAccountBatchItem(tx.QueryRowContext(ctx, "SELECT "+accountBatchItemColumns+" FROM nas_account_batch_items WHERE id=? AND batch_id=?", itemID, batchID))
	if err != nil {
		return AccountBatch{}, AccountBatchItem{}, err
	}
	if item.State != "failed" && item.State != "stopped" {
		return AccountBatch{}, AccountBatchItem{}, ErrConflict
	}
	now := time.Now().UnixMilli()
	if _, err = tx.ExecContext(ctx, `UPDATE nas_account_batch_items
		SET state='queued', error_code='', updated_ms=? WHERE id=?`, now, itemID); err != nil {
		return AccountBatch{}, AccountBatchItem{}, err
	}
	if _, err = tx.ExecContext(ctx, `UPDATE nas_account_batches
		SET cancel_requested=0, updated_ms=? WHERE id=?`, now, batchID); err != nil {
		return AccountBatch{}, AccountBatchItem{}, err
	}
	if err = reconcileBatchSummary(ctx, tx, batchID, now); err != nil {
		return AccountBatch{}, AccountBatchItem{}, err
	}
	batch, err = scanAccountBatch(tx.QueryRowContext(ctx, "SELECT "+accountBatchColumns+" FROM nas_account_batches WHERE id=?", batchID))
	if err != nil {
		return AccountBatch{}, AccountBatchItem{}, err
	}
	batch.Items, err = loadAccountBatchItems(ctx, tx, batchID)
	if err != nil {
		return AccountBatch{}, AccountBatchItem{}, err
	}
	item.State = "queued"
	item.ErrorCode = ""
	item.UpdatedMS = now
	return batch, item, tx.Commit()
}
