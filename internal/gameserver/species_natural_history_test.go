package gameserver

import (
	"testing"
)

// 静态表解析：253 种鱼、字段完整、键唯一、引用合法（PR987）。
func TestParseSpeciesNaturalHistory(t *testing.T) {
	m, err := parseSpeciesNaturalHistory(speciesNaturalHistoryTSV)
	if err != nil {
		t.Fatalf("解析静态习性表失败: %v", err)
	}
	if len(m) != 253 {
		t.Fatalf("习性表应为 253 种鱼，实得 %d", len(m))
	}
	for key, h := range m {
		if key == "" || h.escape == "" || h.layer == "" || len(h.food) == 0 {
			t.Errorf("%s 习性字段不完整: %+v", key, h)
		}
	}
	// 抽查已知鱼种的水层/逃逸方式。
	if h := m["carp"]; h.layer != "bottom" || h.confidence == 0 {
		t.Errorf("carp 习性 = %+v，期望底层且鉴定有效", h)
	}
	if h := m["eel"]; h.confidence == 0 || h.escape == "" {
		t.Errorf("eel 习性 = %+v，期望逃逸方式已登记", h)
	}
}

// 通用饵类型归到正确的食物族（PR987 食性权重基础）。
func TestNaturalHookFoodClassification(t *testing.T) {
	s, _ := newStaticRigTestServer(t)
	ctx := t.Context()
	for id, want := range map[string]string{
		"corn": "plant", "fish_pieces": "fish", "baitfrog": "fish", "fb_mussel": "shell",
		"crawfish_meat": "invert", "muckworm": "invert", "boils_hvz_am15": "",
		"crn_cb_mfc": "", "plug_w_2374": "",
	} {
		b, ok := s.loadRuleBait(ctx, id)
		if !ok {
			t.Errorf("静态物品 %s 未找到", id)
			continue
		}
		if got := naturalHookFood(b); got != want {
			t.Errorf("静态物品 %s 食物族 = %q，期望 %q", id, got, want)
		}
	}
}

// 食性亲和：主食命中加分、非主食降权、未知饵中性（PR987）。
func TestNaturalFoodAffinity(t *testing.T) {
	h := speciesNaturalHistory["carp"] // 底层杂食，主食含 plant
	if h.confidence == 0 {
		t.Fatal("carp 无习性数据")
	}
	if got := h.foodAffinity(""); got != 1 {
		t.Errorf("未知食物族应中性 1，实得 %g", got)
	}
	if got := h.foodAffinity("plant"); got <= 1 {
		t.Errorf("命中主食应加分，实得 %g", got)
	}
	catfish := speciesNaturalHistory["a_catfish"] // 主食 fish,invert，不含 plant
	if got := catfish.foodAffinity("plant"); got >= 1 {
		t.Errorf("非主食应降权，实得 %g", got)
	}
	unknown := naturalHistory{food: []string{"plant"}, confidence: 0}
	if got := unknown.foodAffinity("plant"); got != 1 {
		t.Errorf("低把握条目应中性，实得 %g", got)
	}
}

// 水层校正：底层鱼的水层区间被抬高到贴底，管理员自定义档案不动（PR987）。
func TestNaturalLayerProfile(t *testing.T) {
	base := fishEcologyProfile{
		FishKey: "carp", LayerMin: .2, LayerPref: .5, LayerMax: .8,
		Source: builtInEcologySource,
	}
	got := naturalLayerProfile(base)
	if got.LayerMin <= base.LayerMin || got.LayerPref <= base.LayerPref || got.LayerMax <= base.LayerMax {
		t.Errorf("底层鱼水层未被校正到更深：%+v -> %+v", base, got)
	}
	custom := base
	custom.Source = "admin:custom"
	if adjusted := naturalLayerProfile(custom); adjusted.LayerPref != custom.LayerPref {
		t.Errorf("管理员自定义档案不应被校正，实得 %+v", adjusted)
	}
	mixed := base
	mixed.FishKey = "a_char" // mixed 习性保留原范围
	if adjusted := naturalLayerProfile(mixed); adjusted.LayerPref != mixed.LayerPref {
		t.Errorf("mixed 习性鱼应保留原水层，实得 %+v", adjusted)
	}
}

// 搏鱼差异化：同种鱼在有习性数据时，动作行与原始 plan.maneuvers 不同（PR987）。
func TestEcologicalFightRowsDiffers(t *testing.T) {
	plan, ok := speciesFightPlans["carp"]
	if !ok {
		t.Skip("carp 无逐鱼种动作池")
	}
	f := &RolledFish{Species: "carp", WeightG: 2000, FightBiteLayer: .93}
	base := knownRealFightCurveRows()
	plain := plan.maneuvers(base)
	eco := ecologicalFightRows(f, .8, plan, base)
	if len(eco) != len(plain) {
		t.Fatalf("动作行数不一致：生态 %d vs 原始 %d", len(eco), len(plain))
	}
	different := false
	for i := range eco {
		for j := range eco[i] {
			if eco[i][j] != plain[i][j] {
				different = true
				break
			}
		}
		if different {
			break
		}
	}
	if !different {
		t.Error("有习性数据的鱼搏鱼动作应与原始池不同")
	}
}
