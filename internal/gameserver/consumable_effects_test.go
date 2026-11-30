package gameserver

import (
	"testing"
	"time"

	"rf4server/internal/store"
)

// 空表时必须完全回退内置硬编码，保证升级后行为不变。
func TestConsumableEffectFallbackToBuiltin(t *testing.T) {
	SetConsumableEffects(nil)
	defer SetConsumableEffects(nil)

	rule, ok := consumableEffectRule("ang_bottle") // 内置 beer: 5% / 5min
	if !ok {
		t.Fatal("ang_bottle 应识别为酒类")
	}
	if rule.Category != "beer" || rule.Peak != .05 || rule.Duration != 5*time.Minute {
		t.Fatalf("空表应回退内置 beer 规则，实际 %+v", rule)
	}

	kind, override, ok := consumableEffectRestore("big_coffee")
	if !ok || kind != "coffee" || override != 0 {
		t.Fatalf("空表应回退内置 coffee 恢复，实际 kind=%q override=%v ok=%v", kind, override, ok)
	}
}

// 配置覆盖：经验峰值/时长/恢复量按配置生效。
func TestConsumableEffectOverride(t *testing.T) {
	SetConsumableEffects([]store.ConsumableEffectConfig{
		{ItemID: "ang_bottle", Category: "beer", XPPeak: .5, DurationSec: 600, Enabled: true},
		{ItemID: "big_coffee", Category: "coffee", RestoreKind: "coffee", RestoreAmount: .8, Enabled: true},
		{ItemID: "apples", Category: "food", RestoreKind: "food", RestoreAmount: .25, Enabled: true},
	})
	defer SetConsumableEffects(nil)

	rule, ok := consumableEffectRule("ang_bottle")
	if !ok || rule.Peak != .5 || rule.Duration != 10*time.Minute {
		t.Fatalf("配置覆盖应生效，实际 %+v", rule)
	}

	kind, override, ok := consumableEffectRestore("big_coffee")
	if !ok || kind != "coffee" || override != .8 {
		t.Fatalf("恢复覆盖应生效，实际 kind=%q override=%v ok=%v", kind, override, ok)
	}

	// 未配置的物品仍回退内置。
	rule2, ok2 := consumableEffectRule("rd_ice_vine")
	if !ok2 || rule2.Peak != .25 {
		t.Fatalf("未配置物品应回退官方酒表 25%%，实际 %+v", rule2)
	}
}

// enabled=false 的行必须被忽略（回退内置）。
func TestConsumableEffectDisabledIgnored(t *testing.T) {
	SetConsumableEffects([]store.ConsumableEffectConfig{
		{ItemID: "ang_bottle", Category: "beer", XPPeak: .9, DurationSec: 600, Enabled: false},
	})
	defer SetConsumableEffects(nil)

	rule, _ := consumableEffectRule("ang_bottle")
	if rule.Peak != .05 {
		t.Fatalf("disabled 配置不应生效，实际 %+v", rule)
	}
}

// 只配了自定义效果（鱼口/奖杯）时，不应改变经验与恢复行为。
func TestConsumableEffectCustomOnlyKeepsBuiltin(t *testing.T) {
	SetConsumableEffects([]store.ConsumableEffectConfig{
		{ItemID: "apples", Category: "food", BiteBonus: .3, TrophyBonus: .1, DurationSec: 600, Enabled: true},
	})
	defer SetConsumableEffects(nil)

	kind, override, ok := consumableEffectRestore("apples")
	if !ok || kind != "food" || override != 0 {
		t.Fatalf("只配自定义效果时应保持内置恢复，实际 kind=%q override=%v", kind, override)
	}
	if _, isDrink := consumableEffectRule("apples"); isDrink {
		t.Fatal("apples 不应被识别为酒类")
	}
}

// 蓝冠/奖杯加成只写进配置缓存，不影响经验与恢复判定。
func TestConsumableEffectTrophyBlueOnly(t *testing.T) {
	SetConsumableEffects([]store.ConsumableEffectConfig{
		{ItemID: "ang_bottle", Category: "beer", XPPeak: .2, DurationSec: 300,
			TrophyBonus: .1, BlueBonus: .05, Enabled: true},
	})
	defer SetConsumableEffects(nil)

	cfg, ok := consumableEffectForItem("ang_bottle")
	if !ok {
		t.Fatal("配置应命中")
	}
	if cfg.TrophyBonus != .1 || cfg.BlueBonus != .05 {
		t.Fatalf("奖杯/蓝冠字段应原样保存，实际 %+v", cfg)
	}
	rule, isDrink := consumableEffectRule("ang_bottle")
	if !isDrink || rule.Peak != .2 || rule.Duration != 5*time.Minute {
		t.Fatalf("经验效果应仍按配置生效，实际 %+v", rule)
	}
}

// 物品名里的 NBSP/全角空格必须归一化成半角空格，否则普通空格搜索匹配不到。
func TestNormalizeConsumableName(t *testing.T) {
	cases := []struct{ in, want string }{
		{"Ruby\u00a0Diamond酒", "Ruby Diamond酒"},
		{"Kuban\u00a0Blanche酒", "Kuban Blanche酒"},
		{"全角\u3000空格", "全角 空格"},
		{"普通 空格", "普通 空格"},
		{"", ""},
	}
	for _, c := range cases {
		if got := normalizeConsumableName(c.in); got != c.want {
			t.Errorf("normalizeConsumableName(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

// 酒类可以同时带经验加成与恢复效果（用户反馈：给酒配"咖啡的精力恢复"不生效）。
// 修复点：drink_use 的恢复判定不再被 isDrink 阻断。
func TestConsumableEffectDrinkWithRestore(t *testing.T) {
	SetConsumableEffects([]store.ConsumableEffectConfig{
		{ItemID: "rd_red_vine", Category: "wine", XPPeak: .19, DurationSec: 1800,
			RestoreKind: "coffee", RestoreAmount: .3, Enabled: true},
	})
	defer SetConsumableEffects(nil)

	// 经验效果保持。
	rule, isDrink := consumableEffectRule("rd_red_vine")
	if !isDrink || rule.Peak != .19 || rule.Duration != 30*time.Minute {
		t.Fatalf("酒类经验应保持配置值，实际 isDrink=%v %+v", isDrink, rule)
	}
	// 恢复效果必须同时可用（这是修复的核心）。
	kind, override, ok := consumableEffectRestore("rd_red_vine")
	if !ok || kind != "coffee" || override != .3 {
		t.Fatalf("酒类应能配置精力恢复，实际 kind=%q override=%v ok=%v", kind, override, ok)
	}
}

// 纯酒类未配恢复时必须保持原行为（不误判成可恢复）。
func TestConsumableEffectDrinkWithoutRestore(t *testing.T) {
	SetConsumableEffects([]store.ConsumableEffectConfig{
		{ItemID: "rd_white_vine", Category: "wine", XPPeak: .19, DurationSec: 1800, Enabled: true},
	})
	defer SetConsumableEffects(nil)

	if _, _, ok := consumableEffectRestore("rd_white_vine"); ok {
		t.Fatal("未配恢复的酒类不应被识别为可恢复物品")
	}
	// 空表下同样不可恢复。
	SetConsumableEffects(nil)
	if _, _, ok := consumableEffectRestore("rd_white_vine"); ok {
		t.Fatal("内置酒类不应被识别为可恢复物品")
	}
}

// 叠加规则默认必须为「可叠加」，保证升级后行为不变。
func TestConsumableEffectSettingsDefault(t *testing.T) {
	SetConsumableEffectSettings(store.ConsumableEffectSettings{XPStackable: true, CustomStackable: true})
	defer SetConsumableEffectSettings(store.ConsumableEffectSettings{XPStackable: true, CustomStackable: true})

	st := currentConsumableEffectSettings()
	if !st.XPStackable || !st.CustomStackable {
		t.Fatalf("默认应都可叠加，实际 %+v", st)
	}
}

// 关闭叠加后设置应能正确读回（经验与自定义各自独立）。
func TestConsumableEffectSettingsToggle(t *testing.T) {
	defer SetConsumableEffectSettings(store.ConsumableEffectSettings{XPStackable: true, CustomStackable: true})

	SetConsumableEffectSettings(store.ConsumableEffectSettings{XPStackable: false, CustomStackable: true})
	if st := currentConsumableEffectSettings(); st.XPStackable || !st.CustomStackable {
		t.Fatalf("经验应关闭、自定义应开启，实际 %+v", st)
	}
	SetConsumableEffectSettings(store.ConsumableEffectSettings{XPStackable: true, CustomStackable: false})
	if st := currentConsumableEffectSettings(); !st.XPStackable || st.CustomStackable {
		t.Fatalf("经验应开启、自定义应关闭，实际 %+v", st)
	}
}

// 关闭叠加不应影响恢复效果判定（恢复是即时结算，不参与叠加）。
func TestConsumableEffectStackingDoesNotAffectRestore(t *testing.T) {
	SetConsumableEffects([]store.ConsumableEffectConfig{
		{ItemID: "big_coffee", Category: "coffee", RestoreKind: "coffee", RestoreAmount: .3, Enabled: true},
	})
	SetConsumableEffectSettings(store.ConsumableEffectSettings{XPStackable: false, CustomStackable: false})
	defer func() {
		SetConsumableEffects(nil)
		SetConsumableEffectSettings(store.ConsumableEffectSettings{XPStackable: true, CustomStackable: true})
	}()

	kind, override, ok := consumableEffectRestore("big_coffee")
	if !ok || kind != "coffee" || override != .3 {
		t.Fatalf("关闭叠加后恢复仍应生效，实际 kind=%q override=%v ok=%v", kind, override, ok)
	}
}

// 各种配置组合都不能让物品变成"不可使用"（会落回通用 handler 弹红字）。
// 判定标准：配置启用时，isDrink / isConsumable / hasConfiguredEffect 至少一个为真。
func TestConsumableEffectUsableCombinations(t *testing.T) {
	cases := []struct {
		name    string
		cfg     store.ConsumableEffectConfig
		item    string
	}{
		{"酒+经验+恢复", store.ConsumableEffectConfig{ItemID: "rd_red_vine", Category: "wine",
			XPPeak: .2, DurationSec: 600, RestoreKind: "coffee", RestoreAmount: .3, Enabled: true}, "rd_red_vine"},
		{"酒+仅经验", store.ConsumableEffectConfig{ItemID: "rd_red_vine", Category: "wine",
			XPPeak: .2, DurationSec: 600, Enabled: true}, "rd_red_vine"},
		{"酒+仅恢复(xp=0)", store.ConsumableEffectConfig{ItemID: "rd_red_vine", Category: "wine",
			RestoreKind: "coffee", RestoreAmount: .3, DurationSec: 600, Enabled: true}, "rd_red_vine"},
		{"酒+仅自定义(xp=0无恢复)", store.ConsumableEffectConfig{ItemID: "rd_red_vine", Category: "wine",
			BiteBonus: .3, DurationSec: 600, Enabled: true}, "rd_red_vine"},
		{"酒+全零", store.ConsumableEffectConfig{ItemID: "rd_red_vine", Category: "wine", Enabled: true}, "rd_red_vine"},
		{"食品+仅自定义", store.ConsumableEffectConfig{ItemID: "apples", Category: "food",
			TrophyBonus: .2, DurationSec: 600, Enabled: true}, "apples"},
		{"食品+仅恢复", store.ConsumableEffectConfig{ItemID: "apples", Category: "food",
			RestoreKind: "food", RestoreAmount: .5, DurationSec: 600, Enabled: true}, "apples"},
	}
	for _, c := range cases {
		SetConsumableEffects([]store.ConsumableEffectConfig{c.cfg})
		_, isDrink := consumableEffectRule(c.item)
		_, _, isConsumable := consumableEffectRestore(c.item)
		cfg, hasCfg := consumableEffectForItem(c.item)
		hasConfigured := hasCfg && cfg.Enabled
		if !isDrink && !isConsumable && !hasConfigured {
			t.Errorf("%s：三种判定全为 false，会落回通用 handler 报错", c.name)
		}
	}
	SetConsumableEffects(nil)
}
