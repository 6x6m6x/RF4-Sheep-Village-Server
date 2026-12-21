package gameserver

import (
	"context"
	"math"
	"testing"
	"time"

	"rf4server/internal/store"
)

func enableGradeRatio(t *testing.T, srv *Server, db *store.DB) {
	t.Helper()
	if _, err := db.SQL.Exec(`INSERT INTO tunables(key,value) VALUES('grade_ratio_enabled','1')
		ON CONFLICT(key) DO UPDATE SET value='1'`); err != nil {
		t.Fatalf("开启档位比例: %v", err)
	}
	srv.tunMu.Lock()
	srv.tunCache = nil
	srv.tunMu.Unlock()
}

func setGradeRatioTunables(t *testing.T, srv *Server, db *store.DB, values map[string]string) {
	t.Helper()
	for key, value := range values {
		if _, err := db.SQL.Exec(`INSERT INTO tunables(key,value) VALUES(?,?)
			ON CONFLICT(key) DO UPDATE SET value=excluded.value`, key, value); err != nil {
			t.Fatalf("写 %s: %v", key, err)
		}
	}
	srv.tunMu.Lock()
	srv.tunCache = nil
	srv.tunMu.Unlock()
}

// gradeRatioGradeOf 用与服务端结算相同的档位线判定口径，把体重折算成档位。
func gradeRatioGradeOf(w int64, val, tro, sup int64) int64 {
	v, t, s := val, tro, sup
	return gradeFromLines(&v, &t, &s, w)
}

// 档位比例开启时，四档出鱼占比应接近控制台默认值（3 / 87.5 / 9 / 0.5）。
func TestGradeRatioSamplingMatchesDefaultPercent(t *testing.T) {
	srv, db := newDetachTestServer(t)
	enableGradeRatio(t, srv, db)
	const val, tro, sup = int64(1000), int64(5000), int64(8000)
	lines := cachedGradeLines{val: ptrI64(val), trophy: ptrI64(tro), blue: ptrI64(sup)}

	const n = 6000
	count := map[int64]int{}
	for i := 0; i < n; i++ {
		w, ok := srv.sampleWeightByGradeRatio(lines, 1, 1, 0)
		if !ok {
			t.Fatalf("第 %d 次抽样没有结果", i)
		}
		count[gradeRatioGradeOf(w, val, tro, sup)]++
	}
	pct := func(g int64) float64 { return float64(count[g]) * 100 / n }
	t.Logf("档位占比: 未达标 %.1f%% 合格 %.1f%% 奖杯 %.1f%% 蓝冠 %.1f%%",
		pct(1), pct(2), pct(3), pct(4))
	if got := pct(1); got < 0.8 || got > 6 {
		t.Fatalf("未达标占比 %.1f%%，期望约 3%%", got)
	}
	if got := pct(2); got < 83 || got > 92 {
		t.Fatalf("合格占比 %.1f%%，期望约 87.5%%", got)
	}
	if got := pct(3); got < 6 || got > 12 {
		t.Fatalf("奖杯占比 %.1f%%，期望约 9%%", got)
	}
	if got := pct(4); got < 0.05 || got > 2 {
		t.Fatalf("蓝冠占比 %.1f%%，期望约 0.5%%", got)
	}
	if total := pct(1) + pct(2) + pct(3) + pct(4); total < 99.9 || total > 100.1 {
		t.Fatalf("四档合计 %.1f%%，应为 100%%", total)
	}
}

// 控制台改比例后应立即生效，且奖杯份额提高会同步压低合格份额。
func TestGradeRatioSamplingFollowsTunables(t *testing.T) {
	srv, db := newDetachTestServer(t)
	enableGradeRatio(t, srv, db)
	setTunable := func(key, value string) {
		if _, err := db.SQL.Exec(`INSERT INTO tunables(key,value) VALUES(?,?)
			ON CONFLICT(key) DO UPDATE SET value=excluded.value`, key, value); err != nil {
			t.Fatalf("写 %s: %v", key, err)
		}
	}
	setTunable("grade_pct_below", "5")
	setTunable("grade_pct_qualified", "64")
	setTunable("grade_pct_trophy", "30")
	setTunable("grade_pct_super", "1")
	srv.tunMu.Lock()
	srv.tunCache = nil
	srv.tunMu.Unlock()

	const val, tro, sup = int64(1000), int64(5000), int64(8000)
	lines := cachedGradeLines{val: ptrI64(val), trophy: ptrI64(tro), blue: ptrI64(sup)}
	const n = 4000
	trophy := 0
	for i := 0; i < n; i++ {
		w, ok := srv.sampleWeightByGradeRatio(lines, 1, 1, 0)
		if !ok {
			t.Fatalf("第 %d 次抽样没有结果", i)
		}
		if gradeRatioGradeOf(w, val, tro, sup) == 3 {
			trophy++
		}
	}
	if got := float64(trophy) * 100 / n; got < 25 || got > 35 {
		t.Fatalf("奖杯占比 %.1f%%，配置为 30%% 时应落在 25~35%%", got)
	}
}

// 鱼种没有奖杯线/蓝冠线时只在可用档位里归一化，不得产生不存在的档位。
func TestGradeRatioSamplingWithoutTrophyLines(t *testing.T) {
	srv, db := newDetachTestServer(t)
	enableGradeRatio(t, srv, db)
	const val = int64(1000)
	lines := cachedGradeLines{val: ptrI64(val)}
	for i := 0; i < 500; i++ {
		w, ok := srv.sampleWeightByGradeRatio(lines, 1, 1, 0)
		if !ok {
			t.Fatalf("第 %d 次抽样没有结果", i)
		}
		if w <= 0 {
			t.Fatalf("体重非法: %d", w)
		}
		if w >= val*6 {
			t.Fatalf("体重 %d 超出无奖杯线时的上界 %d", w, val*6)
		}
	}
}

// 关闭档位比例时返回 (0,false)，由调用方退回对数正态标定。
func TestGradeRatioDisabledReturnsFallback(t *testing.T) {
	srv, db := newDetachTestServer(t)
	if _, err := db.SQL.Exec(`INSERT INTO tunables(key,value) VALUES('grade_ratio_enabled','0')
		ON CONFLICT(key) DO UPDATE SET value=excluded.value`); err != nil {
		t.Fatalf("写开关: %v", err)
	}
	srv.tunMu.Lock()
	srv.tunCache = nil
	srv.tunMu.Unlock()
	lines := cachedGradeLines{val: ptrI64(1000), trophy: ptrI64(5000), blue: ptrI64(8000)}
	if w, ok := srv.sampleWeightByGradeRatio(lines, 1, 1, 0); ok || w != 0 {
		t.Fatalf("关闭时应返回 (0,false)，实得 (%d,%v)", w, ok)
	}
}

// 装备上限远够不到该鱼种时按不可钓处理，交给上层换鱼种或空竿。
func TestGradeRatioUnreachableTrophyWithGearCap(t *testing.T) {
	srv, db := newDetachTestServer(t)
	enableGradeRatio(t, srv, db)
	lines := cachedGradeLines{val: ptrI64(1000), trophy: ptrI64(50000), blue: ptrI64(80000)}
	if w, ok := srv.sampleWeightByGradeRatio(lines, 1, 1, 1000); !ok || w != 0 {
		t.Fatalf("上限 1kg 够不到 50kg 奖杯线，应返回 (0,true)，实得 (%d,%v)", w, ok)
	}
}

// 档位比例默认开启；显式关闭时仍可完整回退旧标定。
func TestGradeRatioEnabledByDefault(t *testing.T) {
	srv, _ := newDetachTestServer(t)
	lines := cachedGradeLines{val: ptrI64(1000), trophy: ptrI64(5000), blue: ptrI64(8000)}
	w, ok := srv.sampleWeightByGradeRatio(lines, 1, 1, 0)
	if !ok || w <= 0 {
		t.Fatalf("默认应开启档位比例，实得 (%d,%v)", w, ok)
	}
}

// 档位比例开关必须完全覆盖钩型发鱼软匹配；关闭后恢复后台配置的强度。
func TestGradeRatioOverridesHookSpawnMatchStrength(t *testing.T) {
	srv := &Server{
		tunCache: map[string]float64{
			"grade_ratio_enabled":         1,
			tunableHookSpawnMatchStrength: 2,
		},
		tunAt: time.Now(),
	}
	if got := srv.effectiveHookSpawnMatchStrength(); got != 0 {
		t.Fatalf("档位比例开启时钩型软匹配强度应为 0，实得 %g", got)
	}
	srv.tunCache["grade_ratio_enabled"] = 0
	if got := srv.effectiveHookSpawnMatchStrength(); got != 2 {
		t.Fatalf("关闭档位比例后应恢复钩型软匹配强度 2，实得 %g", got)
	}
}

// 档位比例开启时不得继续使用鱼猎阶段权重，否则聚鱼阶段仍会大量出未达标鱼。
func TestGradeRatioOverridesFishHuntStageWeights(t *testing.T) {
	srv, db := newRigTestServer(t)
	enableGradeRatio(t, srv, db)
	setGradeRatioTunables(t, srv, db, map[string]string{
		"grade_pct_below":           "0",
		"grade_pct_qualified":       "100",
		"grade_pct_trophy":          "0",
		"grade_pct_super":           "0",
		"hook_spawn_match_strength": "2",
	})
	c := fishRollContext{cache: newFishingRollCache()}
	ctx := context.Background()
	for i := 0; i < 80; i++ {
		weight, grade, readiness, _ := srv.sampleHuntWeight(ctx, "perch", 1, 1, 0, c, &fishHuntState{})
		if weight <= 0 {
			t.Fatalf("第 %d 次抽样没有结果", i)
		}
		if grade != 2 {
			t.Fatalf("档位比例配置为 100%% 合格，实得 weight=%d grade=%d stage=%d", weight, grade, readiness.Stage)
		}
	}
}

// 海图声呐预览复用同一组档位比例，并把非 100 总和按相对权重自动归一。
func TestGradeRatioGradeWeightsMatchConfiguredShares(t *testing.T) {
	srv, db := newRigTestServer(t)
	enableGradeRatio(t, srv, db)
	lines := cachedGradeLines{val: ptrI64(1000), trophy: ptrI64(5000), blue: ptrI64(8000)}
	tests := []struct {
		name   string
		values map[string]string
		want   [4]float64
	}{
		{"sum-100", map[string]string{"grade_pct_below": "5", "grade_pct_qualified": "60", "grade_pct_trophy": "30", "grade_pct_super": "5"}, [4]float64{.05, .60, .30, .05}},
		{"sum-4", map[string]string{"grade_pct_below": "1", "grade_pct_qualified": "1", "grade_pct_trophy": "1", "grade_pct_super": "1"}, [4]float64{.25, .25, .25, .25}},
		{"sum-50", map[string]string{"grade_pct_below": "10", "grade_pct_qualified": "20", "grade_pct_trophy": "15", "grade_pct_super": "5"}, [4]float64{.20, .40, .30, .10}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			setGradeRatioTunables(t, srv, db, tc.values)
			weights, handled := srv.gradeRatioGradeWeights(lines, 1, 1, 0)
			if !handled {
				t.Fatal("档位比例应有可用档位")
			}
			total := weights[0] + weights[1] + weights[2] + weights[3]
			for i, weight := range weights {
				if got := weight / total; math.Abs(got-tc.want[i]) > 1e-9 {
					t.Fatalf("第 %d 档占比=%g，期望 %g", i+1, got, tc.want[i])
				}
			}
		})
	}
}

// 抽样必须使用与最终判档相同的 settleStatics 线，否则运营比例会在
// fish_grade_lines.qualified_g 与 Record 重量不一致的鱼种上失真。
func TestGradeRatioSamplingUsesSettlementGradeLines(t *testing.T) {
	srv, db := newDetachTestServer(t)
	ctx := context.Background()
	enableGradeRatio(t, srv, db)
	if _, err := db.SQL.Exec(`INSERT INTO species_weight(fish_key) VALUES('crucian')
		ON CONFLICT(fish_key) DO NOTHING`); err != nil {
		t.Fatalf("写鱼种: %v", err)
	}
	if _, err := db.SQL.Exec(`INSERT INTO fish_grade_lines(fish_key,qualified_g,trophy_g,blue_trophy_g)
		VALUES('crucian',200,1900,3200)
		ON CONFLICT(fish_key) DO UPDATE SET qualified_g=200,trophy_g=1900,blue_trophy_g=3200`); err != nil {
		t.Fatalf("写档位线: %v", err)
	}
	setTunable := func(key, value string) {
		if _, err := db.SQL.Exec(`INSERT INTO tunables(key,value) VALUES(?,?)
			ON CONFLICT(key) DO UPDATE SET value=excluded.value`, key, value); err != nil {
			t.Fatalf("写 %s: %v", key, err)
		}
	}
	setTunable("grade_pct_below", "0")
	setTunable("grade_pct_qualified", "100")
	setTunable("grade_pct_trophy", "0")
	setTunable("grade_pct_super", "0")
	srv.tunMu.Lock()
	srv.tunCache = nil
	srv.tunMu.Unlock()

	c := fishRollContext{cache: newFishingRollCache()}
	ratioLines := srv.cachedGradeLines(ctx, c, "crucian")
	settle := srv.settleStatics(ctx, "crucian")
	if ratioLines.val == nil || *ratioLines.val != 200 || settle[0] != 300 {
		t.Fatalf("测试前提不成立: grade_lines=%v settle=%v", ratioLines, settle)
	}
	below := 0
	for i := 0; i < 2000; i++ {
		w := srv.sampleWeightDB(ctx, "crucian", 1, 1, 0, c)
		if w <= 0 {
			t.Fatalf("第 %d 次抽样没有结果", i)
		}
		if srv.rollGradeForRoll(ctx, "crucian", w, c) == 1 {
			below++
		}
	}
	if below != 0 {
		t.Fatalf("最终判档使用了抽样线而不是 settleStatics，出现 %d 尾未达标", below)
	}
}

func TestGradeRatioRoundedBands(t *testing.T) {
	s := huntWeightsTestServer(map[string]float64{"grade_ratio_enabled": 1})
	lines := cachedGradeLines{val: ptrI64(15), trophy: ptrI64(24), blue: ptrI64(28)}
	keys := []string{"grade_pct_below", "grade_pct_qualified", "grade_pct_trophy", "grade_pct_super"}
	for i, key := range keys {
		for _, k := range keys {
			s.tunCache[k] = 0
		}
		s.tunCache[key] = 100
		// 各基础档在 31.9g 装备上限下可出的最小和最大整克数，空区间不得回退。
		for _, tc := range []struct {
			scale float64
			grams [4][2]int64
		}{
			{.5, [4][2]int64{{1, 7}, {8, 12}, {12, 14}, {14, 16}}},
			{1, [4][2]int64{{2, 14}, {15, 23}, {24, 27}, {28, 31}}},
			{1.25, [4][2]int64{{3, 18}, {19, 29}, {30, 31}, {}}},
			{1.5, [4][2]int64{{3, 22}, {23, 31}, {}, {}}},
			{2, [4][2]int64{{4, 29}, {30, 31}, {}, {}}},
		} {
			want := tc.grams[i]
			model, handled := s.gradeRatioModel(lines, 2, tc.scale, 31.9)
			if !handled || (model.total == 0) != (want == [2]int64{}) {
				t.Fatalf("第 %d 档 scale=%g 可用性错误: %+v", i+1, tc.scale, model)
			}
			if model.total == 0 {
				continue
			}
			low := model.sample(func() float64 { return 0 })
			high := model.sample(func() float64 { return math.Nextafter(1, 0) })
			if [2]int64{low, high} != want {
				t.Fatalf("第 %d 档 scale=%g 得到 [%d,%d]g，期望 %v", i+1, tc.scale, low, high, want)
			}
		}
	}
	// 上限不足蓝冠线时，不能靠取整放出蓝冠或改走旧体重模型。
	s = huntWeightsTestServer(map[string]float64{
		"grade_ratio_enabled": 1, "grade_pct_below": 0, "grade_pct_qualified": 0,
		"grade_pct_trophy": 0, "grade_pct_super": 100,
	})
	if w, ok := s.sampleWeightByGradeRatio(lines, 1, 1, 27.99); !ok || w != 0 {
		t.Errorf("蓝冠不可达时应无鱼，实得 (%d, %v)", w, ok)
	}
	s = huntWeightsTestServer(map[string]float64{"grade_ratio_enabled": 1})
	for _, scale := range []float64{1, 2} {
		seen := [4]bool{}
		for range 1000 {
			w, ok := s.sampleWeightByGradeRatio(lines, 1, scale, 27.99)
			if !ok || w <= 0 || w >= 28 {
				t.Fatalf("默认比例下限重 27.99g 应只出前三档，实得 %dg", w)
			}
			seen[gradeRatioGradeOf(w, 15, 24, 28)-1] = true
		}
		if seen != [4]bool{true, true, true, false} {
			t.Errorf("scale=%g 可达档不全: %v", scale, seen)
		}
	}
	if weights, _ := s.gradeRatioGradeWeights(lines, 1, 1, 24); weights != [4]float64{3, 87.5, 0, 0} {
		t.Errorf("限重正好等于奖杯线，奖杯档仅剩 24g，应排除: %v", weights)
	}
}

func TestGradeRatioScaleMultipliesWeight(t *testing.T) {
	s := huntWeightsTestServer(map[string]float64{
		"grade_ratio_enabled": 1, "grade_pct_below": 0, "grade_pct_qualified": 100,
		"grade_pct_trophy": 0, "grade_pct_super": 0,
	})
	lines := cachedGradeLines{val: ptrI64(100), trophy: ptrI64(1000), blue: ptrI64(2000)}
	// 合格档的对数均匀中位数为 sqrt(100 * 999.5)，先乘倍率再取整。
	for _, tc := range []struct {
		scale float64
		want  int64
	}{{.5, 158}, {1, 316}, {1.25, 395}, {1.5, 474}, {2, 632}} {
		model, ok := s.gradeRatioModel(lines, 1, tc.scale, 0)
		if !ok || model.total <= 0 {
			t.Fatalf("scale=%g 合格档不可用", tc.scale)
		}
		if got := model.sample(func() float64 { return .5 }); got != tc.want {
			t.Errorf("scale=%g 中位数 %dg，期望 %dg", tc.scale, got, tc.want)
		}
	}
	model, _ := s.gradeRatioModel(lines, 1, 2, 0)
	if got := model.sample(func() float64 { return .9 }); gradeRatioGradeOf(got, 100, 1000, 2000) != 3 {
		t.Errorf("2 倍合格档的高分位应升为奖杯，实得 %dg", got)
	}
	// 2 倍后的区间为 [200,1999)，999.5g 起取整为奖杯。
	want := math.Log(1999/999.5) / math.Log(1999.0/200)
	if got := model.survival(1000); math.Abs(got-want) > 1e-12 {
		t.Errorf("查鱼的奖杯概率 %g，期望 %g", got, want)
	}
	// 比例模式经过鱼猎入口时，也必须按最终克重判档，不能沿用抽取的合格档。
	c := fishRollContext{cache: newFishingRollCache()}
	c.cache.settleStatics["test"] = [6]int64{1000, 1500, 2000}
	for _, tc := range []struct {
		scale float64
		grade int64
	}{{.5, 1}, {1, 2}, {2, 4}} {
		w, g, _, _ := s.sampleHuntWeight(t.Context(), "test", 1, tc.scale, 0, c, nil)
		if w <= 0 || g != tc.grade || g != s.rollGradeForRoll(t.Context(), "test", w, c) {
			t.Fatalf("scale=%g 合格档得到 %dg grade=%d，期望档位 %d", tc.scale, w, g, tc.grade)
		}
	}
}

func TestGradeRatioSingleGramQualifiedBand(t *testing.T) {
	s := huntWeightsTestServer(map[string]float64{"grade_ratio_enabled": 1})
	lines := cachedGradeLines{val: ptrI64(13999), trophy: ptrI64(14000), blue: ptrI64(20000)}
	weights, ok := s.gradeRatioGradeWeights(lines, 1, 1, 0)
	if !ok || weights != [4]float64{90.5, 0, 9, .5} {
		t.Fatalf("只有一克的合格档应并入普通鱼，保持奖杯和蓝冠比例: %v", weights)
	}
	lines.lureSizeCM = 38
	if weights, ok = s.gradeRatioGradeWeights(lines, 1, 1, 0); !ok || weights != [4]float64{87.5, 0, 9, .5} {
		t.Fatalf("长拟饵不能把普通鱼压到占位线: %v", weights)
	}
}

func TestGradeRatioLureAvoidsSingleGramFloor(t *testing.T) {
	if hasWeightSpread(33.5, 34.5) || !hasWeightSpread(33, 34.5) || !hasWeightSpread(33.6, 34.6) {
		t.Fatal("半克端点取整后只剩一个克重时应排除该档")
	}
	s := huntWeightsTestServer(map[string]float64{"grade_ratio_enabled": 1})
	lines := cachedGradeLines{val: ptrI64(15), trophy: ptrI64(24), blue: ptrI64(28), minG: ptrI64(12), lureSizeCM: 10}
	weights, ok := s.gradeRatioGradeWeights(lines, 1, 1, 0)
	if !ok || weights != [4]float64{0, 87.5, 9, .5} {
		t.Fatalf("拟饵抬升后只剩 14g 的未达标档应退出抽样: %v", weights)
	}
}
