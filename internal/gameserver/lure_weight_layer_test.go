package gameserver

import (
	"context"
	"math"
	"path/filepath"
	"testing"
	"time"
)

// 拟饵属性链独立成层（specs/changes/lure-type-evidence）：
// fishLureWeight 不再被生态层的 .35 指数折平，饵间差异要能按原比例
// 传导到最终鱼口权重。这是「换饵真的有区别」的地基。
func TestFishLureWeightNotFlattenedByEcologyExponent(t *testing.T) {
	srv, db := newRigTestServer(t)
	ctx := context.Background()
	staticPath := filepath.Join("..", "..", "server_data", "static.sqlite3")
	if _, err := db.SQL.Exec(`ATTACH DATABASE ? AS src`, staticPath); err != nil {
		t.Fatal(err)
	}
	if _, err := db.SQL.Exec(`INSERT OR IGNORE INTO species_weight SELECT * FROM src.species_weight`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.SQL.Exec(`DETACH DATABASE src`); err != nil {
		t.Fatal(err)
	}
	if _, err := srv.ensureFishEcology(ctx); err != nil {
		t.Fatal(err)
	}
	srv.tunCache = map[string]float64{"fish_ecology_enabled": 1}
	srv.tunAt = time.Now()

	summer := time.Unix(worldDayEpochUnix+180*24*realSecPerGameHour+12*realSecPerGameHour, 0)
	base := fishRollContext{rigType: 5, lureLayer: .45, lureAction: "steady", now: summer}
	light := base
	light.runtime = &fishRollRuntime{lureKnown: true, lure: lureAttributes{
		Type: "spinner", Color: "silver", ColorKnown: true, Reflectivity: .92,
		Vibration: .72, WeightG: 3, SizeClass: 1, DiveDepth: .34,
	}}
	heavy := base
	heavy.runtime = &fishRollRuntime{lureKnown: true, lure: lureAttributes{
		Type: "spinner", Color: "silver", ColorKnown: true, Reflectivity: .92,
		Vibration: .72, WeightG: 42, SizeClass: 4, DiveDepth: .34,
	}}
	// 技能容差置 0：不做「低于 1 时向 1 靠拢」的平滑，比值可直接比对。
	srvProf := srv.fishEcology(ctx, "n.pike")
	rawLight := srv.fishLureWeight(srvProf, light, fishWaterConditions{Light: .85, Clarity: .85, Turbulence: .35})
	rawHeavy := srv.fishLureWeight(srvProf, heavy, fishWaterConditions{Light: .85, Clarity: .85, Turbulence: .35})
	if !(rawHeavy > rawLight*1.02) {
		t.Fatalf("测试前提不成立：重饵原始权重应明显更高: light=%f heavy=%f", rawLight, rawHeavy)
	}
	compLight := srv.fishBiteEnvironmentWeight(ctx, "n.pike", light)
	compHeavy := srv.fishBiteEnvironmentWeight(ctx, "n.pike", heavy)
	if compLight <= 0 || compHeavy <= 0 {
		t.Fatalf("鱼口权重非法: light=%f heavy=%f", compLight, compHeavy)
	}
	rawRatio := rawHeavy / rawLight
	compRatio := compHeavy / compLight
	// 独立成层后两者比值应一致（±3%）；被 .35 指数折平时比值只有
	// rawRatio^0.35，会明显偏小（本用例约 1.03 vs 1.09）。
	if math.Abs(compRatio-rawRatio) > rawRatio*.03 {
		t.Fatalf("饵间差异被折平: 原始比值=%f 合成比值=%f", rawRatio, compRatio)
	}
}

// 饵名里没有颜色词时按饵型给默认色系，不再一律回到中性 1.0。
func TestLureTypeDefaultColorFallback(t *testing.T) {
	cases := map[string]string{
		"spinner": "silver", "spoon": "silver", "spinnerbait": "silver", "pilker": "silver",
		"foam": "natural", "tube": "natural", "soft_eel": "natural", "worm": "natural",
		"crank": "gold", "jerkbait": "gold", "jig": "gold",
		"popper": "bright", "surface": "bright",
		"fly": "dark", "": "",
	}
	for typ, want := range cases {
		if got := lureTypeDefaultColor(typ); got != want {
			t.Fatalf("%q 默认色系应为 %q，得到 %q", typ, want, got)
		}
	}
	// 未识别颜色 + 有默认色系时，颜色因子必须随鱼的颜色偏好变化；
	// 一律 1.0 的话两款偏好相反的鱼会拿到相同的权重。
	lure := lureAttributes{
		Type: "spinner", ColorKnown: false, Reflectivity: .92,
		Vibration: .72, WeightG: 10, SizeClass: 2, DiveDepth: .34,
	}
	c := fishRollContext{
		rigType: 5, lureLayer: .45, lureAction: "steady",
		runtime: &fishRollRuntime{lureKnown: true, lure: lure},
	}
	water := fishWaterConditions{Light: .85, Clarity: .85, Turbulence: .35}
	likes := fishEcologyProfile{ColorJSON: `{"silver":1.45}`, Aggression: 1.2}
	dislikes := fishEcologyProfile{ColorJSON: `{"silver":0.55}`, Aggression: 1.2}
	hi := (&Server{}).fishLureWeight(likes, c, water)
	lo := (&Server{}).fishLureWeight(dislikes, c, water)
	if hi <= lo {
		t.Fatalf("饵型默认色系未生效: 偏好=%f 厌恶=%f", hi, lo)
	}
}

// P2-1（相对水层口径）：fishLureWeight 的 targetLayer 直接取
// effectiveLureLayer（14/7 的 f1/f10 实测相对水层），与 DiveDepth 同为
// 0~1 相对比例、同量纲，可直接比较。"5m 满刻度"只是比例的刻度约定，
// 不是可跨水域比较的米数。
//
// 修复前用 c.depthCM/500 覆盖：路亚路径 c.depthCM 恒 >0（最小 250cm），
// 会让 effectiveLureLayer 在判鱼权重里形同虚设——本 PR 的实测证据被丢弃；
// 且 215m 深水 clamp 到 1.0 后所有深水饵水层无法区分。
func TestFishLureWeightUsesEffectiveLureLayer(t *testing.T) {
	srv := &Server{}
	profile := fishEcologyProfile{Aggression: 1} // 中性，weight 只随 depthMatch 变化
	lure := lureAttributes{
		Type: "spinner", Reflectivity: .5, Vibration: .45,
		SizeClass: 2, WeightG: 10, DiveDepth: .4,
	}
	water := fishWaterConditions{Light: .5, Clarity: .5, Turbulence: .5}
	// lureLayer = -f1/f10 相对水层；depthCM 是真实绝对饵深（cm）。
	// 两者刻意错开：10.4m 水中相对水层 .4 对应实际深度 4.16m（416cm）。
	mkCtx := func(layer float64, depthCM int64) fishRollContext {
		return fishRollContext{
			rigType: 5, depthCM: depthCM,
			lureLayer: layer,
			runtime:   &fishRollRuntime{lureKnown: true, lure: lure},
		}
	}
	// 相对水层 .4 == DiveDepth .4：权重最高。
	atNominal := srv.fishLureWeight(profile, mkCtx(.4, 416), water)
	// 相对水层 .192（10.4m 水中的 2m）：偏离 .4，权重应更低。
	offNominal := srv.fishLureWeight(profile, mkCtx(.192, 200), water)
	if !(atNominal > offNominal) {
		t.Fatalf("相对水层 .4 匹配 DiveDepth 的权重应高于 .192：匹配=%f 偏离=%f", atNominal, offNominal)
	}
	// 核心回归：相同 lureLayer 但不同绝对深度，权重必须一致——
	// 修复前 c.depthCM/500 覆盖会让 416cm 得 .832、21524cm（215m 深水）
	// 被钳到 1.0，产生两个不同权重；修复后都只取 lureLayer .4。
	deepSameLayer := srv.fishLureWeight(profile, mkCtx(.4, 21524), water)
	if math.Abs(deepSameLayer-atNominal) > 1e-9 {
		t.Fatalf("相同相对水层不得因绝对深度不同而改变权重：浅水=%f 深水=%f", atNominal, deepSameLayer)
	}
}

// P2-1：LureLayer==0 保留作"无证据"态，所有证据路径必须严格 >0。
// lureLayerFromMotion 的上升分支 previous-.08 在 previous 是表层哨兵 .01
// 时会压到 0，修复后钳到 lureSurfaceLayer，不再被 effectiveLureLayer
// 当成未知回退到名义泳层/中层。
func TestLureLayerFromMotionNeverZero(t *testing.T) {
	if got := lureLayerFromMotion(0x200000, lureSurfaceLayer, 0); got <= 0 {
		t.Fatalf("上升分支不得产出 0（未知态），得到 %f", got)
	}
	if got := effectiveLureLayer(fishRollContext{
		lureLayer: lureLayerFromMotion(0x200000, lureSurfaceLayer, 0),
		runtime:   &fishRollRuntime{lureKnown: true, lure: lureAttributes{DiveDepth: .8}},
	}); got >= .5 {
		t.Fatalf("表层证据不得被回退到中层/名义泳层，得到 %f", got)
	}
}
