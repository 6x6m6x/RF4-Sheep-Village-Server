package gameserver

import "testing"

// 206「直奔主题：抛掷诱饵笼」文案是抛掷动作，抛竿即判，不等上鱼。
// 旧版绑 evFishLanded + rigIs(18)：抛了诱饵笼没钓到鱼就永远不亮。
// 修法：evCast 装配时带 RigType，规则改绑 evCast + rigIs(18)。
func TestAchievement206FiresOnCast(t *testing.T) {
	const uid = int64(1000077)
	env := newDLineTestEnv(t, uid)
	registerAchievementHandlers(env.srv.dispatch)

	// 抛竿带诱饵笼钓组（rigType 18 = rig_BottomFeedRocket），无上鱼事件。
	env.srv.evaluateAchievements(env.ctx(14, 2, nil), achievementEvent{
		Kind: evCast, DistanceM: 20, RigType: 18,
	})
	got := achievementsByID(t, env.invoke(t, 3, 3, nil))
	if !got[206].unlocked || !got[206].claimed {
		t.Errorf("抛诱饵笼应点亮 206，未点亮: %+v", got[206])
	}
}

// 211「追踪者：用测竿探查水底」同样是动作类，抛竿即判，不等上鱼。
func TestAchievement211FiresOnCast(t *testing.T) {
	const uid = int64(1000079)
	env := newDLineTestEnv(t, uid)
	registerAchievementHandlers(env.srv.dispatch)

	env.srv.evaluateAchievements(env.ctx(14, 2, nil), achievementEvent{
		Kind: evCast, DistanceM: 15, RigType: 23, // rig_BottomMarker 测竿
	})
	got := achievementsByID(t, env.invoke(t, 3, 3, nil))
	if !got[211].unlocked || !got[211].claimed {
		t.Errorf("抛测竿探底应点亮 211，未点亮: %+v", got[211])
	}
	if got[206].unlocked {
		t.Error("抛测竿不应误点亮 206（诱饵笼）")
	}
}

// 抛其它钓组不应误点亮 206。
func TestAchievement206NotOnOtherRig(t *testing.T) {
	const uid = int64(1000078)
	env := newDLineTestEnv(t, uid)
	registerAchievementHandlers(env.srv.dispatch)

	env.srv.evaluateAchievements(env.ctx(14, 2, nil), achievementEvent{
		Kind: evCast, DistanceM: 60, RigType: 12, // 简易水底，不是诱饵笼
	})
	got := achievementsByID(t, env.invoke(t, 3, 3, nil))
	if got[206].unlocked {
		t.Error("抛非诱饵笼钓组不应点亮 206")
	}
}
