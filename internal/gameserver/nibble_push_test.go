package gameserver

import (
	"testing"

	"rf4server/internal/logging"
	"rf4server/internal/proto"
)

// 否决与离场两条路径都要清掉指向离场鱼的 pushing。
func TestNibbleClearsStalePushing(t *testing.T) {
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
	st.pushing = fish // 推送竞态遗留
	st.mu.Unlock()
	t.Cleanup(func() {
		st.mu.Lock()
		if st.biteTimer != nil {
			st.biteTimer.Stop()
		}
		st.mu.Unlock()
	})

	if _, ok := hFishingHooked(&Ctx{Sess: sess, Main: 14, Sub: 11, Log: logging.Discard()}); !ok {
		t.Fatal("14/11 未处理")
	}
	st.mu.Lock()
	defer st.mu.Unlock()
	if st.pushing != nil {
		t.Fatal("14/11 嘬饵否决后仍残留 pushing")
	}
	if st.biteTimer == nil {
		t.Fatal("14/11 嘬饵否决后没有重新安排咬钩")
	}
}

func TestFishLeftClearsStalePushing(t *testing.T) {
	hookRejectDisabled = false // 用户补丁：本测试验证嘬饵否决本身，临时打开
	defer func() { hookRejectDisabled = true }()
	srv, _ := newDetachTestServer(t)
	setWeatherTestTunable(t, srv, "bait_first_roll_enabled", "1")
	sess := newProbeSess(srv)
	srv.sessions[sess.ID] = sess
	st := srv.stateFor(sess.Userid)
	fish := &RolledFish{FishGUID: newFishGUID(), Species: "bream"}
	st.mu.Lock()
	st.GearGuid = "rod-left"
	st.Loc = "lvl_004_05"
	st.Bait = "dough_garlic"
	st.CastActive = true
	st.InWater = true
	st.Pending = fish
	st.PushSent = true
	st.Hooked = false
	st.Resolved = false
	st.pushing = fish // 推送竞态遗留
	st.mu.Unlock()
	t.Cleanup(func() {
		st.mu.Lock()
		if st.biteTimer != nil {
			st.biteTimer.Stop()
		}
		st.mu.Unlock()
	})

	obj := proto.Obj("lhicjpmglbo", 0, proto.Field{Op: "U32", Num: ptrU64(2)})
	tree := proto.Args524(obj)
	if _, ok := hFishingLeft(&Ctx{Sess: sess, Main: 14, Sub: 12, Tree: tree, DecodeOK: true, Log: logging.Discard()}); !ok {
		t.Fatal("14/12 未处理")
	}
	st.mu.Lock()
	defer st.mu.Unlock()
	if st.pushing != nil {
		t.Fatal("14/12 鱼离场后仍残留 pushing")
	}
	if st.biteTimer == nil {
		t.Fatal("14/12 鱼离场后没有重新安排咬钩")
	}
}
