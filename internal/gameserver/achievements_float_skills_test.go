package gameserver

import (
	"strings"
	"testing"

	"rf4server/internal/logging"
	"rf4server/internal/store"
)

// 106/108 浮钓技能解锁型能力：按熟练度阈值 + 玩法口径判定。

func TestFloatBobberIsGlow(t *testing.T) {
	glow := &store.ItemDef{AttrsJSON: `{"fopbhlmkcpe":1,"neolnaefemk":true}`}
	plain := &store.ItemDef{AttrsJSON: `{"fopbhlmkcpe":1,"neolnaefemk":false}`}
	missing := &store.ItemDef{AttrsJSON: `{"fopbhlmkcpe":3}`}
	if !floatBobberIsGlow(glow) {
		t.Error("neolnaefemk=true 应判为发光浮标")
	}
	if floatBobberIsGlow(plain) {
		t.Error("neolnaefemk=false 不应判为发光浮标")
	}
	if floatBobberIsGlow(missing) {
		t.Error("无标记不应判为发光浮标")
	}
}

func TestIsSandwichBaits(t *testing.T) {
	cases := []struct {
		baits []string
		want  bool
	}{
		{[]string{"worm_01", "muckworm"}, true}, // 两种普通虫饵 = 三明治
		{[]string{"worm_01"}, false},
		{[]string{"worm_01", "worm_01"}, false}, // 同种不算两种
		{[]string{"", "worm_01"}, false},
		{nil, false},
	}
	for _, c := range cases {
		if got := isSandwichBaits(c.baits); got != c.want {
			t.Errorf("isSandwichBaits(%v) = %v, want %v", c.baits, got, c.want)
		}
	}
}

func TestAchievement106Sandwich(t *testing.T) {
	const uid = int64(1000052)
	env := newDLineTestEnv(t, uid)
	registerAchievementHandlers(env.srv.dispatch)

	// 熟练度 79 + 两种饵：不亮（三明治要求 80）。
	env.srv.evaluateAchievements(env.ctx(14, 4, nil), achievementEvent{
		Kind: evFishLanded, WeightG: 300, RigType: 1,
		FloatMastery: 79, SandwichBaits: true,
	})
	if got := achievementsByID(t, env.invoke(t, 3, 3, nil))[106].unlocked; got {
		t.Error("浮钓熟练度 79 不应点亮 106")
	}

	// 熟练度 80 + 两种饵：亮。
	env.srv.evaluateAchievements(env.ctx(14, 4, nil), achievementEvent{
		Kind: evFishLanded, WeightG: 300, RigType: 1,
		FloatMastery: 80, SandwichBaits: true,
	})
	if !achievementsByID(t, env.invoke(t, 3, 3, nil))[106].unlocked {
		t.Error("浮钓熟练度 80 + 三明治应点亮 106")
	}
}

// 真实 14/4 收竿会先扣掉本尾鱼使用的钩饵，再判成就。若在扣饵后读竿上组件，
// 双饵中的一份已经删除，106 会永远漏判。
func TestAchievement106SandwichRealReelIn(t *testing.T) {
	s, db := newRigTestServer(t)
	t.Cleanup(func() { stopFishingRecoveryTimers(s) })
	sess := newProbeSess(s)
	uid := sess.Userid
	if _, err := db.EnsureProfile(t.Context(), uid); err != nil {
		t.Fatal(err)
	}
	if _, err := db.SQL.Exec(`INSERT INTO skill(uid,skill_id,points) VALUES(?,?,80)
		ON CONFLICT(uid,skill_id) DO UPDATE SET points=excluded.points`, uid, 1); err != nil {
		t.Fatal(err)
	}
	rod, err := s.CreateItem(t.Context(), uid, "tele_10012_tl16", "backpack", 1)
	if err != nil {
		t.Fatal(err)
	}
	if !s.rigSetType(t.Context(), uid, rod.GUID, 1) {
		t.Fatal("手竿浮钓装配失败")
	}
	hook := mountHookForBaitTest(t, s, rod.GUID, 0)
	_, worm := baitTestMount(t, s, rod.GUID, "worm_01", 5, 350)
	_, muckworm := baitTestMount(t, s, rod.GUID, "muckworm", 5, 351)

	fish := &RolledFish{
		FishGUID: "10610610610610610610610610610610", Species: "crucian", Grade: 1,
		WeightG: 500, LengthM: .25, HookGUID: hook, BaitItem: "worm_01",
		BaitGUIDs: strings.Join([]string{worm, muckworm}, " "), BaitsKnown: true,
	}
	st := s.stateFor(uid)
	st.mu.Lock()
	st.GearGuid = rod.GUID
	st.RigType = 1
	st.CastActive, st.Hooked = true, true
	st.Pending = fish
	st.mu.Unlock()

	body, handled := s.fishingEndSettle(&Ctx{Sess: sess, CallID: 1, Main: 14, Sub: 4,
		ExpectResponse: true, Log: logging.Discard()})
	if !handled || len(body) == 0 {
		t.Fatalf("14/4 未处理: handled=%v bytes=%d", handled, len(body))
	}
	states, err := db.PlayerAchievementStates(t.Context(), uid)
	if err != nil {
		t.Fatal(err)
	}
	if !states[106].Unlocked || !states[106].Claimed {
		t.Errorf("双饵浮钓上鱼后应点亮 106，实际 %+v", states[106])
	}
}

func TestAchievement108GlowBobber(t *testing.T) {
	const uid = int64(1000053)
	env := newDLineTestEnv(t, uid)
	registerAchievementHandlers(env.srv.dispatch)

	// 熟练度 24 + 发光浮标：不亮（夜光要求 25）。
	env.srv.evaluateAchievements(env.ctx(14, 4, nil), achievementEvent{
		Kind: evFishLanded, WeightG: 300, RigType: 1,
		FloatMastery: 24, GlowBobber: true,
	})
	if got := achievementsByID(t, env.invoke(t, 3, 3, nil))[108].unlocked; got {
		t.Error("浮钓熟练度 24 不应点亮 108")
	}

	// 熟练度 25 + 发光浮标：亮。
	env.srv.evaluateAchievements(env.ctx(14, 4, nil), achievementEvent{
		Kind: evFishLanded, WeightG: 300, RigType: 1,
		FloatMastery: 25, GlowBobber: true,
	})
	if !achievementsByID(t, env.invoke(t, 3, 3, nil))[108].unlocked {
		t.Error("浮钓熟练度 25 + 发光浮标应点亮 108")
	}
}
