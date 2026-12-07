package gameserver

import (
	"context"
	"testing"
	"time"

	"rf4server/internal/logging"
	"rf4server/internal/proto"
)

// TestProfileClockBaseCountsPlaytime 固定 307.f13.f0 的口径：
//
//	f0 = 在线小时 × 1440（不带日内分钟）
//
// 客户端把 f0/1440 **四舍五入**显示统计页「游戏中 N 天」。2026-12-06 实机：
// f0=724（0.503）显示 1 天，分支实测 f0≈700（0.486）显示 0 天——两点合起来
// 排除 floor 与 ceil。因此低位一旦叠加日内分钟，日内分钟 ≥720 的整整半程都会
// 被进位，卡片会在 N/N+1 之间每小时跳一次（本测试的 round 断言就是防这个）。
func TestProfileClockBaseCountsPlaytime(t *testing.T) {
	srv, db := newEconomyTxTestServer(t)
	ctx := context.Background()
	const uid = int64(3601)
	if _, err := db.EnsureProfile(ctx, uid); err != nil {
		t.Fatal(err)
	}
	// 2 小时在线 = 2 游戏日。
	if err := db.AddPlaySecondsKV(ctx, uid, 2*3600); err != nil {
		t.Fatal(err)
	}
	got := srv.profileClockBase(ctx, uid)
	if days := got / 1440; days != 2 {
		t.Fatalf("在线 2 小时应显示 2 天: f0=%d days=%d", got, days)
	}
	// 低位必须恒为 0：客户端四舍五入，任何 ≥720 的日内分钟都会多显示一天。
	if phase := got % 1440; phase != 0 {
		t.Fatalf("f0 不能携带日内分钟（客户端四舍五入会多算一天）: phase=%d", phase)
	}

	// 新号没有记录 → 0 天。
	const freshUID = int64(3602)
	if _, err := db.EnsureProfile(ctx, freshUID); err != nil {
		t.Fatal(err)
	}
	if days := srv.profileClockBase(ctx, freshUID) / 1440; days != 0 {
		t.Fatalf("新号应显示 0 天，实得 %d", days)
	}

	// 回归：1 小时 59 分 59 秒仍是 1 天；跨过第 2 个整点才变 2 天。
	const almostUID = int64(3605)
	if _, err := db.EnsureProfile(ctx, almostUID); err != nil {
		t.Fatal(err)
	}
	if err := db.AddPlaySecondsKV(ctx, almostUID, 2*3600-1); err != nil {
		t.Fatal(err)
	}
	if days := srv.profileClockBase(ctx, almostUID) / 1440; days != 1 {
		t.Fatalf("1 小时 59 分 59 秒应显示 1 天，实得 %d", days)
	}
}

// TestProfileHandlerShowsPlaytimeDays 在 3/1 handler 边界固定用户可见行为：
// 打开玩家信息拿到的 307.f13.f0 / 1440 等于累计在线小时，而不是世界日历天数。
// 这条路径是旧实现里最容易「打开面板就跳回 99xxx」的地方（当时 3/1 传世界钟）。
func TestProfileHandlerShowsPlaytimeDays(t *testing.T) {
	env := newDLineTestEnv(t, 3604)
	ctx := t.Context()
	if _, err := env.db.EnsureProfile(ctx, env.sess.Userid); err != nil {
		t.Fatal(err)
	}
	if err := env.db.AddPlaySecondsKV(ctx, env.sess.Userid, 3*3600); err != nil {
		t.Fatal(err)
	}
	v := env.invoke(t, 3, 1, nil)
	if v.Kind != proto.KindObj || v.Class != "ghfbofgdflm" {
		t.Fatalf("3/1 应回 307 ghfbofgdflm，实得 %v %v", v.Kind, v.Class)
	}
	f13 := v.Fields[13].Val
	if f13 == nil || f13.Kind != proto.KindObj {
		t.Fatalf("307.f13 应为 322 子块: %v", f13)
	}
	if days := int64(u64Of(f13.Fields[0].Num)) / 1440; days != 3 {
		t.Fatalf("在线 3 小时应显示 3 天，实得 %d", days)
	}
}

// TestFlushPlaytimeAccumulates 固定在线时长累计：按「上次落库到现在」的
// 真实秒差累加，重复调用不会重复计数。
func TestFlushPlaytimeAccumulates(t *testing.T) {
	srv, db := newEconomyTxTestServer(t)
	const uid = int64(3603)
	if _, err := db.EnsureProfile(t.Context(), uid); err != nil {
		t.Fatal(err)
	}
	base := time.Now()
	sess := &Session{ID: 1, Userid: uid, Srv: srv, log: logging.Discard(), startedAt: base}

	sess.flushPlaytime(base.Add(90 * time.Second))
	if got := db.PlaySeconds(t.Context(), uid); got != 90 {
		t.Fatalf("首次落库应为 90 秒，实得 %d", got)
	}
	// 同一时刻重复调用：没有新的秒差，不应再加。
	sess.flushPlaytime(base.Add(90 * time.Second))
	if got := db.PlaySeconds(t.Context(), uid); got != 90 {
		t.Fatalf("重复调用不应累加，实得 %d", got)
	}
	sess.flushPlaytime(base.Add(120 * time.Second))
	if got := db.PlaySeconds(t.Context(), uid); got != 120 {
		t.Fatalf("再在线 30 秒后应为 120 秒，实得 %d", got)
	}
	// 不足 1 秒的抖动不写库（避免高频小增量）。
	sess.flushPlaytime(base.Add(120*time.Second + 300*time.Millisecond))
	if got := db.PlaySeconds(t.Context(), uid); got != 120 {
		t.Fatalf("不足 1 秒不应落库，实得 %d", got)
	}
}

// TestFlushPlaytimeRetriesAfterWriteFailure 固定失败重试语义：数据库瞬时失败
// 不能推进“已落库水位”，否则这段在线时长会永久丢失。
func TestFlushPlaytimeRetriesAfterWriteFailure(t *testing.T) {
	srv, db := newEconomyTxTestServer(t)
	const uid = int64(3606)
	if _, err := db.EnsureProfile(t.Context(), uid); err != nil {
		t.Fatal(err)
	}
	if _, err := db.SQL.Exec(`
		CREATE TRIGGER fail_playtime BEFORE INSERT ON kv
		WHEN NEW.k = 'play_seconds:3606'
		BEGIN SELECT RAISE(ABORT, 'playtime failed'); END`); err != nil {
		t.Fatal(err)
	}

	base := time.Now()
	sess := &Session{ID: 1, Userid: uid, Srv: srv, log: logging.Discard(), startedAt: base}
	sess.flushPlaytime(base.Add(90 * time.Second))
	if got := db.PlaySeconds(t.Context(), uid); got != 0 {
		t.Fatalf("失败写入不应落库，实得 %d 秒", got)
	}

	if _, err := db.SQL.Exec(`DROP TRIGGER fail_playtime`); err != nil {
		t.Fatal(err)
	}
	sess.flushPlaytime(base.Add(91 * time.Second))
	if got := db.PlaySeconds(t.Context(), uid); got != 91 {
		t.Fatalf("恢复后应补写全部 91 秒，实得 %d", got)
	}
}
