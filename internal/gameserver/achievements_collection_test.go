package gameserver

import (
	"context"
	"testing"
)

// 集合型成就（409/411-416/901-903）此前没有判定逻辑，永远不会亮。
// 这里验证：规则按事件装配的累计集合/连续次数判定，且各族只点亮自己。

func TestAchievementCookingCollectionRules(t *testing.T) {
	const uid = int64(1000042)
	env := newDLineTestEnv(t, uid)
	registerAchievementHandlers(env.srv.dispatch)
	c := context.Background()

	// 411-416 全集：把每族配方都标记做过，再发一次制作事件即可逐条点亮。
	families := map[string]map[string]bool{
		"411": achSoupRecipes,
		"412": achCaviarRecipes,
		"413": achDriedFishRecipes,
		"414": achSmokedRecipes,
		"415": achFriedRecipes,
		"416": achMeatFishRecipes,
	}
	cooked := map[string]bool{}
	for _, fam := range families {
		for id := range fam {
			cooked[id] = true
		}
	}
	env.srv.evaluateAchievements(env.ctx(9, 1, nil), achievementEvent{
		Kind: evCraftOK, RecipeID: "craft_cook_blini", CookedRecipes: cooked,
		CookSameStreak: 1,
	})
	got := achievementsByID(t, env.invoke(t, 3, 3, nil))
	for _, id := range []int64{411, 412, 413, 414, 415, 416} {
		if !got[id].unlocked || !got[id].claimed {
			t.Errorf("烹饪全集成就 %d 未点亮: %+v", id, got[id])
		}
	}
	// 409 连续次数只有 1，不应点亮；缺配方的全集也不应点亮。
	if got[409].unlocked {
		t.Error("连续次数 1 不应点亮 409")
	}

	// 缺一道菜的族不点亮：只做 7/8 油炸配方，且不做鱼子酱。
	partial := map[string]bool{}
	for id := range achFriedRecipes {
		partial[id] = true
	}
	delete(partial, "craft_cook_fried_zefir")
	env2 := newDLineTestEnv(t, 1000043)
	registerAchievementHandlers(env2.srv.dispatch)
	env2.srv.evaluateAchievements(env2.ctx(9, 1, nil), achievementEvent{
		Kind: evCraftOK, RecipeID: "craft_cook_fried_zefir", CookedRecipes: partial,
	})
	got2 := achievementsByID(t, env2.invoke(t, 3, 3, nil))
	if got2[415].unlocked {
		t.Error("油炸食品缺一道不应点亮 415")
	}
	if got2[412].unlocked {
		t.Error("只做油炸食品不应点亮鱼子酱 412")
	}
	_ = c
}

func TestAchievementCookSameStreakRule(t *testing.T) {
	const uid = int64(1000044)
	env := newDLineTestEnv(t, uid)
	registerAchievementHandlers(env.srv.dispatch)

	env.srv.evaluateAchievements(env.ctx(9, 1, nil), achievementEvent{
		Kind: evCraftOK, RecipeID: "craft_cook_blini", CookSameStreak: 4,
	})
	got := achievementsByID(t, env.invoke(t, 3, 3, nil))
	if got[409].unlocked {
		t.Error("连续 4 次不应点亮 409")
	}
	env.srv.evaluateAchievements(env.ctx(9, 1, nil), achievementEvent{
		Kind: evCraftOK, RecipeID: "craft_cook_blini", CookSameStreak: 5,
	})
	got = achievementsByID(t, env.invoke(t, 3, 3, nil))
	if !got[409].unlocked || !got[409].claimed {
		t.Errorf("连续 5 次应点亮 409: %+v", got[409])
	}
}

func TestAchievementRigCollectionRules(t *testing.T) {
	const uid = int64(1000045)
	env := newDLineTestEnv(t, uid)
	registerAchievementHandlers(env.srv.dispatch)

	// 只放浮子族全集：901 亮，902/903 不亮。
	used := map[int64]bool{}
	for rt := range achFloatRigs {
		used[rt] = true
	}
	env.srv.evaluateAchievements(env.ctx(14, 4, nil), achievementEvent{
		Kind: evFishLanded, WeightG: 300, RigType: 1, UsedRigs: used,
	})
	got := achievementsByID(t, env.invoke(t, 3, 3, nil))
	if !got[901].unlocked || !got[901].claimed {
		t.Errorf("浮子族全集应点亮 901: %+v", got[901])
	}
	if got[902].unlocked || got[903].unlocked {
		t.Error("缺纺车/沉底族不应点亮 902/903")
	}

	// 补齐纺车+沉底：902/903 亮。
	for rt := range achSpinRigs {
		used[rt] = true
	}
	for rt := range achBottomRigs {
		used[rt] = true
	}
	env.srv.evaluateAchievements(env.ctx(14, 4, nil), achievementEvent{
		Kind: evFishLanded, WeightG: 300, RigType: 12, UsedRigs: used,
	})
	got = achievementsByID(t, env.invoke(t, 3, 3, nil))
	for _, id := range []int64{902, 903} {
		if !got[id].unlocked || !got[id].claimed {
			t.Errorf("补齐钓组族应点亮 %d: %+v", id, got[id])
		}
	}
}

// 持久化读写：记录配方/钓组后能读回集合，换菜会清掉上一条连续计数。
func TestAchievementCollectionPersistence(t *testing.T) {
	const uid = int64(1000046)
	env := newDLineTestEnv(t, uid)
	ctx := context.Background()

	env.srv.recordRigUsed(ctx, uid, 5)
	env.srv.recordRigUsed(ctx, uid, 5)
	env.srv.recordRigUsed(ctx, uid, 0) // 未知钓组不记
	if used := env.srv.usedRigTypes(ctx, uid); !used[5] || len(used) != 1 {
		t.Fatalf("已用钓组集合 = %v, want {5}", used)
	}

	if n := env.srv.recordCookMade(ctx, uid, "craft_cook_blini"); n != 1 {
		t.Fatalf("first cook streak = %d, want 1", n)
	}
	if n := env.srv.recordCookMade(ctx, uid, "craft_cook_blini"); n != 2 {
		t.Fatalf("second cook streak = %d, want 2", n)
	}
	if n := env.srv.recordCookMade(ctx, uid, "craft_cook_uha_red"); n != 1 {
		t.Fatalf("after switch streak = %d, want 1", n)
	}
	if got := env.srv.cookStreakFor(ctx, uid, "craft_cook_blini"); got != 0 {
		t.Errorf("换菜后旧配方连续次数应清零, got %d", got)
	}
	if got := env.srv.cookStreakFor(ctx, uid, "craft_cook_uha_red"); got != 1 {
		t.Errorf("新配方连续次数应=1, got %d", got)
	}
	cooked := env.srv.cookedRecipes(ctx, uid)
	if !cooked["craft_cook_blini"] || !cooked["craft_cook_uha_red"] {
		t.Fatalf("已做配方集合 = %v", cooked)
	}
	if n := env.srv.recordCookMade(ctx, uid, "craft_feed_karas"); n != 0 {
		t.Fatalf("非烹饪配方不应累计连续次数, got %d", n)
	}
	if got := env.srv.cookStreakFor(ctx, uid, "craft_feed_karas"); got != 0 {
		t.Errorf("非烹饪配方不应写入连续键, got %d", got)
	}
}

// 连续做五次同一种窝料不是「连续五次煮同一道菜」，409 不应被非烹饪制作点亮；
// 同时走真实 9/1 路径验证供养人等级仍会按本次用料正常判定。
func TestAchievement409IgnoresNonCookingCrafts(t *testing.T) {
	db := openRecipeTestDB(t)
	s := newSkillsCraftServer(t, db)
	const uid = int64(1000081)
	if _, err := db.EnsureProfile(t.Context(), uid); err != nil {
		t.Fatal(err)
	}
	mix := economyTestItem(t, s, uid, "mix_groundcrackers", "backpack", 5)
	millet := economyTestItem(t, s, uid, "feedadds_milletporridge", "backpack", 5)
	oil := economyTestItem(t, s, uid, "aroma_sunoil", "backpack", 5)
	slots := []craftSlot{
		{ItemID: "craft_feed_mix_suhari", GUID: mix.GUID},
		{ItemID: "craft_feed_add_var_psheno", GUID: millet.GUID},
		{ItemID: "craft_feed_aroma_sunoil", GUID: oil.GUID},
	}
	for i := 0; i < 5; i++ {
		if !craftOKSlots(t, s, uid, "craft_feed_karas", slots, 1) {
			t.Fatalf("第 %d 次窝料制作失败", i+1)
		}
	}
	states, err := db.PlayerAchievementStates(t.Context(), uid)
	if err != nil {
		t.Fatal(err)
	}
	if states[409].Unlocked {
		t.Fatalf("连续五次制作窝料不应点亮 409: %+v", states[409])
	}
	if !states[300].Unlocked {
		t.Errorf("真实窝料制作使用第1级成分后应点亮 300: %+v", states[300])
	}
}
