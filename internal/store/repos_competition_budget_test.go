package store

import (
	"context"
	"testing"
	"time"
)

// 307.f19 是比赛报名预算：官服实包初始 5000（50 银币），报名后按门票递减。
// 本地要求提高为 300 银币并按本地日刷新。验证额度、扣减与跨日重置。
func TestCompetitionBudgetDailyResetAndDebit(t *testing.T) {
	db := openSocialTestDB(t)
	ctx := context.Background()
	const uid = int64(990011)
	today := time.Date(2026, 12, 2, 12, 0, 0, 0, time.Local)

	got, err := db.CompetitionBudget(ctx, uid, today)
	if err != nil {
		t.Fatal(err)
	}
	if got != 30000 || CompetitionBudgetDefault != 30000 {
		t.Fatalf("初始预算应为 30000(300银币), 实得 %d", got)
	}

	tx, err := db.SQL.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	remaining, err := debitCompetitionBudgetTx(ctx, tx, uid, 100, today)
	if err != nil {
		_ = tx.Rollback()
		t.Fatal(err)
	}
	if remaining != 29900 {
		t.Fatalf("扣 1 银币门票后应为 29900, 实得 %d", remaining)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	if got, err := db.CompetitionBudget(ctx, uid, today); err != nil || got != 29900 {
		t.Fatalf("当日预算应为 29900, 实得 %d err=%v", got, err)
	}

	// 跨日刷新：新的一天恢复满额。
	tomorrow := today.AddDate(0, 0, 1)
	if got, err := db.CompetitionBudget(ctx, uid, tomorrow); err != nil || got != 30000 {
		t.Fatalf("跨日应重置为 30000, 实得 %d err=%v", got, err)
	}
	if got, err := db.CompetitionBudget(ctx, uid, tomorrow); err != nil || got != 30000 {
		t.Fatalf("跨日重置后重复读取应稳定, 实得 %d err=%v", got, err)
	}
}

// 预算不足时报名事务必须报错，让调用方回滚。
func TestCompetitionBudgetInsufficientFailsDebit(t *testing.T) {
	db := openSocialTestDB(t)
	ctx := context.Background()
	const uid = int64(990012)
	now := time.Now()
	if _, err := db.CompetitionBudget(ctx, uid, now); err != nil {
		t.Fatal(err)
	}
	if _, err := db.SQL.ExecContext(ctx, `UPDATE competition_budget SET remaining=50 WHERE uid=?`, uid); err != nil {
		t.Fatal(err)
	}
	tx, err := db.SQL.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := debitCompetitionBudgetTx(ctx, tx, uid, 100, now); err != ErrCompetitionInsufficientFunds {
		t.Fatalf("预算不足应返回 ErrCompetitionInsufficientFunds, 实得 %v", err)
	}
}
