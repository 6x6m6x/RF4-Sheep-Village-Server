package store

import (
	"context"
	"database/sql"
	"time"
)

// competitionBudgetDefault 玩家每日比赛报名预算（协议单位，1 银币=100）。
// 官服实包 307.f19 初始 5000（50 银币）；本地按用户要求提高到 300 银币。
const CompetitionBudgetDefault int64 = 30000

// competitionBudgetDay 按本地日历日刷新预算。
func competitionBudgetDay(now time.Time) string { return now.In(time.Local).Format("2006-01-02") }

// CompetitionBudget 读取玩家当日剩余报名预算，跨日自动重置为默认额度。
// 读路径也会写入重置结果（UPSERT），保证 f19 刷新后立即落库。
func (d *DB) CompetitionBudget(ctx context.Context, uid int64, now time.Time) (int64, error) {
	day := competitionBudgetDay(now)
	var remaining int64
	err := d.SQL.QueryRowContext(ctx, `
		SELECT remaining FROM competition_budget WHERE uid=? AND local_day=?`, uid, day).Scan(&remaining)
	if err == nil {
		if remaining < 0 {
			remaining = 0
		}
		return remaining, nil
	}
	if err != sql.ErrNoRows {
		return 0, err
	}
	_, err = d.SQL.ExecContext(ctx, `
		INSERT INTO competition_budget(uid,local_day,remaining) VALUES(?,?,?)
		ON CONFLICT(uid) DO UPDATE SET local_day=excluded.local_day, remaining=excluded.remaining`,
		uid, day, CompetitionBudgetDefault)
	if err != nil {
		return 0, err
	}
	return CompetitionBudgetDefault, nil
}

// debitCompetitionBudgetTx 事务内扣报名预算：跨日先重置为默认额度，再按门票扣减。
// 与报名扣银币在同一事务，余额不足会让整个报名回滚。
// 返回扣后剩余；预算不足返回 ErrCompetitionInsufficientFunds。
func debitCompetitionBudgetTx(ctx context.Context, tx *sql.Tx, uid int64, fee int64, now time.Time) (int64, error) {
	day := competitionBudgetDay(now)
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO competition_budget(uid,local_day,remaining) VALUES(?,?,?)
		ON CONFLICT(uid) DO UPDATE SET local_day=excluded.local_day, remaining=excluded.remaining
		WHERE competition_budget.local_day<>excluded.local_day`,
		uid, day, CompetitionBudgetDefault); err != nil {
		return 0, err
	}
	var remaining int64
	if err := tx.QueryRowContext(ctx, `SELECT remaining FROM competition_budget WHERE uid=?`, uid).Scan(&remaining); err != nil {
		return 0, err
	}
	if remaining < fee {
		return remaining, ErrCompetitionInsufficientFunds
	}
	remaining -= fee
	if _, err := tx.ExecContext(ctx, `UPDATE competition_budget SET remaining=? WHERE uid=?`, remaining, uid); err != nil {
		return 0, err
	}
	return remaining, nil
}
