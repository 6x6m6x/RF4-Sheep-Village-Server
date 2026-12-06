package gameserver

import (
	"context"
	"testing"
	"time"

	"rf4server/internal/proto"
	"rf4server/internal/store"
	"rf4server/internal/wiregen"
)

func compMoneyOf(db *store.DB, uid int64) (int64, int64) {
	var silver, gold int64
	if err := db.SQL.QueryRow(`SELECT silver, gold FROM profile WHERE uid=?`, uid).Scan(&silver, &gold); err != nil {
		return 0, 0
	}
	return silver, gold
}

func setCompMoney(t *testing.T, db *store.DB, uid, silver, gold int64) {
	t.Helper()
	_, err := db.SQL.Exec(`
		INSERT INTO profile(uid, name, silver, gold, created_ts, updated_ts)
		VALUES(?, 'player', ?, ?, 1, 1)
		ON CONFLICT(uid) DO UPDATE SET silver=excluded.silver, gold=excluded.gold`, uid, silver, gold)
	if err != nil {
		t.Fatal(err)
	}
}

// 银币收费赛结算后冠军真收到奖金（门票1500×2人×0.85=2550），重复结算不重复发。
func TestCompetitionSettlementAwardsWinner(t *testing.T) {
	const owner, joiner = 2000001, 2000002
	env := newDLineTestEnv(t, owner)
	registerCompetitionHandlers(env.srv.dispatch)
	ctx := context.Background()
	setCompMoney(t, env.db, owner, 10000, 0)
	setCompMoney(t, env.db, joiner, 10000, 0)

	feeObj := wiregen.MustMakeObj("idmlhhjaepi", map[int]*proto.Value{
		0: proto.StrVal(""), 2: proto.StrVal("银币赛"), 7: proto.U32(4),
		8: proto.StrVal("level_a"), 10: proto.U64(1500), 21: proto.U32(8),
	})
	created := env.invoke(t, 6, 4, proto.Args524(feeObj, proto.StrVal("")))
	compID := *created.Fields[0].Str
	// 门票各扣 1500
	if s, _ := compMoneyOf(env.db, owner); s != 8500 {
		t.Fatalf("房主门票后应 8500, 实得 %d", s)
	}

	env.sess.Userid = joiner
	env.invoke(t, 6, 7, proto.Args524(proto.StrVal(compID)))
	if s, _ := compMoneyOf(env.db, joiner); s != 8500 {
		t.Fatalf("加入者门票后应 8500, 实得 %d", s)
	}

	// 房主开赛
	env.sess.Userid = owner
	env.invoke(t, 6, 12, proto.Args524(proto.StrVal(compID)))
	// 让比赛到期（把 started_ts 往前挪），并写入渔获：joiner 更重 → 冠军
	if _, err := env.db.SQL.Exec(`UPDATE competition SET started_ts=?, duration_sec=1 WHERE id=?`, float64(time.Now().Unix()-10), compID); err != nil {
		t.Fatal(err)
	}
	if err := env.db.CatchLogInsert(ctx, owner, "level_a", 1, "perch", "鲈鱼", 500, 0.3, "keep", "worm", 2, 8, 20, "level_a"); err != nil {
		t.Fatal(err)
	}
	if err := env.db.CatchLogInsert(ctx, joiner, "level_a", 1, "perch", "鲈鱼", 900, 0.4, "keep", "worm", 2, 8, 20, "level_a"); err != nil {
		t.Fatal(err)
	}
	// 渔获 ts 对齐到时间窗内（started+1），避免结算秒级 finished_ts 截断把它排除。
	if _, err := env.db.SQL.Exec(`UPDATE catch_log SET ts=?`, float64(time.Now().Unix()-9)); err != nil {
		t.Fatal(err)
	}
	// 6/3 触发结算+发奖
	env.invoke(t, 6, 3, nil)

	// 奖池 = 1500×2×0.85 = 2550，冠军是 joiner（900g）
	if s, _ := compMoneyOf(env.db, joiner); s != 8500+2550 {
		t.Fatalf("冠军应收到奖金 2550 → 11050, 实得 %d", s)
	}
	if s, _ := compMoneyOf(env.db, owner); s != 8500 {
		t.Fatalf("非冠军不应收到奖金, 实得 %d", s)
	}

	// KV 防重复：再次遍历发奖不得二次加钱
	c, err := env.db.GetCompetition(ctx, compID)
	if err != nil {
		t.Fatal(err)
	}
	standings, err := env.srv.buildCompetitionStandings(ctx, c)
	if err != nil {
		t.Fatal(err)
	}
	env.srv.awardCompetitionPrizeIfNeeded(nil, c, standings)
	if s, _ := compMoneyOf(env.db, joiner); s != 8500+2550 {
		t.Fatalf("重复发奖不得二次加钱, 实得 %d", s)
	}
}

// 金币收费赛：6/4 对象 f11=1 报名扣 gold 不扣 silver，结算发奖也加 gold。
func TestCompetitionGoldSettlementAwardsWinner(t *testing.T) {
	const owner = 2000011
	env := newDLineTestEnv(t, owner)
	registerCompetitionHandlers(env.srv.dispatch)
	ctx := context.Background()
	setCompMoney(t, env.db, owner, 5000, 10000)

	goldObj := wiregen.MustMakeObj("idmlhhjaepi", map[int]*proto.Value{
		0: proto.StrVal(""), 2: proto.StrVal("金币赛"), 7: proto.U32(4),
		8: proto.StrVal("level_a"), 10: proto.U64(2000), 11: proto.U32(1),
		21: proto.U32(8), 26: proto.StrVal("CN"),
	})
	created := env.invoke(t, 6, 4, proto.Args524(goldObj, proto.StrVal("")))
	compID := *created.Fields[0].Str
	// 回显：f11=1 金币、f25=0 无佣金、f26=CN、f24=2000（无佣金）
	if got := created.Fields[11].Num; got == nil || *got != 1 {
		t.Fatalf("f11 应为金币 1, 实得 %v", got)
	}
	if got := created.Fields[25].Num; got == nil || *got != 0 {
		t.Fatalf("金币赛 f25 佣金率应为 0, 实得 %v", got)
	}
	if created.Fields[26].Str == nil || *created.Fields[26].Str != "CN" {
		t.Fatalf("f26 应为 CN, 实得 %v", created.Fields[26].Str)
	}
	if s, g := compMoneyOf(env.db, owner); s != 5000 || g != 8000 {
		t.Fatalf("金币报名应只扣 gold：silver=%d gold=%d", s, g)
	}

	// 开赛、到期、一尾渔获、结算
	env.invoke(t, 6, 12, proto.Args524(proto.StrVal(compID)))
	if _, err := env.db.SQL.Exec(`UPDATE competition SET started_ts=?, duration_sec=1 WHERE id=?`, float64(time.Now().Unix()-10), compID); err != nil {
		t.Fatal(err)
	}
	if err := env.db.CatchLogInsert(ctx, owner, "level_a", 1, "perch", "鲈鱼", 900, 0.4, "keep", "worm", 2, 8, 20, "level_a"); err != nil {
		t.Fatal(err)
	}
	if _, err := env.db.SQL.Exec(`UPDATE catch_log SET ts=?`, float64(time.Now().Unix()-9)); err != nil {
		t.Fatal(err)
	}
	env.invoke(t, 6, 3, nil)

	// 奖池 = 2000×1×1.0 = 2000，金币发给冠军
	if s, g := compMoneyOf(env.db, owner); s != 5000 || g != 8000+2000 {
		t.Fatalf("金币奖金应加 2000：silver=%d gold=%d", s, g)
	}
}

// 银币赛对象回显：f11=0、f25=0.15、f26=GL。
func TestCompetitionSilverObjectFeeFields(t *testing.T) {
	c := &store.Competition{
		ID: "silver-obj", CondJSON: `{"win_cond":8,"entry_fee":1500}`,
		Members: []store.CompetitionMember{{UID: 1}, {UID: 2}},
	}
	obj := buildCompetitionObject(c)
	if got := obj.Fields[11].Num; got == nil || *got != 0 {
		t.Fatalf("银币赛 f11 应为 0, 实得 %v", got)
	}
	if got := obj.Fields[25].Num; got == nil || proto.F32FromBits(uint32(*got)) != 0.15 {
		t.Fatalf("银币赛 f25 应为 0.15(float32位型), 实得 %v", got)
	}
	if got := obj.Fields[26].Str; got == nil || *got != "GL" {
		t.Fatalf("银币赛 f26 应为 GL, 实得 %v", got)
	}
}
