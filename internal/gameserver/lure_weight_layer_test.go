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
