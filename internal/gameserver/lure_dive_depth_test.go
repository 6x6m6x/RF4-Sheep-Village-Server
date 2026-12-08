package gameserver

import (
	"context"
	"math"
	"path/filepath"
	"testing"
)

// 每型号设计潜深：item_def(拟饵, mbemakijdeh=4) 的 iheafmcepej 是额定下潜米数，
// 以 float32 位型存储。字面量取自静态库实测（server_data/static.sqlite3），
// 不是用实现再算一遍：
//
//	crank_s_1843  Dodger Crank 5-F001  = 1.0m
//	crank_2603    Salmon T1 Crank 10   = 2.0m
//	crank_f_1874  DP Crank 7           = 4.5m
//	crank_f_1881  DP Crank 8           = 5.5m
func TestLureDesignDiveLayer(t *testing.T) {
	cases := []struct {
		name    string
		attrRaw float64 // iheafmcepej 的 float32 位型
		want    float64
		known   bool
	}{
		{"1m 浅潜曲柄饵", 1065353216, .20, true},
		{"2m 曲柄饵", 1073741824, .40, true},
		{"3.3m 曲柄饵", 1079194419, .66, true},
		{"4.5m 中深曲柄饵", 1083179008, .90, true},
		{"5.5m 深潜饵饱和到水底", 1085276160, 1, true},
		{"8m 深潜饵饱和到水底", 1090519040, 1, true},
		{"0 是空壳定义，不是水面", 0, 0, false},
		{"缺字段视为未知", -1, 0, false},
	}
	for _, tc := range cases {
		attrs := map[string]any{"mbemakijdeh": float64(4)}
		if tc.attrRaw >= 0 {
			attrs[lureDesignDiveAttr] = tc.attrRaw
		}
		got, known := lureDesignDiveLayer(attrs)
		if known != tc.known || math.Abs(got-tc.want) > 1e-6 {
			t.Errorf("%s: got (%v,%v), want (%v,%v)", tc.name, got, known, tc.want, tc.known)
		}
	}
}

// 没有型号证据时必须回退族均值，且族均值不能被当成"每型号精确值"。
func TestLureTypeBaselineStaysAsFallbackOnly(t *testing.T) {
	if dive, _, _ := lureTypeBaseline(0); dive != 0 {
		t.Fatalf("未知类型不应有族均值，得到 %v", dive)
	}
	// 鱼形硬饵的族均值仍是 .62：它是族均值，不再冒充每个型号的真实潜深。
	if dive, _, _ := lureTypeBaseline(4); math.Abs(dive-.62) > 1e-9 {
		t.Fatalf("crank 族均值应保持 .62，得到 %v", dive)
	}
	for _, typeID := range []int64{1, 5, 10, 17} {
		if dive, _, _ := lureTypeBaseline(typeID); dive <= 0 {
			t.Fatalf("类型 %d 应有族均值", typeID)
		}
	}
	// 所有类型的族均值都 > 0：因此 DiveDepth==0 只可能是"无证据"，
	// 不会把"设计在水面"误判成未知。
	for typeID := int64(1); typeID <= 20; typeID++ {
		dive, _, _ := lureTypeBaseline(typeID)
		if dive < 0 || dive > 1 {
			t.Fatalf("类型 %d 族均值越界: %v", typeID, dive)
		}
	}
}

// 端到端：同一张表里 1m 与 5.5m 的鱼形硬饵必须落到不同泳层，而不是都 0.62。
// 走真实 loadLureAttributes（含 float32 位型解码与名字推导）。
func TestLoadLureAttributesReadsPerModelDiveFromStaticLib(t *testing.T) {
	srv, db := newRigTestServer(t)
	staticPath := filepath.Join("..", "..", "server_data", "static.sqlite3")
	if _, err := db.SQL.Exec(`ATTACH DATABASE ? AS src`, staticPath); err != nil {
		t.Fatal(err)
	}
	ids := []string{"crank_s_1843", "crank_2603", "crank_f_1874", "crank_f_1881", "hm_shad_60f_001_hq"}
	for _, id := range ids {
		if _, err := db.SQL.Exec(`INSERT OR IGNORE INTO item_def SELECT * FROM src.item_def WHERE item_id=?`, id); err != nil {
			t.Fatal(err)
		}
		if _, err := db.SQL.Exec(`INSERT OR IGNORE INTO item_catalog SELECT * FROM src.item_catalog WHERE item_id=?`, id); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := db.SQL.Exec(`DETACH DATABASE src`); err != nil {
		t.Fatal(err)
	}

	ctx := context.Background()
	for _, tc := range []struct {
		id   string
		want float64
	}{
		{"crank_s_1843", .20},       // 1m
		{"crank_2603", .40},         // 2m
		{"crank_f_1874", .90},       // 4.5m
		{"crank_f_1881", 1.0},       // 5.5m 饱和
		{"hm_shad_60f_001_hq", .62}, // 空壳回退族均值
	} {
		lure, ok := srv.loadLureAttributes(ctx, tc.id)
		if !ok {
			t.Fatalf("%s 未加载", tc.id)
		}
		if math.Abs(lure.DiveDepth-tc.want) > 1e-6 {
			t.Errorf("%s DiveDepth=%v，期望 %v", tc.id, lure.DiveDepth, tc.want)
		}
	}
}

// 玩家可见的回归：1m 浅潜饵与 5.5m 深潜饵必须判到不同水层。
// 旧实现两者都取族均值 .62，1m 饵被当成中层（0.42 层误差），
// 底栖鱼与上层鱼的软匹配因子随之错位。
func TestRigWaterLayerDistinguishesShallowAndDeepCranks(t *testing.T) {
	srv := &Server{}
	layer := func(dive float64) float64 {
		c := fishRollContext{
			rigType: 5,
			runtime: &fishRollRuntime{
				lureKnown: true,
				lure:      lureAttributes{DiveDepth: dive},
			},
		}
		got, ok := srv.rigWaterLayer(c)
		if !ok {
			t.Fatalf("dive=%v 应有水层", dive)
		}
		return got
	}
	shallow, deep := layer(.20), layer(1.0)
	if math.Abs(shallow-.20) > 1e-9 || math.Abs(deep-1) > 1e-9 {
		t.Fatalf("1m/5.5m 曲柄饵水层应为 .20/1.0，实得 %v/%v", shallow, deep)
	}
	// 底栖鱼的软匹配因子必须被浅潜饵压低（这正是"浅潜硬饵不该上底层鱼"）。
	bottomFish := fishEcologyProfile{LayerMin: .52, LayerPref: .96, LayerMax: 1, Enabled: true}
	shallowWeight := srv.fishLayerWeightProfile(bottomFish, fishRollContext{
		rigType: 5, runtime: &fishRollRuntime{lureKnown: true, lure: lureAttributes{DiveDepth: .20}},
	})
	deepWeight := srv.fishLayerWeightProfile(bottomFish, fishRollContext{
		rigType: 5, runtime: &fishRollRuntime{lureKnown: true, lure: lureAttributes{DiveDepth: 1}},
	})
	if !(shallowWeight < deepWeight*.5) {
		t.Fatalf("浅潜饵打底栖鱼应显著低于深潜饵: shallow=%v deep=%v", shallowWeight, deepWeight)
	}
}

// fishLureWeight 的饵侧泳层不得再按 spotEnv.DepthM 二次归一：路亚族的
// spotEnv.DepthM 是哈希模拟水深（1.5~19.5m），拿它当除数等于用随机值换算
// 同一枚饵（评审 P2-1 基准错位）。
func TestFishLureWeightIgnoresSimulatedSpotDepth(t *testing.T) {
	srv := &Server{}
	profile := fishEcologyProfile{Aggression: 1}
	water := fishWaterConditions{Light: .6, Clarity: .8, Turbulence: .3}
	base := fishRollContext{
		rigType: 5,
		runtime: &fishRollRuntime{
			lureKnown: true,
			lure: lureAttributes{
				Type: "crank", DiveDepth: .90,
				Reflectivity: .6, Vibration: .6, WeightG: 10, SizeClass: 2,
			},
		},
	}
	shallowSpot := base
	shallowSpot.spotEnv = fishSpotEnvironment{Known: true, DepthM: 2}
	deepSpot := base
	deepSpot.spotEnv = fishSpotEnvironment{Known: true, DepthM: 19}

	a := srv.fishLureWeight(profile, shallowSpot, water)
	b := srv.fishLureWeight(profile, deepSpot, water)
	if math.Abs(a-b) > 1e-12 {
		t.Fatalf("落点模拟水深不应改变饵侧泳层判定: 2m=%v 19m=%v", a, b)
	}
}

// effectiveLureLayer 无潜深证据时兜底中层，有证据时按证据。
func TestEffectiveLureLayerFallsBackToMiddle(t *testing.T) {
	unknown := fishRollContext{runtime: &fishRollRuntime{
		lureKnown: true,
		lure:      lureAttributes{DiveDepth: 0},
	}}
	if got := effectiveLureLayer(unknown); got != .5 {
		t.Fatalf("无潜深证据应兜底 .5，得到 %v", got)
	}
	surface := fishRollContext{runtime: &fishRollRuntime{
		lureKnown: true,
		lure:      lureAttributes{DiveDepth: .10},
	}}
	if got := effectiveLureLayer(surface); math.Abs(got-.10) > 1e-9 {
		t.Fatalf("水面饵应取 .10，得到 %v", got)
	}
}
