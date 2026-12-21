package gameserver

import (
	"testing"
)

// 300-311 供养人 1~12 级：用第 N 级成分做诱饵。
// 等级来自静态库 eomaojpappj(skill%) 的 12 档，判定取本次制作真实用掉的原料。

func TestFeedTierMapping(t *testing.T) {
	// 12 档齐全、每档都有代表成分。
	seen := map[int64]bool{}
	for id, tier := range feedMaterialTier {
		if tier < 1 || tier > 12 {
			t.Errorf("%s 的等级 %d 越界", id, tier)
		}
		seen[tier] = true
	}
	for n := int64(1); n <= 12; n++ {
		if !seen[n] {
			t.Errorf("缺等级 %d 的成分", n)
		}
	}
	// 实机校验锚点：泥土(50%)=第5级、磨碎的饼干(0%)=第1级、亚麻籽混合物(90%)=第11级。
	if feedMaterialTier["feedadds_clay"] != 5 {
		t.Errorf("泥土应为第5级, got %d", feedMaterialTier["feedadds_clay"])
	}
	if feedMaterialTier["mix_groundcrackers"] != 1 {
		t.Errorf("磨碎的饼干应为第1级, got %d", feedMaterialTier["mix_groundcrackers"])
	}
	if feedMaterialTier["mix_flaxseed"] != 11 {
		t.Errorf("亚麻籽(混合物)应为第11级, got %d", feedMaterialTier["mix_flaxseed"])
	}
	// 三类同名不同物：亚麻籽的三种形态等级各不相同。
	if feedMaterialTier["mix_flaxseed"] != 11 || feedMaterialTier["feedadds_linseed"] != 7 || feedMaterialTier["aroma_linseedoil"] != 10 {
		t.Errorf("亚麻籽三形态等级应分别为 11/7/10, got %d/%d/%d",
			feedMaterialTier["mix_flaxseed"], feedMaterialTier["feedadds_linseed"], feedMaterialTier["aroma_linseedoil"])
	}
	// 第8级是打碎的煮饵(75%)，不是麦皮(80%=第9级)。
	if feedMaterialTier["crushed_boils"] != 8 {
		t.Errorf("打碎的煮饵应为第8级, got %d", feedMaterialTier["crushed_boils"])
	}
	if feedMaterialTier["mix_wheatbran"] != 9 {
		t.Errorf("麦皮应为第9级, got %d", feedMaterialTier["mix_wheatbran"])
	}
}

func TestFeedTiersOfMaterials(t *testing.T) {
	// 基础料 + 添加剂 + 诱引物都算（用户口径：都算，不局限第一个槽）。
	// mix_oatflakes(30%)=级3, feedadds_clay(50%)=级5, aroma_sunoil(0%)=级1。
	got := feedTiersOfMaterials([]string{"mix_oatflakes", "feedadds_clay", "aroma_sunoil"})
	if !got[3] || !got[5] || !got[1] || len(got) != 3 {
		t.Fatalf("用料等级 = %v, want {1,3,5}", got)
	}
	// 添加剂单独也算等级：泥土刚用过应命中第5级（成就304）。
	got2 := feedTiersOfMaterials([]string{"feedadds_clay"})
	if !got2[5] || len(got2) != 1 {
		t.Fatalf("泥土应为第5级, got %v", got2)
	}
	// 真正无关的原料（沸粒/非窝料）不产生等级。
	if n := len(feedTiersOfMaterials([]string{"boils_hvz_tf18", "unknown_item"})); n != 0 {
		t.Fatalf("非窝料不应产生等级, got %d", n)
	}
}

// 亚麻籽（第11级混合物 mix_flaxseed）点亮 310（用户实测：11级没解锁）。
func TestFeedTierFlaxseedUnlocks310(t *testing.T) {
	const uid = int64(1000053)
	env := newDLineTestEnv(t, uid)
	registerAchievementHandlers(env.srv.dispatch)

	env.srv.evaluateAchievements(env.ctx(9, 1, nil), achievementEvent{
		Kind: evCraftOK, RecipeID: "craft_feed_universal",
		FeedTiers: feedTiersOfMaterials([]string{"mix_flaxseed"}),
	})
	got := achievementsByID(t, env.invoke(t, 3, 3, nil))
	if !got[310].unlocked || !got[310].claimed {
		t.Errorf("用第11级亚麻籽(混合物)做窝料应点亮 310, got %+v", got[310])
	}
	// 不应误点亮第7级/第10级（那是添加剂的亚麻籽和亚麻油）。
	if got[306].unlocked || got[309].unlocked {
		t.Errorf("第11级亚麻籽不应点亮 306/309")
	}
}

// 泥土（第5级添加剂）点亮 304（用户实测：级5泥土用过却没解锁）。
func TestFeedTierClayUnlocks304(t *testing.T) {
	const uid = int64(1000052)
	env := newDLineTestEnv(t, uid)
	registerAchievementHandlers(env.srv.dispatch)

	env.srv.evaluateAchievements(env.ctx(9, 1, nil), achievementEvent{
		Kind: evCraftOK, RecipeID: "craft_feed_universal",
		FeedTiers: feedTiersOfMaterials([]string{"feedadds_clay"}),
	})
	got := achievementsByID(t, env.invoke(t, 3, 3, nil))
	if !got[304].unlocked || !got[304].claimed {
		t.Errorf("用第5级泥土做窝料应点亮 304, got %+v", got[304])
	}
	// 不应误点亮其它级（旧实现会把泥土算成级1误亮300）。
	if got[300].unlocked {
		t.Errorf("第5级泥土不应点亮 300")
	}
}

func TestAchievementFeedTierRules(t *testing.T) {
	const uid = int64(1000050)
	env := newDLineTestEnv(t, uid)
	registerAchievementHandlers(env.srv.dispatch)

	// 第 5 级成分（玉米粉/泥土）：只点亮 304，不点亮其它档。
	env.srv.evaluateAchievements(env.ctx(9, 1, nil), achievementEvent{
		Kind: evCraftOK, RecipeID: "craft_feed_universal", FeedTiers: map[int64]bool{5: true},
	})
	got := achievementsByID(t, env.invoke(t, 3, 3, nil))
	if !got[304].unlocked || !got[304].claimed {
		t.Errorf("5级成分应点亮 304: %+v", got[304])
	}
	for _, id := range []int64{300, 301, 303, 305, 311} {
		if got[id].unlocked {
			t.Errorf("5级成分不应点亮 %d", id)
		}
	}
}

func TestAchievementFeedTierAll12(t *testing.T) {
	const uid = int64(1000051)
	env := newDLineTestEnv(t, uid)
	registerAchievementHandlers(env.srv.dispatch)

	// 逐档制作，验证 300-311 全部能点亮（精确匹配，不串档）。
	for n := int64(1); n <= 12; n++ {
		env.srv.evaluateAchievements(env.ctx(9, 1, nil), achievementEvent{
			Kind: evCraftOK, RecipeID: "craft_feed_dry", FeedTiers: map[int64]bool{n: true},
		})
	}
	got := achievementsByID(t, env.invoke(t, 3, 3, nil))
	for n := int64(1); n <= 12; n++ {
		id := 299 + n
		if !got[id].unlocked || !got[id].claimed {
			t.Errorf("第%d级应点亮 %d: %+v", n, id, got[id])
		}
	}
}
