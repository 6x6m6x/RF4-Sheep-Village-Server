package gameserver

import (
	"math"
	"reflect"
	"slices"
	"testing"
	"time"

	"rf4server/internal/store"
)

func TestBaitRuleLookupParity(t *testing.T) {
	for _, tc := range []struct{ name, builtin, strict string }{
		{"常见拟鲤", "常见拟鲤", "常见拟鲤"},
		{"大西洋鲑", "大西洋鲑鱼", "大西洋鲑"},
		{"大西洋鲑鱼", "大西洋鲑鱼", "大西洋鲑鱼"},
		// 新静态表只收「泥鳅鱼」一条，短名靠 lookupFishRuleIn 的去「鱼」兜底命中。
		{"泥鳅", "泥鳅鱼", "泥鳅"},
		{"泥鳅鱼", "泥鳅鱼", "泥鳅鱼"},
		{"\ufeff钓（鮟 鱇）", "钓𩽾𩾌", "钓𩽾𩾌"},
		{"哲罗", "哲罗鱼", "哲罗鱼"},
		{"常见拟鲤鱼", "常见拟鲤", "常见拟鲤"},
		{"常见拟鲤鱼鱼", "", ""},
		{"未收录", "", ""},
		{"", "", ""},
	} {
		check := func(table string, got fishBaitRule, ok bool, want fishBaitRule, key string) {
			t.Helper()
			if ok != (key != "") || !reflect.DeepEqual(got, want) {
				t.Errorf("%s[%q] = %+v, %t, want key %q", table, tc.name, got, ok, key)
			}
		}
		r, ok := lookupFishBaitRule(tc.name)
		check("builtin", r, ok, fishBaitRules[tc.builtin], tc.builtin)
		r, ok = lookupStrictFishBaitRule(tc.name)
		check("strict", r, ok, fishBaitRulesStrict[tc.strict], tc.strict)
	}
}

func TestCleanBaitRuleTerms(t *testing.T) {
	for _, tc := range []struct{ in, want []string }{
		{nil, []string{}},
		{[]string{"", " \t\n", "\u3000\u00a0"}, []string{}},
		{[]string{"  蚯蚓\t", "", "\u3000A b\u00a0", "　", "蚯蚓", "\ufeff红虫 "}, []string{"蚯蚓", "A b", "蚯蚓", "\ufeff红虫"}},
	} {
		before := slices.Clone(tc.in)
		got := cleanBaitRuleTerms(tc.in)
		if !reflect.DeepEqual(got, tc.want) {
			t.Fatalf("clean(%q) = %#v, want %#v", before, got, tc.want)
		}
		if len(got) > 0 {
			got[0] = "改写"
		}
		if !reflect.DeepEqual(tc.in, before) {
			t.Fatalf("input changed: %q -> %q", before, tc.in)
		}
	}
}

func checkBaitScoreBits(t *testing.T, got, want float64) {
	t.Helper()
	if got != want || math.Float64bits(got) != math.Float64bits(want) {
		t.Fatalf("score = %g (%#x), want %g (%#x)", got, math.Float64bits(got), want, math.Float64bits(want))
	}
}

func TestBaitRuleGateParity(t *testing.T) {
	worm := ruleBait{id: "rule_worm", name: "蚯蚓", category: 27, baitType: 6}
	corn := ruleBait{id: "rule_other", name: "玉米", category: 27, baitType: 10}
	r := fishBaitRule{allow: []string{"蚯蚓"}, bottomOnly: []string{"玉米"}}
	all := fishBaitRule{allow: []string{"蚯蚓", "玉米"}, bottomOnly: r.bottomOnly}
	deny := fishBaitRule{allow: all.allow, deny: []string{"红虫", "玉米"}}
	bottom := fishRollContext{rigType: 12}
	if !baitAllowedByRule(r, worm, nil) || baitAllowedByRule(r, corn, nil) ||
		!baitAllowedByRule(r, corn, []string{"玉米"}) || baitAllowedByRule(fishBaitRule{}, corn, []string{"玉米"}) {
		t.Fatal("allow / active group mismatch")
	}
	if !baitBlockedByRule(r, bottom, worm) || baitBlockedByRule(r, bottom, corn) ||
		baitBlockedByRule(r, fishRollContext{}, worm) || !baitBlockedByRule(deny, bottom, corn) {
		t.Fatal("bottomOnly / deny mismatch")
	}
	pair := []ruleBait{worm, corn}
	for _, tc := range []struct {
		name  string
		r     fishBaitRule
		baits []ruleBait
		rig   int64
		want  float64
	}{
		{"empty allow", fishBaitRule{}, pair, 0, 0},
		{"empty baits", all, nil, 0, 0},
		{"unlisted second bait", r, pair, 0, 0},
		{"denied second bait", deny, pair, 0, 0},
		{"bottom excludes worm", all, pair, 12, 0},
		{"both allowed", all, pair, 0, 1.3549725},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := strictBaitScore(tc.r, tc.baits, fishRollContext{rigType: tc.rig}, "rules-test", "c.roach", 23)
			if ok != (tc.want > 0) {
				t.Fatalf("strict accepted = %t", ok)
			}
			checkBaitScoreBits(t, got, tc.want)
		})
	}
}

func TestBiteGateDietScoreParity(t *testing.T) {
	s := &Server{}
	cfg := biteGateConfig{dietMin: .25, dietFloor: .05}
	worm := ruleBait{name: "蚯蚓", category: 27, baitType: 6}
	corn := ruleBait{name: "玉米", category: 27, baitType: 10}
	one, pair := []ruleBait{worm}, []ruleBait{worm, corn}
	allow := fishBaitRule{allow: []string{"红虫", "蚯蚓"}}
	deny := fishBaitRule{allow: allow.allow, deny: []string{"红虫", "玉米"}}
	bottom := fishBaitRule{allow: allow.allow, bottomOnly: []string{"玉米"}}
	for _, tc := range []struct {
		name             string
		baits            []ruleBait
		r                fishBaitRule
		rig              int64
		worm, plant      float64
		companion, local int // 证据所在的饵位，从 1 开始，0 表示无
		want             float64
	}{
		{"no tickets", one, fishBaitRule{}, 0, .249, 0, 0, 0, 0},
		{"allow only", one, allow, 0, .249, 0, 0, 0, .05},
		{"ecology only", one, fishBaitRule{}, 0, .25, 0, 0, 0, .05},
		{"companion only", one, fishBaitRule{}, 0, 0, 0, 1, 0, .05},
		{"local only", one, fishBaitRule{}, 0, 0, 0, 0, 1, .05},
		{"separate tickets", pair, allow, 0, 0, .25, 0, 0, .05},
		{"second companion", pair, allow, 0, 0, .25, 2, 0, 1},
		{"second local", pair, allow, 0, 0, .25, 0, 2, 1},
		{"bottom veto", one, bottom, 12, .25, 0, 1, 1, 0},
		{"non-bottom", one, bottom, 1, .25, 0, 0, 0, 1},
		{"deny after single", pair, deny, 0, 0, .25, 2, 0, 0},
		{"deny before double", []ruleBait{corn, worm}, deny, 0, .25, 0, 0, 0, 0},
		{"double before deny", pair, deny, 0, .25, 0, 0, 0, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			companion := make([]map[string]int64, len(tc.baits))
			local := make([]map[string]bool, len(tc.baits))
			if tc.companion > 0 {
				companion[tc.companion-1] = map[string]int64{"k": 1}
			}
			if tc.local > 0 {
				local[tc.local-1] = map[string]bool{"k": true}
			}
			diet := map[string]float64{"worm": tc.worm, "plant": tc.plant}
			got := s.biteGateDietScore("k", diet, tc.baits, tc.r, companion, local, fishRollContext{rigType: tc.rig}, cfg)
			checkBaitScoreBits(t, got, tc.want)
		})
	}
}

func TestFilterFishBaitSetWeightParity(t *testing.T) {
	s, _ := seedBaitRuleTest(t)
	enableTailGrading(t, s)
	const key = "c.roach"
	now := time.Unix(worldDayEpochUnix+23*1200, 0) // 第 23 期，轮换第 0 组
	c := fishRollContext{distributionSeconds: 1200}
	rot := baitRotation{groups: [][]string{{"拟饵"}, {"蚯蚓"}}, rotateSec: 600, mode: "soft"}
	r := fishBaitRule{allow: []string{"拟饵", "蚯蚓"}, deny: []string{"补充饵"}}
	for _, tc := range []struct {
		name        string
		ids         []string
		rule        fishBaitRule
		rot         baitRotation
		share, want float64
	}{
		{"lure x0.25", []string{"rule_lure"}, r, baitRotation{}, 2, .6343975},
		{"rotation and preferred", []string{"rule_worm", "rule_lure"}, r, rot, 2, 1.9983521249999998},
		{"skip denied bait", []string{"rule_other", "rule_worm"}, r, rot, 2, 1.4840174999999998},
		{"floor without allow", []string{"rule_lure"}, fishBaitRule{}, baitRotation{}, .1, 1.388625},
		{"floor with category allow", []string{"rule_lure"}, r, baitRotation{}, .1, .6343975},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s.baitOvCache = map[string]baitOverrideEntry{"常见拟鲤": {rule: tc.rule, rot: tc.rot}}
			s.baitOvAt = time.Now()
			setRf4TailCache(s, key, 1000, map[string]float64{"rule_lure": tc.share})
			s.rf4LureShare = map[string]float64{key: 3}
			s.rf4LureTypeShare = map[string]map[int64]float64{key: {4: 3}}
			keys, weights := s.filterFishBaitSet("rules-test", tc.ids, []string{key}, []float64{2.3}, now, c)
			if !slices.Equal(keys, []string{key}) || len(weights) != 1 {
				t.Fatalf("keys = %v, weights = %v", keys, weights)
			}
			checkBaitScoreBits(t, weights[0], tc.want)
		})
	}
}

func TestGroundbaitRuleVoteSnapshot(t *testing.T) {
	s, _ := seedBaitRuleTest(t)
	setBaitRuleSwitch(t, s, "1")
	// 两份内置表的鱼名回退后重叠，串行替换严格表以构造单表命中。
	original := fishBaitRulesStrict
	t.Cleanup(func() { fishBaitRulesStrict = original })
	fishBaitRulesStrict = map[string]fishBaitRule{
		"strict": {allow: []string{"玉米"}},
		"两表":     {allow: []string{"红虫"}},
		"泥鳅鱼":    {allow: []string{"虾"}},
	}
	if _, ok := lookupStrictFishBaitRule("常见拟鲤"); ok {
		t.Fatal("strict lookup fell back to builtin")
	}
	s.baitOvCache = map[string]baitOverrideEntry{
		"覆盖": {rule: fishBaitRule{allow: []string{"蚯蚓"}}},
		"两表": {rule: fishBaitRule{allow: []string{"鱼肉"}}},
	}
	s.baitOvAt = time.Now()
	cache := newFishingRollCache()
	cache.fishNamesLoaded, cache.fishNamesOK = true, true
	cache.fishNames.global = map[string]string{
		"short": "泥鳅", "long": "泥鳅鱼", "strict-only": "\ufeff S(TR)ICT ",
		"override": "覆盖", "raw": "\ufeff 覆盖　", "missing": "未收录",
		"strict-suffix": "strict鱼", "both": "两表", "inner-space": "覆 盖",
	}
	if r, _ := s.resolveBaitRule(t.Context(), "strict", "strict"); !reflect.DeepEqual(r, fishBaitRule{}) {
		t.Fatalf("主路径不应回退严格表: %+v", r)
	}
	cache.gbFishDiet["strict-only"] = map[string]float64{"lure": 2, "plant": .4}
	// 静态表替换后，泥鳅鱼只列了水蛭/红虫/蛆虫等虫饵，没有旧版的一束藻类。
	loach := map[string]bool{"worm": true}
	for _, exact := range []string{"0", "1"} {
		setBaitRuleTunable(t, s, "bait_exact_only", exact)
		c := fishRollContext{cache: cache}
		if _, status := s.groundbaitAffinityNow(t.Context(), c, map[string]float64{"plant": 1}, "strict-only"); status != groundbaitAffComputed {
			t.Errorf("exact=%s: strict-only status=%d", exact, status)
		}
		for key, want := range map[string]map[string]bool{
			"short": loach, "long": loach, "missing": nil, "inner-space": nil,
			"strict-only": {"plant": true}, "strict-suffix": {"plant": true},
			"override": {"worm": true}, "raw": {"worm": true}, "both": {"fish": true},
		} {
			got, known := s.groundbaitRuleVote(t.Context(), c, key)
			if known != (want != nil) || !reflect.DeepEqual(got, want) {
				t.Errorf("exact=%s %s: got %#v, %t, want %#v", exact, key, got, known, want)
			}
		}
	}
}

func TestGroundbaitRuleVoteNames(t *testing.T) {
	s, db := seedBaitRuleTest(t)
	setBaitRuleSwitch(t, s, "1")
	ctx := t.Context()
	if _, err := db.SQL.Exec(`INSERT INTO loc_fish(loc,fish_key,name_zh,catches)
		VALUES ('rules-test','vjun','泥鳅鱼',1)`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.SQL.Exec(`INSERT INTO loc_wiki_fish(loc,fish_key,fish_zh)
		VALUES ('rules-test','vjun',?),('rules-test','custom','自定义'),('rules-test','empty','空清单')`, " \ufeff泥鳅　"); err != nil {
		t.Fatal(err)
	}
	save := func(ov store.FishBaitOverride) {
		t.Helper()
		if err := db.SaveFishBaitOverride(ctx, ov, "test"); err != nil {
			t.Fatal(err)
		}
		s.invalidateBaitOverrides()
	}
	check := func(c fishRollContext, key string, want map[string]bool) {
		t.Helper()
		got, known := s.groundbaitRuleVote(ctx, c, key)
		if known != (want != nil) || !reflect.DeepEqual(got, want) {
			t.Fatalf("%s: got %#v, %t, want %#v", key, got, known, want)
		}
	}
	c := fishRollContext{loc: "level_900_rules", cache: newFishingRollCache()}
	names, ok := s.cachedFishNames(ctx, c)
	if !ok || names.global["vjun"] != "泥鳅" || groundbaitFishName("vjun") != "泥鳅鱼" {
		t.Fatalf("vjun names = %q / %q", names.global["vjun"], groundbaitFishName("vjun"))
	}
	// 静态表替换后，泥鳅鱼只列了水蛭/红虫/蛆虫等虫饵，没有旧版的一束藻类。
	loach := map[string]bool{"worm": true}
	save(store.FishBaitOverride{FishZh: "泥鳅鱼", Allow: []string{"鱼肉"}, Enabled: false})
	save(store.FishBaitOverride{FishZh: "自定义", Allow: []string{"煮饵"}, Enabled: true})
	save(store.FishBaitOverride{FishZh: "空清单", Enabled: true})
	check(c, "vjun", loach)
	check(c, "custom", map[string]bool{"boilie": true})
	check(c, "empty", map[string]bool{})
	check(c, "unknown", nil)

	// 固定两族生态和等份配方，单族配方的折扣会在加权平均时抵消。
	c.cache.gbFishDiet["custom"] = map[string]float64{"boilie": 2, "plant": .2}
	row, status := s.groundbaitAffinityNow(ctx, c, map[string]float64{"boilie": .5, "plant": .5}, "custom")
	t.Logf("custom appetite=%.12f", row.Appetite)
	if status != groundbaitAffComputed || !(math.Abs(row.Appetite-1.4) <= 1e-12) {
		t.Fatalf("custom status=%d appetite=%g", status, row.Appetite)
	}

	save(store.FishBaitOverride{FishZh: "泥鳅", Allow: []string{"蚯蚓"}, RotateSec: 731, Enabled: true})
	check(c, "vjun", map[string]bool{"worm": true})
	failed := fishRollContext{cache: newFishingRollCache()}
	failed.cache.fishNamesLoaded = true // 名册读取失败时仍可用生态档案名。
	check(failed, "vjun", loach)
	check(failed, "custom", nil)
	save(store.FishBaitOverride{FishZh: "泥鳅鱼", Allow: []string{"鱼肉"}, Enabled: true})
	check(c, "vjun", map[string]bool{"worm": true}) // 本湖图鉴名优先于生态档案名。
	check(failed, "vjun", map[string]bool{"fish": true})

	// 主路径仍只用本湖名查覆盖，不能把全局名的覆盖带入另一水域。
	r, rot := s.resolveBaitRule(ctx, "\ufeff泥鳅 ", "泥鳅鱼")
	if !slices.Equal(r.allow, []string{"蚯蚓"}) || rot.rotateSec != 731 {
		t.Fatalf("local override: %+v, %+v", r, rot)
	}
	r, rot = s.resolveBaitRule(ctx, "其他水域名", "泥鳅鱼")
	if !reflect.DeepEqual(r, fishBaitRules["泥鳅鱼"]) || !reflect.DeepEqual(rot, baitRotation{}) {
		t.Fatalf("builtin fallback: %+v, %+v", r, rot)
	}
	save(store.FishBaitOverride{FishZh: "泥鳅", Enabled: true})
	check(c, "vjun", map[string]bool{}) // 空覆盖也应截住另一名字的覆盖与内置规则。
	setBaitRuleSwitch(t, s, "0")
	check(c, "vjun", loach)
	check(c, "custom", nil)
}

func TestGroundbaitRuleVoteLocalWikiNames(t *testing.T) {
	const key = "a_salmon"
	for _, tc := range []struct {
		name        string
		short, long bool
	}{
		{"仅短名", true, false},
		{"仅长名", false, true},
		{"两者共存", true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, db := newStaticRigTestServer(t)
			ctx := t.Context()
			setBaitRuleSwitch(t, s, "1")
			for _, ov := range []store.FishBaitOverride{
				{FishZh: "大西洋鲑", Allow: []string{"玉米"}, Enabled: tc.short},
				{FishZh: "大西洋鲑鱼", Allow: []string{"煮饵"}, Enabled: tc.long},
			} {
				if ov.Enabled {
					if err := db.SaveFishBaitOverride(ctx, ov, "test"); err != nil {
						t.Fatal(err)
					}
				}
			}
			// 逐图查询共用一次判鱼缓存，同一配方也要按本湖图鉴名判定冻结。
			c := fishRollContext{cache: newFishingRollCache()}
			c.cache.gbFishDiet[key] = map[string]float64{"lure": 2, "plant": .4}
			for _, lake := range []struct {
				scene, family string
				enabled       bool
			}{
				{"level_005_volhov", "plant", tc.short},
				{"level_011_ladoga_02", "boilie", tc.long},
			} {
				c.loc = lake.scene
				got, known := s.groundbaitRuleVote(ctx, c, key)
				family, want := "fish", groundbaitAffFrozen
				if lake.enabled {
					family, want = lake.family, groundbaitAffComputed
				}
				if !known || len(got) != 1 || !got[family] {
					t.Errorf("%s: accepted=%v known=%t, want %s", c.loc, got, known, family)
				}
				_, status := s.cachedGroundbaitAffinity(ctx, c, "corn", map[string]float64{"plant": 1}, key)
				if status != want {
					t.Errorf("%s: status=%d, want %d", c.loc, status, want)
				}
			}
		})
	}
}

func TestGroundbaitRuleVoteLazyRoster(t *testing.T) {
	s, _ := seedBaitRuleTest(t)
	for _, enabled := range []string{"0", "1"} {
		setBaitRuleSwitch(t, s, enabled)
		c := fishRollContext{cache: newFishingRollCache()}
		got, known := s.groundbaitRuleVote(t.Context(), c, "vjun")
		if !known || !got["worm"] || got["plant"] || c.cache.fishNamesLoaded {
			t.Errorf("enabled=%s: accepted=%v known=%t loaded=%t", enabled, got, known, c.cache.fishNamesLoaded)
		}
		if enabled == "0" && s.baitOvCache != nil {
			t.Error("关闭偏好时不应加载后台覆盖")
		}
	}
}

func TestGroundbaitRuleVoteAffinity(t *testing.T) {
	s, db := seedBaitRuleTest(t)
	ctx := t.Context()
	const key = "n.pike"
	st := groundbaitSpotState{dietSig: "mixed", diet: map[string]float64{"plant": .2, "fish": .8}}
	for _, tc := range []struct {
		name, enabled string
		allow         []string
		want          map[string]bool
		status        int
		appetite      float64
	}{
		// 补全后的狗鱼吃列含菠萝类/面团等植物饵，内置规则本身就给 plant 票；
		// 所以 builtin / rules off 与「plant override」拿到同样的攻略票与契合度。
		{"builtin", "1", nil, map[string]bool{"plant": true}, groundbaitAffComputed, 1.43142707150426},
		// 鱼肉占 80% 且只拿生态票，植物占 20% 且拿到攻略票。
		{"plant override", "1", []string{"玉米"}, map[string]bool{"plant": true}, groundbaitAffComputed, 1.43142707150426},
		{"rules off", "0", []string{"玉米"}, map[string]bool{"plant": true}, groundbaitAffComputed, 1.43142707150426},
		{"empty override", "1", []string{}, map[string]bool{}, groundbaitAffFrozen, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			setBaitRuleSwitch(t, s, tc.enabled)
			if tc.allow != nil {
				ov := store.FishBaitOverride{FishZh: "常见狗鱼", Allow: tc.allow, Enabled: true}
				if err := db.SaveFishBaitOverride(ctx, ov, "test"); err != nil {
					t.Fatal(err)
				}
				s.invalidateBaitOverrides()
			}
			c := fishRollContext{cache: newFishingRollCache(), now: time.Unix(1_800_000_000, 0)}
			got, known := s.groundbaitRuleVote(ctx, c, key)
			if !known || !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("accepted = %v, known = %t", got, known)
			}
			row, status := s.groundbaitAffinityNow(ctx, c, st.diet, key)
			m := s.groundbaitSpeciesMultiplier(ctx, c, st, key, 1, 1)
			t.Logf("accepted=%v status=%d appetite=%.12f multiplier=%.12f", got, status, row.Appetite, m)
			if status != tc.status || !(math.Abs(row.Appetite-tc.appetite) <= 1e-12) {
				t.Fatalf("want status=%d appetite=%g", tc.status, tc.appetite)
			}
			if (status == groundbaitAffFrozen && m != 1) || (status == groundbaitAffComputed && !(m > 1)) {
				t.Fatalf("unexpected multiplier %g", m)
			}
		})
	}
}

func TestLookupFishRuleInOrder(t *testing.T) {
	table := map[string]fishBaitRule{
		"a":   {condition: "trim"},
		"a鱼":  {condition: "exact"},
		"a鱼鱼": {condition: "append"},
	}
	for _, tc := range []struct{ remove, want string }{{"", "exact"}, {"a鱼", "trim"}, {"a", "append"}} {
		delete(table, tc.remove)
		r, ok := lookupFishRuleIn(table, "\ufeff（A） 鱼")
		if !ok || r.condition != tc.want {
			t.Fatalf("lookup = %q, %t, want %q", r.condition, ok, tc.want)
		}
	}
}

func TestBaitScoreFormulaParity(t *testing.T) {
	for _, v := range []float64{0, .0001, .125, .2066, .5809, .9999, 1} {
		checkBaitScoreBits(t, baitVariationScore(v), 1.0+0.5*v)
	}
	for _, n := range []int{0, 1, 2, 3, 4, 5, 20} {
		checkBaitScoreBits(t, baitPreferredMultiplier(n), 1+math.Min(.15, .05*float64(n-1)))
	}
}
