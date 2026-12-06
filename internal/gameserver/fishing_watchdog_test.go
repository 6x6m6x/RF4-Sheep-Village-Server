package gameserver

import (
	"context"
	"testing"
	"time"

	"rf4server/internal/logging"
)

// stalledRod 把一根竿置成「真停摆」：已抛竿、未结算、钓组在水中、无 timer/在途鱼。
func stalledRod(st *FishState, gear string) {
	st.mu.Lock()
	defer st.mu.Unlock()
	st.GearGuid = gear
	st.CastActive = true
	st.Resolved = false
	st.InWater = true
	st.NeedBite = false
	st.biteTimer = nil
	st.pendingTimer = nil
	st.Pending = nil
	st.PushSent = false
	st.pushing = nil
}

// 咬钩链通用兜底：真停摆时必须补 arm，且要走正常排竿（generation 递增、按档位延迟），
// 不是 1 秒裸 timer。
func TestRecoverStalledBitesArmsTimer(t *testing.T) {
	srv, _ := newDetachTestServer(t)
	sess := newProbeSess(srv)
	srv.sessions[sess.ID] = sess
	st := srv.stateFor(sess.Userid)
	stalledRod(st, "rod-watchdog")

	st.mu.Lock()
	genBefore := st.castGeneration
	st.mu.Unlock()

	srv.recoverStalledBites(time.Now())

	st.mu.Lock()
	defer st.mu.Unlock()
	defer st.cancelBiteTimerLocked()
	if st.biteTimer == nil {
		t.Fatal("停摆巡检未补 arm 咬钩 timer")
	}
	if st.castGeneration == genBefore {
		t.Fatal("停摆巡检必须走正常排竿（castGeneration 应递增），不得装裸 timer")
	}
}

// 在途鱼或已有 timer 时巡检不得重复 arm，否则会覆盖已推送的鱼。
func TestRecoverStalledBitesSkipsInFlight(t *testing.T) {
	srv, _ := newDetachTestServer(t)
	sess := newProbeSess(srv)
	srv.sessions[sess.ID] = sess
	st := srv.stateFor(sess.Userid)
	stalledRod(st, "rod-watchdog-inflight")
	st.mu.Lock()
	st.Pending = &RolledFish{FishGUID: newFishGUID()}
	st.mu.Unlock()

	srv.recoverStalledBites(time.Now())

	st.mu.Lock()
	defer st.mu.Unlock()
	if st.biteTimer != nil {
		t.Fatal("有在途鱼时巡检不得补 arm")
	}
}

// 离线会话的 CastActive 会保留，巡检不得替它 arm；重连由 resumeFishingState 接管。
func TestWatchdogSkipsOfflineSession(t *testing.T) {
	srv, _ := newDetachTestServer(t)
	st := srv.stateFor(1000001)
	stalledRod(st, "rod-watchdog-offline")

	srv.recoverStalledBites(time.Now())

	st.mu.Lock()
	defer st.mu.Unlock()
	if st.biteTimer != nil {
		t.Fatal("离线会话不得被巡检 arm")
	}
}

// bite_watchdog_enabled=0 时巡检整体关闭，避免与作者主线口径冲突时可单独回滚。
func TestWatchdogDisabledByTunable(t *testing.T) {
	srv, _ := newDetachTestServer(t)
	setWeatherTestTunable(t, srv, tunableBiteWatchdogEnabled, "0")
	sess := newProbeSess(srv)
	srv.sessions[sess.ID] = sess
	st := srv.stateFor(sess.Userid)
	stalledRod(st, "rod-watchdog-off")

	srv.recoverStalledBites(time.Now())

	st.mu.Lock()
	defer st.mu.Unlock()
	if st.biteTimer != nil {
		t.Fatal("bite_watchdog_enabled=0 时巡检不得 arm")
	}
}

// 等入水位（InWater=false + NeedBite=true）是合法等待态，不是停摆：
// 巡检不得补 arm，否则 timer 每 2 秒空转、BiteAt 反复前移并刷出告警。
func TestWatchdogSkipsWaitingForWater(t *testing.T) {
	srv, _ := newDetachTestServer(t)
	sess := newProbeSess(srv)
	srv.sessions[sess.ID] = sess
	st := srv.stateFor(sess.Userid)
	st.mu.Lock()
	st.GearGuid = "rod-waiting-water"
	st.CastActive = true
	st.Resolved = false
	st.InWater = false
	st.NeedBite = true
	st.biteTimer = nil
	st.Pending = nil
	st.PushSent = false
	st.pushing = nil
	st.mu.Unlock()

	srv.recoverStalledBites(time.Now())

	st.mu.Lock()
	defer st.mu.Unlock()
	if st.biteTimer != nil {
		t.Fatal("等入水的合法等待态不得被巡检补 arm")
	}
}

// 渔线轮已损坏时兜底必须让出：timer 到点也推不出鱼，补 arm 只会留下
// 无法恢复的悬空 Pending。
func TestWatchdogSkipsBrokenReel(t *testing.T) {
	t.Parallel()
	srv, db := newStaticRigTestServer(t)
	ctx := context.Background()
	const uid = int64(1000001)

	rod, err := srv.CreateItem(ctx, uid, "feeder_10125_FD360", "backpack", 1)
	if err != nil {
		t.Fatalf("造竿失败: %v", err)
	}
	reel, err := srv.CreateItem(ctx, uid, "bclp_5004", "backpack", 1)
	if err != nil {
		t.Fatalf("造轮失败: %v", err)
	}
	mountReelOnRod(t, srv, rod.GUID, reel.GUID)
	if err := db.SetItemDurability(ctx, reel.GUID, 0); err != nil {
		t.Fatalf("写耐久失败: %v", err)
	}

	sess := newProbeSess(srv)
	sess.Userid = uid
	srv.sessions[sess.ID] = sess
	st := srv.stateFor(uid)
	stalledRod(st, rod.GUID)

	srv.recoverStalledBites(time.Now())

	st.mu.Lock()
	defer st.mu.Unlock()
	if st.biteTimer != nil {
		t.Fatal("损坏渔轮的竿不得被巡检 arm")
	}
}

// 补排被守卫拒绝后自愈也走正常排竿，且同样受轮损守卫约束。
func TestRescueRejectedBiteScheduleArms(t *testing.T) {
	srv, _ := newDetachTestServer(t)
	sess := newProbeSess(srv)
	srv.sessions[sess.ID] = sess
	st := srv.stateFor(sess.Userid)
	stalledRod(st, "rod-rescue")

	st.mu.Lock()
	genBefore := st.castGeneration
	st.mu.Unlock()

	if !srv.rescueRejectedBiteSchedule(sess, st) {
		t.Fatal("状态干净时自愈排竿不应被拒")
	}
	st.mu.Lock()
	defer st.mu.Unlock()
	defer st.cancelBiteTimerLocked()
	if st.biteTimer == nil {
		t.Fatal("自愈未安装咬钩 timer")
	}
	if st.castGeneration == genBefore {
		t.Fatal("自愈必须走正常排竿（castGeneration 应递增），不得装裸 timer")
	}
}

// 自愈不得给「还没入水」的竿排咬钩。
func TestRescueSkipsWaitingForWater(t *testing.T) {
	srv, _ := newDetachTestServer(t)
	sess := newProbeSess(srv)
	srv.sessions[sess.ID] = sess
	st := srv.stateFor(sess.Userid)
	st.mu.Lock()
	st.GearGuid = "rod-rescue-water"
	st.CastActive = true
	st.InWater = false
	st.NeedBite = true
	st.Pending = nil
	st.mu.Unlock()

	if srv.rescueRejectedBiteSchedule(sess, st) {
		t.Fatal("等入水时自愈不得排咬钩")
	}
	st.mu.Lock()
	defer st.mu.Unlock()
	if st.biteTimer != nil {
		t.Fatal("等入水时自愈不得留下 timer")
	}
}

// 自愈遇到轮损必须让出（不 arm），否则留下推不出去的悬空 Pending。
func TestRescueSkipsBrokenReel(t *testing.T) {
	t.Parallel()
	srv, db := newStaticRigTestServer(t)
	ctx := context.Background()
	const uid = int64(1000001)

	rod, err := srv.CreateItem(ctx, uid, "feeder_10125_FD360", "backpack", 1)
	if err != nil {
		t.Fatalf("造竿失败: %v", err)
	}
	reel, err := srv.CreateItem(ctx, uid, "bclp_5004", "backpack", 1)
	if err != nil {
		t.Fatalf("造轮失败: %v", err)
	}
	mountReelOnRod(t, srv, rod.GUID, reel.GUID)
	if err := db.SetItemDurability(ctx, reel.GUID, 0); err != nil {
		t.Fatalf("写耐久失败: %v", err)
	}

	sess := newProbeSess(srv)
	sess.Userid = uid
	srv.sessions[sess.ID] = sess
	st := srv.stateFor(uid)
	stalledRod(st, rod.GUID)

	if srv.rescueRejectedBiteSchedule(sess, st) {
		t.Fatal("损坏渔轮时自愈不得 arm")
	}
	st.mu.Lock()
	defer st.mu.Unlock()
	if st.biteTimer != nil {
		t.Fatal("损坏渔轮时自愈不得留下 timer")
	}
}

// 14/4 收竿结算走 cancelBiteTimerLocked，递增 biteTicket 让在途回调失效，
// 与全仓其它取消路径一致；裸 Stop 会让迟到回调撞上重抛的新状态。
func TestFishingEndCancelsBiteTicket(t *testing.T) {
	srv, _ := newDetachTestServer(t)
	sess := newProbeSess(srv)
	srv.sessions[sess.ID] = sess
	if err := srv.EnsurePlayer(context.Background(), sess.Userid); err != nil {
		t.Fatal(err)
	}
	st := srv.stateFor(sess.Userid)

	st.mu.Lock()
	st.GearGuid = "rod-end-cancel"
	st.CastActive = true
	st.InWater = true
	st.Resolved = false
	st.Pending = nil
	st.mu.Unlock()
	srv.armBiteTimerLocked(sess.Userid, st, time.Now().Add(time.Hour))
	st.mu.Lock()
	ticket := st.biteTicket
	if st.biteTimer == nil {
		st.mu.Unlock()
		t.Fatal("前置条件失败：timer 未安装")
	}
	st.mu.Unlock()

	if _, handled := srv.fishingEndSettle(&Ctx{Sess: sess, CallID: 1, Main: 14, Sub: 4,
		ExpectResponse: true, Log: logging.Discard()}); !handled {
		t.Fatal("14/4 结算未处理")
	}
	st.mu.Lock()
	defer st.mu.Unlock()
	if st.biteTimer != nil {
		t.Fatal("收竿后咬钩 timer 未清除")
	}
	if st.biteTicket == ticket {
		t.Fatal("收竿未递增 biteTicket，迟到回调仍可能命中")
	}
}

// Pending=nil + PushSent=true 是迟到 14/12 f0=6 会留下的非法组合。
// 巡检必须把它当停摆自愈（走正常排竿，顺手把 PushSent 清回 false），
// 否则这根竿会被判成「有在途鱼」永久静默。
func TestWatchdogHealsStalePushSent(t *testing.T) {
	srv, _ := newDetachTestServer(t)
	sess := newProbeSess(srv)
	srv.sessions[sess.ID] = sess
	st := srv.stateFor(sess.Userid)
	stalledRod(st, "rod-watchdog-stale-push")
	st.mu.Lock()
	st.PushSent = true // 非法残留：没有 Pending 却标着「已推送」
	st.mu.Unlock()

	srv.recoverStalledBites(time.Now())

	st.mu.Lock()
	defer st.mu.Unlock()
	defer st.cancelBiteTimerLocked()
	if st.biteTimer == nil {
		t.Fatal("Pending=nil 的 PushSent 残留被当成在途鱼，巡检没有自愈")
	}
	if st.PushSent {
		t.Fatal("正常排竿应把非法残留的 PushSent 清回 false")
	}
}

// 钩上已无饵（嘬饵把最后一份饵扣光）时自愈不得排咬钩：那只会排出一个
// 到点必然走空竿分支的 timer，并刷出「补排被拒」的噪声。
func TestRescueSkipsNoBait(t *testing.T) {
	srv, _ := newRigTestServer(t)
	rod := baitTestRod(t, srv) // 有竿、钩上无饵
	sess := newProbeSess(srv)
	sess.Userid = 1000001
	srv.sessions[sess.ID] = sess
	st := srv.stateFor(1000001)
	stalledRod(st, rod)

	if srv.canFishWithBait(t.Context(), 1000001, rod) {
		t.Fatal("前置条件失败：钩上应当没有饵")
	}
	if srv.rescueRejectedBiteSchedule(sess, st) {
		t.Fatal("钩上无饵时自愈不得 arm")
	}
	st.mu.Lock()
	defer st.mu.Unlock()
	if st.biteTimer != nil {
		t.Fatal("钩上无饵时自愈不得留下 timer")
	}
}
