package store

import (
	"context"
	"database/sql"
	"errors"
	"testing"
)

func setProfileMoney(t *testing.T, db *DB, uid, silver, gold int64) {
	t.Helper()
	_, err := db.SQL.Exec(`
		INSERT INTO profile(uid, name, silver, gold, created_ts, updated_ts)
		VALUES(?, 'player', ?, ?, 0, 0)
		ON CONFLICT(uid) DO UPDATE SET silver=excluded.silver, gold=excluded.gold`, uid, silver, gold)
	if err != nil {
		t.Fatal(err)
	}
}

func profileMoney(t *testing.T, db *DB, uid int64) (int64, int64) {
	t.Helper()
	var silver, gold int64
	if err := db.SQL.QueryRow(`SELECT silver, gold FROM profile WHERE uid=?`, uid).Scan(&silver, &gold); err != nil {
		t.Fatal(err)
	}
	return silver, gold
}

func competitionBudgetOf(t *testing.T, db *DB, uid int64) int64 {
	t.Helper()
	var remaining int64
	err := db.SQL.QueryRow(`SELECT remaining FROM competition_budget WHERE uid=?`, uid).Scan(&remaining)
	if errors.Is(err, sql.ErrNoRows) {
		return CompetitionBudgetDefault // 金币报名不会建预算行，等同满额
	}
	if err != nil {
		t.Fatal(err)
	}
	return remaining
}

// 金币报名：从 gold 扣，不动 silver，也不扣每日预算；银币不足不应误判。
func TestCompetitionGoldEntryFeeDoesNotTouchSilverOrBudget(t *testing.T) {
	db := openSocialTestDB(t)
	ctx := context.Background()
	setProfileMoney(t, db, 100, 5000, 8000)

	comp := &Competition{
		ID: "gold-entry", Name: "Gold Cup", State: CompetitionCreated, Owner: 100,
		MaxMembers: 4, CondJSON: `{"win_cond":2,"entry_fee":1500,"fee_currency":1}`, DurationSec: 3600,
	}
	if err := db.CreateCompetition(ctx, comp, true); err != nil {
		t.Fatal(err)
	}
	silver, gold := profileMoney(t, db, 100)
	if silver != 5000 || gold != 6500 {
		t.Fatalf("金币报名应只扣 gold：silver=%d gold=%d", silver, gold)
	}
	if got := competitionBudgetOf(t, db, 100); got != CompetitionBudgetDefault {
		t.Fatalf("金币报名不应扣每日预算，实得 %d", got)
	}
	// 幂等：重复加入不再扣。
	if _, joined, err := db.JoinCompetition(ctx, comp.ID, 100, 0); err != nil || joined {
		t.Fatalf("重复加入应幂等：joined=%v err=%v", joined, err)
	}
	_, gold = profileMoney(t, db, 100)
	if gold != 6500 {
		t.Fatalf("重复加入不得二次扣款，实得 %d", gold)
	}
}

// 金币余额不足必须返回 ErrCompetitionInsufficientGold，且整场不创建。
func TestCompetitionGoldEntryFeeInsufficient(t *testing.T) {
	db := openSocialTestDB(t)
	ctx := context.Background()
	setProfileMoney(t, db, 200, 99999, 100)

	comp := &Competition{
		ID: "gold-poor", Name: "Gold Cup", State: CompetitionCreated, Owner: 200,
		MaxMembers: 4, CondJSON: `{"win_cond":2,"entry_fee":1500,"fee_currency":1}`, DurationSec: 3600,
	}
	if err := db.CreateCompetition(ctx, comp, true); !errors.Is(err, ErrCompetitionInsufficientGold) {
		t.Fatalf("金币不足应返回 ErrCompetitionInsufficientGold，实得 %v", err)
	}
	if _, err := db.GetCompetition(ctx, comp.ID); !errors.Is(err, ErrCompetitionNotFound) {
		t.Fatalf("金币不足时赛事不应创建，实得 %v", err)
	}
	silver, gold := profileMoney(t, db, 200)
	if silver != 99999 || gold != 100 {
		t.Fatalf("失败不得扣钱：silver=%d gold=%d", silver, gold)
	}
}

// 银币报名阶段退出全额退款并返还预算；重复退款幂等。
func TestCompetitionSilverRefundOnLeave(t *testing.T) {
	db := openSocialTestDB(t)
	ctx := context.Background()
	setProfileMoney(t, db, 1, 5000, 0)
	setProfileMoney(t, db, 2, 5000, 0)

	comp := &Competition{
		ID: "silver-refund", Name: "Cup", State: CompetitionCreated, Owner: 1,
		MaxMembers: 4, CondJSON: `{"win_cond":2,"entry_fee":1500}`, DurationSec: 3600,
	}
	if err := db.CreateCompetition(ctx, comp, true); err != nil {
		t.Fatal(err)
	}
	if _, _, err := db.JoinCompetition(ctx, comp.ID, 2, 0); err != nil {
		t.Fatal(err)
	}
	if silver, _ := profileMoney(t, db, 2); silver != 3500 {
		t.Fatalf("加入后应为 3500，实得 %d", silver)
	}
	if got := competitionBudgetOf(t, db, 2); got != CompetitionBudgetDefault-1500 {
		t.Fatalf("加入后预算应扣 1500，实得 %d", got)
	}
	// 普通成员退出 → 只退自己。
	if _, err := db.LeaveCompetition(ctx, comp.ID, 2); err != nil {
		t.Fatal(err)
	}
	if silver, _ := profileMoney(t, db, 2); silver != 5000 {
		t.Fatalf("退出应全额退款到 5000，实得 %d", silver)
	}
	if got := competitionBudgetOf(t, db, 2); got != CompetitionBudgetDefault {
		t.Fatalf("退出应返还预算到上限，实得 %d", got)
	}
	// 幂等：再次调用退款事务不得二次加钱。
	tx, err := db.SQL.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := refundCompetitionEntryFeeTx(ctx, tx, 2, 1500, comp.ID, comp.CondJSON); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	if silver, _ := profileMoney(t, db, 2); silver != 5000 {
		t.Fatalf("重复退款不得二次加钱，实得 %d", silver)
	}
}

// 房主报名阶段取消 → 整场解散，全员退款（银币+预算）。
func TestCompetitionOwnerCancelRefundsAll(t *testing.T) {
	db := openSocialTestDB(t)
	ctx := context.Background()
	setProfileMoney(t, db, 1, 5000, 0)
	setProfileMoney(t, db, 2, 5000, 0)
	setProfileMoney(t, db, 3, 5000, 0)

	comp := &Competition{
		ID: "owner-cancel", Name: "Cup", State: CompetitionCreated, Owner: 1,
		MaxMembers: 4, CondJSON: `{"win_cond":2,"entry_fee":1000}`, DurationSec: 3600,
	}
	if err := db.CreateCompetition(ctx, comp, true); err != nil {
		t.Fatal(err)
	}
	for _, uid := range []int64{2, 3} {
		if _, _, err := db.JoinCompetition(ctx, comp.ID, uid, 0); err != nil {
			t.Fatal(err)
		}
	}
	got, err := db.LeaveCompetition(ctx, comp.ID, 1)
	if err != nil {
		t.Fatal(err)
	}
	if got != nil {
		t.Fatalf("房主取消应解散整场，实得 %+v", got)
	}
	for _, uid := range []int64{1, 2, 3} {
		if silver, _ := profileMoney(t, db, uid); silver != 5000 {
			t.Fatalf("uid=%d 应退款到 5000，实得 %d", uid, silver)
		}
		if budget := competitionBudgetOf(t, db, uid); budget != CompetitionBudgetDefault {
			t.Fatalf("uid=%d 预算应返还到上限，实得 %d", uid, budget)
		}
	}
	if _, err := db.GetCompetition(ctx, comp.ID); !errors.Is(err, ErrCompetitionNotFound) {
		t.Fatalf("解散后赛事应不存在，实得 %v", err)
	}
}

// 金币报名退出退款；比赛中不退。
func TestCompetitionGoldRefundAndNoRefundAfterStart(t *testing.T) {
	db := openSocialTestDB(t)
	ctx := context.Background()
	setProfileMoney(t, db, 1, 5000, 8000)
	setProfileMoney(t, db, 2, 5000, 8000)

	comp := &Competition{
		ID: "gold-refund", Name: "Cup", State: CompetitionCreated, Owner: 1,
		MaxMembers: 4, CondJSON: `{"win_cond":2,"entry_fee":1500,"fee_currency":1}`, DurationSec: 3600,
	}
	if err := db.CreateCompetition(ctx, comp, true); err != nil {
		t.Fatal(err)
	}
	if _, _, err := db.JoinCompetition(ctx, comp.ID, 2, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := db.LeaveCompetition(ctx, comp.ID, 2); err != nil {
		t.Fatal(err)
	}
	if _, gold := profileMoney(t, db, 2); gold != 8000 {
		t.Fatalf("金币退出应退到 8000，实得 %d", gold)
	}

	// 开始后退出必须被拒绝且不退款。
	setProfileMoney(t, db, 3, 5000, 8000)
	if _, _, err := db.JoinCompetition(ctx, comp.ID, 3, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := db.StartCompetition(ctx, comp.ID, 1); err != nil {
		t.Fatal(err)
	}
	if _, err := db.LeaveCompetition(ctx, comp.ID, 3); !errors.Is(err, ErrCompetitionState) {
		t.Fatalf("比赛中退出应拒绝，实得 %v", err)
	}
	if _, gold := profileMoney(t, db, 3); gold != 6500 {
		t.Fatalf("比赛中退出不得退款，实得 %d", gold)
	}
}

// 发奖给冠军 + KV 防重复（银币/金币两种费种）。
func TestCompetitionAwardPrizeOnce(t *testing.T) {
	db := openSocialTestDB(t)
	ctx := context.Background()
	setProfileMoney(t, db, 1, 1000, 1000)

	ok, err := db.AwardCompetitionPrize(ctx, "award-silver", 1, 5100, false)
	if err != nil || !ok {
		t.Fatalf("首次发奖应成功：ok=%v err=%v", ok, err)
	}
	if silver, _ := profileMoney(t, db, 1); silver != 6100 {
		t.Fatalf("银币奖金应加 5100，实得 %d", silver)
	}
	ok, err = db.AwardCompetitionPrize(ctx, "award-silver", 1, 5100, false)
	if err != nil || ok {
		t.Fatalf("重复发奖应跳过：ok=%v err=%v", ok, err)
	}
	if silver, _ := profileMoney(t, db, 1); silver != 6100 {
		t.Fatalf("重复发奖不得二次加钱，实得 %d", silver)
	}
	// 金币费种。
	ok, err = db.AwardCompetitionPrize(ctx, "award-gold", 1, 3000, true)
	if err != nil || !ok {
		t.Fatalf("金币发奖应成功：ok=%v err=%v", ok, err)
	}
	if _, gold := profileMoney(t, db, 1); gold != 4000 {
		t.Fatalf("金币奖金应加 3000，实得 %d", gold)
	}
	// amount<=0 不写 KV、不发钱。
	ok, err = db.AwardCompetitionPrize(ctx, "award-zero", 1, 0, false)
	if err != nil || ok {
		t.Fatalf("零奖金应跳过：ok=%v err=%v", ok, err)
	}
}
