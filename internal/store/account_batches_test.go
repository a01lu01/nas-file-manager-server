package store

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
)

func TestAccountBatchLifecycleIdempotencyCancelAndRetry(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "nfm.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	ctx := context.Background()
	inputs := []AccountBatchItemInput{
		{
			Username:    "zhangsan",
			Email:       "zhangsan@example.test",
			Description: "研发部",
			Groups:      []string{"dev"},
			Shares:      []AccountBatchShare{{Share: "Public", Permission: "ro"}},
		},
		{
			Username: "lisi",
			Groups:   []string{"dev"},
		},
	}

	batch, created, err := s.CreateAccountBatch(ctx, "oa-accounts", "batch-key-1", "fp-1", inputs)
	if err != nil || !created || batch.TotalItems != 2 || len(batch.Items) != 2 {
		t.Fatalf("CreateAccountBatch failed: batch=%+v created=%v err=%v", batch, created, err)
	}

	// 同幂等键同指纹应重放返回同一批次。
	replayed, created, err := s.CreateAccountBatch(ctx, "oa-accounts", "batch-key-1", "fp-1", inputs)
	if err != nil || created || replayed.ID != batch.ID {
		t.Fatalf("expected idempotent replay, got id=%s created=%v err=%v", replayed.ID, created, err)
	}

	// 同幂等键不同指纹应返回冲突。
	if _, _, err := s.CreateAccountBatch(ctx, "oa-accounts", "batch-key-1", "fp-other", inputs); !errors.Is(err, ErrConflict) {
		t.Fatalf("expected ErrConflict, got %v", err)
	}

	// 领取第一条并模拟建号成功、共享目录权限失败。
	claimedBatch, item1, err := s.ClaimNextAccountBatchItem(ctx)
	if err != nil || claimedBatch.ID != batch.ID || item1.Username != "zhangsan" || item1.State != "running" {
		t.Fatalf("unexpected claimed item: batch=%+v item=%+v err=%v", claimedBatch, item1, err)
	}
	item1.AccountID = "uid-1001"
	item1.AccountStep = "completed"
	item1.GroupsStep = "completed"
	item1.SharesStep = "failed"
	item1.State = "failed"
	item1.ErrorCode = "nas_share_permission_failed"
	if err := s.UpdateAccountBatchItem(ctx, item1); err != nil {
		t.Fatal(err)
	}

	// 取消批次应立即将剩余 queued 条目标记为 stopped。
	cancelled, err := s.CancelAccountBatch(ctx, batch.ID, "oa-accounts")
	if err != nil || !cancelled.CancelRequested || cancelled.State != "partial" {
		t.Fatalf("unexpected cancelled batch: %+v err=%v", cancelled, err)
	}
	if cancelled.Items[1].State != "stopped" {
		t.Fatalf("expected second item stopped, got %+v", cancelled.Items[1])
	}

	// 单条重试失败项：应保留已完成的 account_step / groups_step 并重新入队。
	retriedBatch, retriedItem, err := s.RetryAccountBatchItem(ctx, batch.ID, item1.ID, "oa-accounts")
	if err != nil || retriedItem.State != "queued" || retriedItem.AccountStep != "completed" || retriedItem.GroupsStep != "completed" {
		t.Fatalf("unexpected retried item: batch=%+v item=%+v err=%v", retriedBatch, retriedItem, err)
	}

	// 再次领取并完成，批次汇总应进入 partial（第 1 条完成，第 2 条仍为 stopped）。
	_, claimedAgain, err := s.ClaimNextAccountBatchItem(ctx)
	if err != nil || claimedAgain.ID != item1.ID {
		t.Fatalf("expected to reclaim item1, got %+v err=%v", claimedAgain, err)
	}
	claimedAgain.SharesStep = "completed"
	claimedAgain.State = "completed"
	claimedAgain.ErrorCode = ""
	if err := s.UpdateAccountBatchItem(ctx, claimedAgain); err != nil {
		t.Fatal(err)
	}

	finalBatch, err := s.GetAccountBatch(ctx, batch.ID, "oa-accounts")
	if err != nil || finalBatch.CompletedItems != 1 || finalBatch.FailedItems != 0 || finalBatch.State != "partial" {
		t.Fatalf("unexpected final batch state: %+v err=%v", finalBatch, err)
	}
}

func TestInterruptedBatchMailKeepsAccountComplete(t *testing.T) {
	path := filepath.Join(t.TempDir(), "nfm.db")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { s.Close() }()
	const owner = "oa-accounts"
	ctx := t.Context()
	batch, _, err := s.CreateAccountBatch(ctx, owner, "fixture-batch", "fixture-hash", []AccountBatchItemInput{
		{Username: "fixture-user", Email: "fixture@example.invalid"},
	})
	if err != nil {
		t.Fatal(err)
	}
	_, item, err := s.ClaimNextAccountBatchItem(ctx)
	if err != nil {
		t.Fatal(err)
	}
	item.AccountID, item.AccountStep = "fixture-uid", "completed"
	item.GroupsStep, item.SharesStep, item.MailStep = "skipped", "skipped", "sending"
	// Older builds could leave a verified user in running when SMTP was interrupted.
	if err := s.UpdateAccountBatchItem(ctx, item); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	recovered, err := s.GetAccountBatch(ctx, batch.ID, owner)
	if err != nil || recovered.State != "completed" || recovered.CompletedItems != 1 || len(recovered.Items) != 1 || recovered.Items[0].MailStep != "needs_verification" {
		t.Fatalf("recovered state: %+v, %v", recovered, err)
	}
	item = recovered.Items[0]
	if _, err := s.GetAccountBatchItem(ctx, batch.ID, item.ID, "other-application"); !errors.Is(err, ErrNotFound) {
		t.Fatal("unexpected cross-application lookup result", err)
	}
	if err := s.StartAccountBatchMailRetry(ctx, item); err != nil {
		t.Fatal(err)
	}
	if err := s.StartAccountBatchMailRetry(ctx, item); !errors.Is(err, ErrConflict) {
		t.Fatal("retry stamp was not consumed", err)
	}
	result, err := s.FinishAccountBatchMail(item, "sent")
	if err != nil || result.MailStep != "sent" || result.UpdatedMS <= item.UpdatedMS || result.State != "completed" {
		t.Fatalf("finished: %+v, %v", result, err)
	}
}
