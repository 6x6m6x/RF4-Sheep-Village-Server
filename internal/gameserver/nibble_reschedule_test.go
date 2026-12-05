package gameserver

import (
	"testing"

	"rf4server/internal/logging"
	"rf4server/internal/proto"
)

// 完整线上链：14/14 发鱼 → 14/11 嘬饵否决 → 14/12 f0=2 鱼离场后继续排下一尾。
func TestNibbleThenFishLeftReschedulesBite(t *testing.T) {
	hookRejectDisabled = false // 用户补丁：本测试验证嘬饵否决本身，临时打开
	defer func() { hookRejectDisabled = true }()
	srv, _ := newDetachTestServer(t)
	setWeatherTestTunable(t, srv, tunableHookNibbleEnabled, "1")
	setWeatherTestTunable(t, srv, "bait_first_roll_enabled", "1")
	sess := newProbeSess(srv)
	srv.sessions[sess.ID] = sess
	st := srv.stateFor(sess.Userid)
	fish := &RolledFish{FishGUID: newFishGUID(), Species: "bream", BiteQuality: "nibble"}
	st.mu.Lock()
	st.GearGuid = "rod-nibble"
	st.Loc = "lvl_004_05"
	st.Bait = "dough_garlic"
	st.CastActive = true
	st.InWater = true
	st.Pending = fish
	st.PushSent = true
	st.Hooked = false
	st.Resolved = false
	st.pushing = nil
	st.mu.Unlock()
	t.Cleanup(func() {
		st.mu.Lock()
		if st.biteTimer != nil {
			st.biteTimer.Stop()
		}
		st.mu.Unlock()
	})

	// 14/11 中鱼确认：开启嘬饵开关 + BiteQuality=nibble → finishNibbleHook。
	if _, ok := hFishingHooked(&Ctx{Sess: sess, Main: 14, Sub: 11, Log: logging.Discard()}); !ok {
		t.Fatal("14/11 未处理")
	}
	st.mu.Lock()
	after11Pushing := st.pushing != nil
	after11Timer := st.biteTimer != nil
	after11Pending := st.Pending != nil
	st.mu.Unlock()
	t.Logf("after 14/11: pushing=%v timer=%v pending=%v", after11Pushing, after11Timer, after11Pending)

	// 客户端 14/15 鱼离场回执 f0=2。
	obj := proto.Obj("lhicjpmglbo", 0, proto.Field{Op: "U32", Num: ptrU64(2)})
	tree := proto.Args524(obj)
	if _, ok := hFishingLeft(&Ctx{Sess: sess, Main: 14, Sub: 12, Tree: tree, DecodeOK: true, Log: logging.Discard()}); !ok {
		t.Fatal("14/12 未处理")
	}
	st.mu.Lock()
	defer st.mu.Unlock()
	if st.biteTimer == nil || st.BiteAt.IsZero() {
		t.Fatalf("嘬饵+鱼离场后没有重新安排咬钩: pushing=%v castActive=%v inWater=%v resolved=%v pushSent=%v",
			st.pushing != nil, st.CastActive, st.InWater, st.Resolved, st.PushSent)
	}
}
