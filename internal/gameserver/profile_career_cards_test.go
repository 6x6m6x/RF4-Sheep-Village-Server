package gameserver

import (
	"context"
	"testing"
	"time"

	"rf4server/internal/proto"
)

// TestProfile307CareerStatCards 锁定统计页另外四张生涯计数卡的数据源：
// 307.f13（322）的 f2 断竿、f3 断轮、f6 参赛、f7 获胜。
//
// 四项全部读 player_counters 的权威计数器，而不是数业务表行：
//   - item_damage_log 把摩擦片磨穿也记成 reel_overload，按日志数会把普通
//     磨损当成坏轮；
//   - competition_member / competition_result 会被删除（退出、被踢、整场
//     清理），按行数数出来的是「当前还剩多少」，生涯卡必须单调不减。
//
// 他玩家的计数一律不计入当前玩家。
func TestProfile307CareerStatCards(t *testing.T) {
	t.Parallel()
	srv, db := newEconomyTxTestServer(t)
	ctx := context.Background()
	const uid = int64(1000001)
	const peer = int64(1000002)

	counters := []struct {
		who int64
		key string
		val int64
	}{
		{uid, "rod_breaks", 2},
		{uid, "reel_breaks", 1},
		{uid, careerCounterCompetitions, 2},
		{uid, careerCounterWins, 1},
		{peer, "rod_breaks", 9},
		{peer, careerCounterCompetitions, 7},
		{peer, careerCounterWins, 5},
	}
	for _, c := range counters {
		if _, err := db.SQL.Exec(`INSERT OR REPLACE INTO player_counters(uid,key,value) VALUES(?,?,?)`,
			c.who, c.key, c.val); err != nil {
			t.Fatal(err)
		}
	}
	// 摩擦片磨穿也写 reel_overload。这里塞 5 条，而 reel_breaks 计数器只有 1：
	// 按日志数会得到 5，按计数器得到 1，正好把两种口径区分开，防止实现退化成数日志。
	for i := 0; i < 5; i++ {
		if _, err := db.SQL.Exec(`INSERT INTO item_damage_log(uid,item_guid,item_id,event,created_ts) VALUES(?,?,?,?,?)`,
			uid, "reel-guid", "spin_7002", "reel_overload", float64(i)); err != nil {
			t.Fatal(err)
		}
	}
	// 业务表里塞入会被删除的行，证明计数不受这些行影响：
	// 如果实现退化成数 competition_member / competition_result，这里会数出 2/1，
	// 与计数器一致反而看不出口径差异，所以这里故意与计数器取不同值。
	for _, m := range []struct {
		comp string
		who  int64
	}{{"comp_a", uid}, {"comp_b", uid}, {"comp_peer", peer}} {
		if _, err := db.SQL.Exec(`INSERT OR REPLACE INTO competition_member(comp_id,uid,team,ready) VALUES(?,?,?,?)`,
			m.comp, m.who, 0, 1); err != nil {
			t.Fatal(err)
		}
	}
	// 成绩表只留 1 条 rank=1，而 wins 计数器是 1；再插入一条 rank=1 给 uid 会让
	// 数行的实现得到 2，从而与计数器区分开。
	if _, err := db.SQL.Exec(`INSERT OR REPLACE INTO competition_result(comp_id,uid,rank) VALUES(?,?,?)`, "comp_a", uid, 1); err != nil {
		t.Fatal(err)
	}
	if _, err := db.SQL.Exec(`INSERT OR REPLACE INTO competition_result(comp_id,uid,rank) VALUES(?,?,?)`, "comp_b", uid, 1); err != nil {
		t.Fatal(err)
	}

	profile, err := srv.BuildProfile307(ctx, uid)
	if err != nil {
		t.Fatal(err)
	}
	f13 := profile.Field(13)
	stats := f13.Tree()
	if stats == nil || stats.Class != "kkmhfbeldpg" {
		t.Fatalf("307.f13 应为 kkmhfbeldpg，实得 %+v", stats)
	}
	cases := []struct {
		field int
		name  string
		want  uint32
	}{
		{2, "断竿", 2},
		{3, "断轮", 1},
		{6, "参赛", 2},
		{7, "获胜", 1},
	}
	for _, c := range cases {
		f := stats.Field(c.field)
		if got := f.U32(); got != c.want {
			t.Fatalf("322.f%d %s=%d，期望 %d（按计数器口径）", c.field, c.name, got, c.want)
		}
	}
}

// TestCareerCountersSurviveCompetitionRowDeletion 锁定生涯计数的单调性：
// 退出竞赛（删 competition_member）与整场结果清理（删 competition_result）
// 之后，参赛/获胜计数都不回退。这是 #704 按行数计数的核心缺陷。
func TestCareerCountersSurviveCompetitionRowDeletion(t *testing.T) {
	t.Parallel()
	srv, db := newEconomyTxTestServer(t)
	ctx := context.Background()
	const uid = int64(1000001)

	srv.bumpCareerCounter(uid, careerCounterCompetitions)
	srv.bumpCareerCounter(uid, careerCounterWins)
	if _, err := db.SQL.Exec(`INSERT INTO competition_member(comp_id,uid,team,ready) VALUES('c1',?,0,1)`, uid); err != nil {
		t.Fatal(err)
	}
	if _, err := db.SQL.Exec(`INSERT INTO competition_result(comp_id,uid,rank) VALUES('c1',?,1)`, uid); err != nil {
		t.Fatal(err)
	}
	before := srv.careerStatCards(ctx, uid)

	// 模拟退出/被踢/整场清理：业务行全删。
	if _, err := db.SQL.Exec(`DELETE FROM competition_member WHERE uid=?`, uid); err != nil {
		t.Fatal(err)
	}
	if _, err := db.SQL.Exec(`DELETE FROM competition_result WHERE uid=?`, uid); err != nil {
		t.Fatal(err)
	}
	after := srv.careerStatCards(ctx, uid)

	if after.competitions != before.competitions || after.wins != before.wins {
		t.Fatalf("业务行被删后生涯计数回退：参赛 %d→%d、获胜 %d→%d（生涯卡必须单调不减）",
			before.competitions, after.competitions, before.wins, after.wins)
	}
	if before.competitions != 1 || before.wins != 1 {
		t.Fatalf("计数基线应为 1/1，实得 %d/%d", before.competitions, before.wins)
	}
}

func createCareerTestCompetition(t *testing.T, env *dlineTestEnv, name string) string {
	t.Helper()
	v := env.invoke(t, 6, 4, proto.Args524(
		proto.StrVal(name), proto.StrVal("level_a"), proto.U32(4), proto.U32(2),
	))
	return *v.Fields[0].Str
}

// TestCareerJoinCounterCountsEachCompetitionOnce 锁定参赛卡的“不同场次”口径：
// 重复报名同一场、退出后重新报名同一场都不重复累计；报名第二场才 +1。
func TestCareerJoinCounterCountsEachCompetitionOnce(t *testing.T) {
	env := newDLineTestEnv(t, 1)
	registerCompetitionHandlers(env.srv.dispatch)
	ctx := context.Background()

	firstComp := createCareerTestCompetition(t, env, "First Cup")
	env.sess.Userid = 2
	env.invoke(t, 6, 7, proto.Args524(proto.StrVal(firstComp)))
	env.invoke(t, 6, 7, proto.Args524(proto.StrVal(firstComp)))
	if got := env.srv.playerCounter(ctx, 2, careerCounterCompetitions); got != 1 {
		t.Fatalf("重复报名同一场后参赛计数应为 1，实得 %d", got)
	}

	env.invoke(t, 6, 8, proto.Args524(proto.StrVal(firstComp)))
	env.invoke(t, 6, 7, proto.Args524(proto.StrVal(firstComp)))
	if got := env.srv.playerCounter(ctx, 2, careerCounterCompetitions); got != 1 {
		t.Fatalf("退出后重报同一场不得重复累计，实得 %d", got)
	}

	env.sess.Userid = 1
	secondComp := createCareerTestCompetition(t, env, "Second Cup")
	env.sess.Userid = 2
	env.invoke(t, 6, 7, proto.Args524(proto.StrVal(secondComp)))
	if got := env.srv.playerCounter(ctx, 2, careerCounterCompetitions); got != 2 {
		t.Fatalf("报名第二场后参赛计数应为 2，实得 %d", got)
	}
}

func setupFinishedCareerTestCompetition(t *testing.T, env *dlineTestEnv) (string, int64) {
	t.Helper()
	ctx := context.Background()
	registerCompetitionHandlers(env.srv.dispatch)
	compID := createCareerTestCompetition(t, env, "Atomic Cup")
	env.sess.Userid = 2
	env.invoke(t, 6, 7, proto.Args524(proto.StrVal(compID)))
	env.sess.Userid = 1
	env.invoke(t, 6, 12, proto.Args524(proto.StrVal(compID)))
	if err := env.db.CatchLogInsert(ctx, 1, "level_a", 1, "c.roach", "蟑螂", 500,
		0.2, "keep", "worm", 1, 5, 10, "level_a"); err != nil {
		t.Fatal(err)
	}
	if err := env.db.CatchLogInsert(ctx, 2, "level_a", 2, "perch", "鲈鱼", 900,
		0.3, "keep", "worm", 2, 8, 20, "level_a"); err != nil {
		t.Fatal(err)
	}
	if _, err := env.db.FinishCompetition(ctx, compID); err != nil {
		t.Fatal(err)
	}
	// FinishCompetition 的 finished_ts 按整秒截断；测试里的钓获时间带亚秒精度，
	// 若同一秒结束会被窗口过滤掉。把结束时刻推后几秒，只用于稳定构造排名。
	if _, err := env.db.SQL.Exec(`UPDATE competition SET finished_ts=? WHERE id=?`,
		float64(time.Now().Add(5*time.Second).Unix()), compID); err != nil {
		t.Fatal(err)
	}
	return compID, 2
}

// TestCompetitionResultsAtomicRetryAndOnce 锁定结算事务：结果写失败时标记与
// 冠军计数必须一起回滚；故障恢复后重试应补齐结果，并且后续读取不再重复计数。
func TestCompetitionResultsAtomicRetryAndOnce(t *testing.T) {
	env := newDLineTestEnv(t, 1)
	compID, winner := setupFinishedCareerTestCompetition(t, env)
	ctx := context.Background()
	if _, err := env.db.SQL.Exec(`
		CREATE TRIGGER review_fail_competition_result
		BEFORE INSERT ON competition_result
		BEGIN
			SELECT RAISE(ABORT, 'forced result save failure');
		END`); err != nil {
		t.Fatal(err)
	}

	// 原子结算和降级保存都应失败；标记必须回滚。
	env.invoke(t, 6, 3, nil)
	var rows, markers int
	if err := env.db.SQL.QueryRow(`SELECT COUNT(*) FROM competition_result WHERE comp_id=?`, compID).Scan(&rows); err != nil {
		t.Fatal(err)
	}
	if err := env.db.SQL.QueryRow(`SELECT COUNT(*) FROM kv WHERE k=?`,
		careerCounterResultsDonePrefix+compID).Scan(&markers); err != nil {
		t.Fatal(err)
	}
	if rows != 0 || markers != 0 {
		t.Fatalf("失败事务不得留下结果或标记，实得 rows=%d markers=%d", rows, markers)
	}

	if _, err := env.db.SQL.Exec(`DROP TRIGGER review_fail_competition_result`); err != nil {
		t.Fatal(err)
	}
	env.invoke(t, 6, 3, nil)
	env.invoke(t, 6, 3, nil)
	if err := env.db.SQL.QueryRow(`SELECT COUNT(*) FROM competition_result WHERE comp_id=?`, compID).Scan(&rows); err != nil {
		t.Fatal(err)
	}
	if rows != 2 {
		t.Fatalf("故障恢复后应补齐 2 条成绩，实得 %d", rows)
	}
	var resultWinner int64
	if err := env.db.SQL.QueryRow(`SELECT uid FROM competition_result WHERE comp_id=? AND rank=1`, compID).Scan(&resultWinner); err != nil {
		t.Fatal(err)
	}
	if resultWinner != winner {
		t.Fatalf("第一名应为 %d，实得 %d", winner, resultWinner)
	}
	if got := env.srv.playerCounter(ctx, winner, careerCounterWins); got != 1 {
		t.Fatalf("重复读取 6/3 后冠军计数应为 1，实得 %d", got)
	}
}

// TestCompetitionResultsSaveWithoutMarkerTable 锁定降级路径：标志表不可用时
// 仍必须保存比赛结果，只跳过冠军生涯计数。
func TestCompetitionResultsSaveWithoutMarkerTable(t *testing.T) {
	env := newDLineTestEnv(t, 1)
	compID, _ := setupFinishedCareerTestCompetition(t, env)
	ctx := context.Background()
	if _, err := env.db.SQL.Exec(`DROP TABLE kv`); err != nil {
		t.Fatal(err)
	}
	env.invoke(t, 6, 3, nil)
	var rows int
	if err := env.db.SQL.QueryRow(`SELECT COUNT(*) FROM competition_result WHERE comp_id=?`, compID).Scan(&rows); err != nil {
		t.Fatal(err)
	}
	if rows != 2 {
		t.Fatalf("标记表缺失时仍应保存 2 条成绩，实得 %d", rows)
	}
	if got := env.srv.playerCounter(ctx, 2, careerCounterWins); got != 0 {
		t.Fatalf("标记表缺失时冠军计数应降级为 0，实得 %d", got)
	}
}

// TestProfile307CareerCardsSurviveMissingTables 锁定失败路径：计数表不可用时
// 四张卡按 0 下发，307 仍正常返回，不影响其它字段。
func TestProfile307CareerCardsSurviveMissingTables(t *testing.T) {
	t.Parallel()
	srv, db := newEconomyTxTestServer(t)
	ctx := context.Background()
	const uid = int64(1000001)
	for _, tbl := range []string{"player_counters", "competition_member", "competition_result"} {
		if _, err := db.SQL.Exec(`DROP TABLE ` + tbl); err != nil {
			t.Fatal(err)
		}
	}
	profile, err := srv.BuildProfile307(ctx, uid)
	if err != nil {
		t.Fatalf("计数表缺失不应拖垮档案: %v", err)
	}
	f13 := profile.Field(13)
	stats := f13.Tree()
	if stats == nil || stats.Class != "kkmhfbeldpg" {
		t.Fatalf("307.f13 应为 kkmhfbeldpg，实得 %+v", stats)
	}
	for _, idx := range []int{2, 3, 6, 7} {
		f := stats.Field(idx)
		if got := f.U32(); got != 0 {
			t.Fatalf("失败路径 322.f%d=%d，期望 0", idx, got)
		}
	}
}
