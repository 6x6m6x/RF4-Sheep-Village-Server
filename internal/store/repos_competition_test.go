package store

import (
	"context"
	"errors"
	"testing"
)

func TestCompetitionLifecycleAndPermissions(t *testing.T) {
	db := openSocialTestDB(t)
	ctx := context.Background()
	comp := &Competition{
		ID: "comp-1", Name: "Cup", State: CompetitionCreated, Owner: 1,
		MaxMembers: 4, CondJSON: `{"win_cond":2}`, DurationSec: 3600,
	}
	if err := db.CreateCompetition(ctx, comp, true); err != nil {
		t.Fatal(err)
	}
	got, err := db.GetCompetition(ctx, comp.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.State != CompetitionRegistration || len(got.Members) != 1 {
		t.Fatalf("created=%+v", got)
	}
	if !got.Members[0].Ready || got.Members[0].Team != 1 {
		t.Fatalf("创建者应为队长且已准备（官服 6/16 f1=1/f2=2），实得 %+v", got.Members[0])
	}
	if _, joined, err := db.JoinCompetition(ctx, comp.ID, 2, 0); err != nil || !joined {
		t.Fatalf("join: joined=%v err=%v", joined, err)
	}
	if _, joined, err := db.JoinCompetition(ctx, comp.ID, 2, 0); err != nil || joined {
		t.Fatalf("repeat join: joined=%v err=%v", joined, err)
	}
	if _, changed, err := db.SetCompetitionReady(ctx, comp.ID, 2, true); err != nil || !changed {
		t.Fatalf("ready: changed=%v err=%v", changed, err)
	}
	if _, changed, err := db.SetCompetitionReady(ctx, comp.ID, 2, true); err != nil || changed {
		t.Fatalf("repeat ready: changed=%v err=%v", changed, err)
	}
	renamed := "Renamed"
	if _, err := db.UpdateCompetition(ctx, comp.ID, 2, CompetitionPatch{Name: &renamed}); !errors.Is(err, ErrCompetitionForbidden) {
		t.Fatalf("non-owner update err=%v", err)
	}
	if updated, err := db.UpdateCompetition(ctx, comp.ID, 1, CompetitionPatch{Name: &renamed}); err != nil || updated.Name != renamed {
		t.Fatalf("owner update=%+v err=%v", updated, err)
	}
	if _, err := db.StartCompetition(ctx, comp.ID, 2); !errors.Is(err, ErrCompetitionForbidden) {
		t.Fatalf("non-owner start err=%v", err)
	}
	if _, err := db.KickCompetitionMember(ctx, comp.ID, 2, 1); !errors.Is(err, ErrCompetitionForbidden) {
		t.Fatalf("non-owner kick err=%v", err)
	}
	kicked, err := db.KickCompetitionMember(ctx, comp.ID, 1, 2)
	if err != nil || len(kicked.Members) != 1 {
		t.Fatalf("kick=%+v err=%v", kicked, err)
	}
	if _, joined, err := db.JoinCompetition(ctx, comp.ID, 2, 0); err != nil || !joined {
		t.Fatalf("rejoin: joined=%v err=%v", joined, err)
	}
	started, err := db.StartCompetition(ctx, comp.ID, 1)
	if err != nil || started.State != CompetitionRunning || started.StartedTS <= 0 {
		t.Fatalf("started=%+v err=%v", started, err)
	}
}

func TestCompetitionLeaveTransfersOwnerAndResultsPersist(t *testing.T) {
	db := openSocialTestDB(t)
	ctx := context.Background()
	comp := &Competition{
		ID: "comp-2", Name: "Cup", State: CompetitionCreated, Owner: 10,
		MaxMembers: 4, CondJSON: `{"win_cond":8}`, DurationSec: 3600,
	}
	if err := db.CreateCompetition(ctx, comp, true); err != nil {
		t.Fatal(err)
	}
	if _, _, err := db.JoinCompetition(ctx, comp.ID, 20, 0); err != nil {
		t.Fatal(err)
	}
	afterLeave, err := db.LeaveCompetition(ctx, comp.ID, 10)
	if err != nil || afterLeave.Owner != 20 || len(afterLeave.Members) != 1 {
		t.Fatalf("after leave=%+v err=%v", afterLeave, err)
	}
	if _, err := db.StartCompetition(ctx, comp.ID, 20); err != nil {
		t.Fatal(err)
	}
	if _, err := db.FinishCompetition(ctx, comp.ID); err != nil {
		t.Fatal(err)
	}
	rows := []CompetitionResult{
		{CompID: comp.ID, UID: 20, Rank: 1, Score: 900, WeightG: 900, Grade: 2, UpdatedTS: 100},
	}
	if err := db.SaveCompetitionResults(ctx, comp.ID, rows); err != nil {
		t.Fatal(err)
	}
	saved, err := db.ListCompetitionResults(ctx, comp.ID)
	if err != nil || len(saved) != 1 || saved[0].UID != 20 || saved[0].Rank != 1 {
		t.Fatalf("saved=%+v err=%v", saved, err)
	}
}

// 报名扣门票：门票与银币同为协议单位（1500=15银币），扣款与报名必须在同一事务。
// 覆盖：创建者扣费 / 加入者扣费 / 重复加入不重扣 / 余额不足整笔回滚 / 免门票不扣 / 流水记账。
func TestCompetitionEntryFeeDebitAtomic(t *testing.T) {
	db := openSocialTestDB(t)
	ctx := context.Background()
	setSilver := func(uid, silver int64) {
		_, err := db.SQL.ExecContext(ctx, `
			INSERT INTO profile(uid, name, silver, created_ts, updated_ts)
			VALUES(?, 'player', ?, 1, 1)
			ON CONFLICT(uid) DO UPDATE SET silver=excluded.silver`, uid, silver)
		if err != nil {
			t.Fatal(err)
		}
	}
	silverOf := func(uid int64) int64 {
		var n int64
		if err := db.SQL.QueryRowContext(ctx, `SELECT silver FROM profile WHERE uid=?`, uid).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}

	// 1) 创建者（首位参赛者）扣门票，比赛成功创建。
	setSilver(1, 5000)
	comp := &Competition{
		ID: "fee-1", Name: "Cup", State: CompetitionCreated, Owner: 1,
		MaxMembers: 4, CondJSON: `{"win_cond":7,"entry_fee":1500}`, DurationSec: 3600,
	}
	if err := db.CreateCompetition(ctx, comp, true); err != nil {
		t.Fatal(err)
	}
	if got := silverOf(1); got != 3500 {
		t.Fatalf("创建者扣门票后余额应为 3500, 实得 %d", got)
	}

	// 2) 加入者扣门票；重复加入幂等，不再扣。
	setSilver(2, 2000)
	if _, joined, err := db.JoinCompetition(ctx, comp.ID, 2, 0); err != nil || !joined {
		t.Fatalf("join: joined=%v err=%v", joined, err)
	}
	if got := silverOf(2); got != 500 {
		t.Fatalf("加入者扣门票后余额应为 500, 实得 %d", got)
	}
	if _, joined, err := db.JoinCompetition(ctx, comp.ID, 2, 0); err != nil || joined {
		t.Fatalf("repeat join: joined=%v err=%v", joined, err)
	}
	if got := silverOf(2); got != 500 {
		t.Fatalf("重复加入不应重复扣费, 余额实得 %d", got)
	}

	// 3) 余额不足：报错、不成为成员、余额不变。
	setSilver(3, 100)
	if _, _, err := db.JoinCompetition(ctx, comp.ID, 3, 0); !errors.Is(err, ErrCompetitionInsufficientFunds) {
		t.Fatalf("余额不足应返回 ErrCompetitionInsufficientFunds, 实得 %v", err)
	}
	if got := silverOf(3); got != 100 {
		t.Fatalf("余额不足不应扣钱, 余额实得 %d", got)
	}
	gotComp, err := db.GetCompetition(ctx, comp.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range gotComp.Members {
		if m.UID == 3 {
			t.Fatal("余额不足却成为参赛成员")
		}
	}

	// 4) 创建者余额不足：整笔回滚，比赛行也不应留下。
	setSilver(10, 100)
	bad := &Competition{
		ID: "fee-bad", Name: "Cup", State: CompetitionCreated, Owner: 10,
		MaxMembers: 4, CondJSON: `{"win_cond":7,"entry_fee":1500}`, DurationSec: 3600,
	}
	if err := db.CreateCompetition(ctx, bad, true); !errors.Is(err, ErrCompetitionInsufficientFunds) {
		t.Fatalf("创建者余额不足应报错, 实得 %v", err)
	}
	if got := silverOf(10); got != 100 {
		t.Fatalf("回滚后创建者余额应不变, 实得 %d", got)
	}
	if _, err := db.GetCompetition(ctx, bad.ID); !errors.Is(err, ErrCompetitionNotFound) {
		t.Fatalf("余额不足时比赛不应创建, 实得 %v", err)
	}

	// 5) 免门票不扣款。
	setSilver(20, 100)
	free := &Competition{
		ID: "fee-free", Name: "Free", State: CompetitionCreated, Owner: 20,
		MaxMembers: 4, CondJSON: `{"win_cond":2}`, DurationSec: 3600,
	}
	if err := db.CreateCompetition(ctx, free, true); err != nil {
		t.Fatal(err)
	}
	if got := silverOf(20); got != 100 {
		t.Fatalf("免门票不应扣款, 实得 %d", got)
	}

	// 6) 流水：两条 competition_entry，各 -1500。
	var cnt int
	if err := db.SQL.QueryRowContext(ctx, `
		SELECT COUNT(*) FROM txn WHERE kind='competition_entry' AND silver_delta=-1500`).Scan(&cnt); err != nil {
		t.Fatal(err)
	}
	if cnt != 2 {
		t.Fatalf("应有 2 条报名扣费流水, 实得 %d", cnt)
	}
}

// 同一账号留下多场历史赛事时，uid 反查必须命中当前仍在报名/进行中的那场。
// 6/8/6/10/6/11/6/12 都不带比赛 ID，取错旧赛事会同时导致无法开始、聊天推错人。
func TestCompetitionForUserPrefersActiveAndNewest(t *testing.T) {
	db := openSocialTestDB(t)
	ctx := context.Background()
	for _, id := range []string{"old-1", "active-2", "active-3"} {
		c := &Competition{
			ID: id, Name: id, State: CompetitionCreated, Owner: 42,
			MaxMembers: 4, CondJSON: `{"win_cond":8}`, DurationSec: 3600,
		}
		if err := db.CreateCompetition(ctx, c, true); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := db.SQL.ExecContext(ctx,
		`UPDATE competition SET state=3 WHERE id='old-1'`); err != nil {
		t.Fatal(err)
	}
	got, err := db.CompetitionForUser(ctx, 42)
	if err != nil {
		t.Fatal(err)
	}
	if got == nil || got.ID != "active-3" {
		t.Fatalf("应取最近一场活跃赛事 active-3，实得 %+v", got)
	}
}

// 6/1 列表实包每项都带 f23 参赛者数组；列表查询必须加载成员，
// 否则客户端显示 0/4 且房主开始按钮不可用。
func TestListCompetitionsLoadsMembers(t *testing.T) {
	db := openSocialTestDB(t)
	ctx := context.Background()
	c := &Competition{
		ID: "list-1", Name: "杯赛", State: CompetitionRegistration, Owner: 7,
		MaxMembers: 4, CondJSON: `{"win_cond":8}`, DurationSec: 3600,
	}
	if err := db.CreateCompetition(ctx, c, true); err != nil {
		t.Fatal(err)
	}
	if _, _, err := db.JoinCompetition(ctx, c.ID, 9, 0); err != nil {
		t.Fatal(err)
	}
	rows, err := db.ListCompetitions(ctx, nil)
	if err != nil || len(rows) != 1 {
		t.Fatalf("list=%+v err=%v", rows, err)
	}
	if len(rows[0].Members) != 2 || rows[0].Members[0].UID != 7 || rows[0].Members[0].Team != 1 {
		t.Fatalf("列表成员应含房主(队长)与参赛者，实得 %+v", rows[0].Members)
	}
}

// 老赛事漏写房主成员行时，6/12 请求（不带比赛 ID）仍要按 owner 反查到比赛。
func TestCompetitionForUserFallsBackToOwner(t *testing.T) {
	db := openSocialTestDB(t)
	ctx := context.Background()
	if _, err := db.SQL.ExecContext(ctx, `
		INSERT INTO competition(id,name,state,owner,map_key,max_members,cond_json,created_ts)
		VALUES('legacy-1','老比赛',1,77,'level_a',4,'{"win_cond":2}',100)`); err != nil {
		t.Fatal(err)
	}
	got, err := db.CompetitionForUser(ctx, 77)
	if err != nil || got == nil || got.ID != "legacy-1" {
		t.Fatalf("按 owner 回退反查失败: got=%+v err=%v", got, err)
	}
}

// TestActiveCompetitionForUserIgnoresFinished 回归：官服行为是比赛结束后
// 赛事从列表销毁，上线/加载时不得拿到已结束赛事（否则客户端反复弹确认框）。
// 只有玩家主动查 6/3 结果时才允许 CompetitionForUser 回退到历史赛事。
func TestActiveCompetitionForUserIgnoresFinished(t *testing.T) {
	db := openSocialTestDB(t)
	ctx := context.Background()
	c := &Competition{
		ID: "finished-only", Name: "已结束的比赛", State: CompetitionFinished, Owner: 88,
		MaxMembers: 4, CondJSON: `{"win_cond":2}`, DurationSec: 3600,
	}
	if err := db.CreateCompetition(ctx, c, true); err != nil {
		t.Fatal(err)
	}
	if _, err := db.SQL.ExecContext(ctx, `UPDATE competition SET state=3 WHERE id='finished-only'`); err != nil {
		t.Fatal(err)
	}
	// 旧函数仍应返回已结束赛事（6/3 结果查询需要）。
	legacy, err := db.CompetitionForUser(ctx, 88)
	if err != nil || legacy == nil || legacy.ID != "finished-only" {
		t.Fatalf("CompetitionForUser 应保留历史赛事供结果查询: %+v %v", legacy, err)
	}
	// 新函数只查活跃，已结束赛事应不可见。
	active, err := db.ActiveCompetitionForUser(ctx, 88)
	if err != nil {
		t.Fatal(err)
	}
	if active != nil {
		t.Fatalf("ActiveCompetitionForUser 不应返回已结束赛事, 实得 %+v", active)
	}
}

// TestListCompetitionsHidesFinished 回归：官服比赛结束后从列表销毁。
// 6/1 列表不应再列出已结束(state=3)/已中止(state=0)赛事。
func TestListCompetitionsHidesFinished(t *testing.T) {
	db := openSocialTestDB(t)
	ctx := context.Background()
	for _, row := range []struct {
		id    string
		state int64
	}{
		{"done-1", CompetitionFinished},
		{"abort-1", CompetitionAborted},
		{"live-1", CompetitionRegistration},
	} {
		c := &Competition{
			ID: row.id, Name: row.id, State: row.state, Owner: 99,
			MaxMembers: 4, CondJSON: `{"win_cond":2}`, DurationSec: 3600,
		}
		if err := db.CreateCompetition(ctx, c, true); err != nil {
			t.Fatal(err)
		}
		if row.state == CompetitionFinished || row.state == CompetitionAborted {
			if _, err := db.SQL.ExecContext(ctx, `UPDATE competition SET state=? WHERE id=?`, row.state, row.id); err != nil {
				t.Fatal(err)
			}
		}
	}
	rows, err := db.ListCompetitions(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 || rows[0].ID != "live-1" {
		t.Fatalf("列表应只含活跃赛事 live-1, 实得 %+v", rows)
	}
}
