package gameserver

import (
	"testing"

	"rf4server/internal/logging"
	"rf4server/internal/proto"
	"rf4server/internal/store"
)

// 手册 §7：已结束比赛的 6/8 是"确认成绩"，只标记 confirmed=1，
// 绝不删成员行（成绩单参与者不能缺失），也不广播 6/16。
func TestCompetitionConfirmResultKeepsMembers(t *testing.T) {
	s, db := newRigTestServer(t)
	registerCompetitionHandlers(s.dispatch)
	const owner, player = int64(3000001), int64(3000002)

	env := &dlineTestEnv{srv: s, db: db, sess: &Session{ID: 1, Userid: owner, Srv: s, log: logging.Discard()}}
	created := env.invoke(t, 6, 4, proto.Args524(
		proto.StrVal("杯赛"), proto.StrVal("level_a"), proto.U32(4), proto.U32(2),
	))
	compID := *created.Fields[0].Str
	if _, _, err := db.JoinCompetition(t.Context(), compID, player, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := db.StartCompetition(t.Context(), compID, owner); err != nil {
		t.Fatal(err)
	}
	if _, err := db.FinishCompetition(t.Context(), compID); err != nil {
		t.Fatal(err)
	}

	// 玩家身份发 6/8：确认成绩。
	guestCtx := &Ctx{Sess: &Session{ID: 9, Userid: player, Srv: s, log: logging.Discard()},
		Main: 6, Sub: 8, Tree: proto.Args524(), ExpectResponse: true, Log: logging.Discard()}
	body, handled := hCompetitionLeave(guestCtx)
	if !handled || body == nil {
		t.Fatalf("6/8 确认成绩应返回 null 响应: handled=%v", handled)
	}
	// 成员行必须还在，且该玩家 confirmed=1。
	c, err := db.GetCompetition(t.Context(), compID)
	if err != nil {
		t.Fatal(err)
	}
	if len(c.Members) != 2 {
		t.Fatalf("确认成绩绝不删成员行，应仍 2 人，实得 %d", len(c.Members))
	}
	var confirmed int
	if err := db.SQL.QueryRow(`SELECT confirmed FROM competition_member WHERE comp_id=? AND uid=?`, compID, player).Scan(&confirmed); err != nil {
		t.Fatal(err)
	}
	if confirmed != 1 {
		t.Fatalf("6/8 后该成员 confirmed 应为 1, 实得 %d", confirmed)
	}
	// 不应有 6/16 广播（已结束确认不推送）。
	if len(guestCtx.afterResponse) != 0 {
		t.Fatalf("已结束确认成绩不应广播 6/16, 实得 %d 个回调", len(guestCtx.afterResponse))
	}
	// 幂等：重复确认不报错、成员仍在。
	if err := db.ConfirmCompetitionMember(t.Context(), compID, player); err != nil {
		t.Fatalf("重复确认应幂等, err=%v", err)
	}
	c, _ = db.GetCompetition(t.Context(), compID)
	if len(c.Members) != 2 {
		t.Fatal("重复确认后成员行仍应在")
	}
}

// 报名阶段的 6/8 仍是退出退款（不是确认），保持第 2 项语义。
func TestCompetitionRegistrationLeaveStillRefunds(t *testing.T) {
	env := newDLineTestEnv(t, 1)
	db := env.db
	ctx := t.Context()
	setCompMoney(t, db, 1, 5000, 0)
	setCompMoney(t, db, 2, 5000, 0)
	comp := &store.Competition{
		ID: "reg-leave", Name: "Cup", State: store.CompetitionCreated, Owner: 1,
		MaxMembers: 4, CondJSON: `{"win_cond":2,"entry_fee":1000}`, DurationSec: 3600,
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
	if silver, _ := compMoneyOf(db, 2); silver != 5000 {
		t.Fatalf("报名阶段退出应退款到 5000, 实得 %d", silver)
	}
}
