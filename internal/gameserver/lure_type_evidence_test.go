package gameserver

import (
	"testing"
	"time"
)

// 拟饵饵型证据兜底（specs/changes/lure-type-evidence）：
// 单品纪录稀疏时退一步看同型饵证据，命中保留中档；未命中仍按长尾闸出池。
func seedLureTypeEvidence(t *testing.T) (*Server, func(fish, bait string)) {
	t.Helper()
	s, db := seedBaitRuleTest(t)
	for _, q := range []string{
		// 两款同属 spinner(1)、一款属 crank(4)、一款属 foam(3) 的拟饵。
		`INSERT INTO item_def(numeric_id,item_id,category,attrs_json) VALUES
			(999821,'rule_lure_spin1',17,'{"mbemakijdeh":1}'),
			(999822,'rule_lure_spin2',17,'{"mbemakijdeh":1}'),
			(999823,'rule_lure_crank',17,'{"mbemakijdeh":4}'),
			(999824,'rule_lure_foam',17,'{"mbemakijdeh":3}')`,
		`INSERT INTO item_catalog(item_id,name_zh) VALUES
			('rule_lure_spin1','测试亮片甲'),('rule_lure_spin2','测试亮片乙'),
			('rule_lure_crank','测试小胖'),('rule_lure_foam','测试泡沫')`,
		// 拟饵证据测试要一只规则里不泛化放行旋转饵、也没禁拟饵的鱼：
		// 常见拟鲤的新规则明确禁拟饵；鲈鱼用「旋转饵」通配会把所有 spinner 直接
		// 点满，都测不到饵型兜底的中档救回。淡水石首鱼只列了软饵/饵鱼/活饵类。
		`INSERT INTO loc_wiki_fish(loc,fish_key,fish_zh) VALUES('rules-test','fwdrum','淡水石首鱼')`,
	} {
		if _, err := db.SQL.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	seq := 0
	ins := func(fish, bait string) {
		t.Helper()
		seq++
		if _, err := db.SQL.Exec(`INSERT INTO rf4records_catch(
			fish_name_en,fish_key,bait_name,bait_id,weight_g,waterbody,region,
			categories,trophy_class,catch_date,fetched_at)
			VALUES('x',?,'n',?,?,'','','','','',1)`, fish, bait, seq); err != nil {
			t.Fatal(err)
		}
	}
	return s, ins
}

func TestLureTypeEvidenceKeepsSparseSingleLure(t *testing.T) {
	s, ins := seedLureTypeEvidence(t)
	// 甲：120 条（单品强证据）；乙：1 条（单品不足 minCnt=5）；
	// 该鱼的其它拟饵渔获用甲补足，使饵型占比远高于 1%。
	for i := 0; i < 120; i++ {
		ins("fwdrum", "rule_lure_spin1")
	}
	ins("fwdrum", "rule_lure_spin2")
	setBaitShareGate(t, s, "5", "1", "0.2")
	setBaitRuleTunable(t, s, "bait_share_min_count", "1")
	s.loadRf4Share()

	// 饵型证据：fwdrum 的 spinner(1) 占比 ≈ 100% → 乙可被救回。
	if got := s.rf4LureTypeShareOf("fwdrum", 1); got < 50 {
		t.Fatalf("spinner 饵型占比应接近 100%%，得到 %f", got)
	}
	if got := s.rf4LureTypeShareOf("fwdrum", 4); got != -1 {
		t.Fatalf("crank 无纪录时应返回 -1，得到 %f", got)
	}

	cache := newFishingRollCache()
	now := time.Unix(worldDayEpochUnix+1500, 0)
	weight := func(bait string) float64 {
		t.Helper()
		keys, w := s.filterFishBaitSet("rules-test", []string{bait}, []string{"fwdrum"},
			[]float64{1}, now, fishRollContext{cache: cache})
		if len(keys) == 0 {
			return 0
		}
		return w[0]
	}
	// 甲单品占比 99.2% → 满档；乙单品 0.8% 低于 tail=0.2? 否（0.8 > 0.2）
	// 为了让乙落入长尾闸，把它压到 0.1%：再补 1000 条甲的纪录。
	for i := 0; i < 1000; i++ {
		ins("fwdrum", "rule_lure_spin1")
	}
	s.loadRf4Share()
	a, b := weight("rule_lure_spin1"), weight("rule_lure_spin2")
	if a < 1 {
		t.Fatalf("单品强证据应满分: %f", a)
	}
	want := maxBaitPreference * 0.35
	if b < want*0.9 || b > want*1.1 {
		t.Fatalf("饵型救回应固定中档 %f，得到 %f", want, b)
	}
	if !(a > b) {
		t.Fatalf("满档应高于救回中档: %f %f", a, b)
	}

	// 同一只鱼、同一组多钩饵里，先处理的稀疏饵被饵型证据救回后，不能把
	// 后面单项强证据的饵也锁在 0.35 中档。鱼权重取组内最大值，应仍是满档。
	keys, w := s.filterFishBaitSet("rules-test",
		[]string{"rule_lure_spin2", "rule_lure_spin1"}, []string{"fwdrum"},
		[]float64{1}, now, fishRollContext{cache: cache})
	if len(keys) != 1 || w[0] < 1 {
		t.Fatalf("饵型救回不能污染后续强证据饵的满档，keys=%v weights=%v", keys, w)
	}
}

func TestLureTypeEvidenceRejectsUnknownType(t *testing.T) {
	s, ins := seedLureTypeEvidence(t)
	// 只有 spinner 型有证据，crank/foam 型一条纪录都没有。
	for i := 0; i < 1000; i++ {
		ins("fwdrum", "rule_lure_spin1")
	}
	ins("fwdrum", "rule_lure_crank")
	ins("fwdrum", "rule_lure_foam")
	setBaitShareGate(t, s, "5", "1", "0.2")
	setBaitRuleTunable(t, s, "bait_share_min_count", "1")
	s.loadRf4Share()

	cache := newFishingRollCache()
	now := time.Unix(worldDayEpochUnix+1500, 0)
	weight := func(bait string) float64 {
		t.Helper()
		keys, w := s.filterFishBaitSet("rules-test", []string{bait}, []string{"fwdrum"},
			[]float64{1}, now, fishRollContext{cache: cache})
		if len(keys) == 0 {
			return 0
		}
		return w[0]
	}
	// crank / foam 在该鱼上没有任何同型证据 → 仍应被长尾闸踢出池。
	if got := weight("rule_lure_crank"); got != 0 {
		t.Fatalf("无同型证据的拟饵应出池，得到 %f", got)
	}
	if got := weight("rule_lure_foam"); got != 0 {
		t.Fatalf("无同型证据的拟饵应出池，得到 %f", got)
	}
}

func TestLureTypeEvidenceScopeExcludesNaturalBait(t *testing.T) {
	s, ins := seedLureTypeEvidence(t)
	for i := 0; i < 1000; i++ {
		ins("fwdrum", "rule_lure_spin1")
	}
	setBaitShareGate(t, s, "5", "1", "0.2")
	setBaitRuleTunable(t, s, "bait_share_min_count", "1")
	s.loadRf4Share()
	// 天然饵（category 27）不参与饵型兜底：没有 LureType 一律不放行。
	if s.lureTypeEvidenceKeeps(nil, "fwdrum", ruleBait{id: "rule_grain", category: 27}) {
		t.Fatal("天然饵不应走拟饵饵型兜底")
	}
	if s.lureTypeEvidenceKeeps(nil, "fwdrum", ruleBait{id: "x", category: 17, lureType: lureTypeAttraction}) {
		t.Fatal("吸引成分（LureType=17）不应走饵型兜底")
	}
}
