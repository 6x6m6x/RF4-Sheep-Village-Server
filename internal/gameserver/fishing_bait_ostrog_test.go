package gameserver

import "testing"

// 使用旧奥名册和真实饵定义，确保低等级渔获记录不会绕过禁饵，
// 活饵底钓也能匹配蛙（类型 3，与活饵鱼不同）。
func TestOstrogFishPiecesAndFrog(t *testing.T) {
	s, _ := newStaticRigTestServer(t)
	setBaitRuleSwitch(t, s, "1")
	s.loadRf4Share()
	ctx := t.Context()
	const loc = "旧奥斯特罗格湖"
	for _, exact := range []string{"0", "1"} {
		setBaitRuleTunable(t, s, "bait_exact_only", exact)
		for _, gate := range []string{"0", "1"} {
			setBaitRuleTunable(t, s, "bite_gate_enabled", gate)
			for _, rig := range []int64{1, 12, 4, 17} {
				bait := "fish_pieces"
				want := []string{"a.sleeper", "burbot"}
				reject := []string{"c.carp", "crucian", "g_carp", "b_carp", "carp", "bream", "frog"}
				if rig == 4 || rig == 17 {
					bait = "baitfrog"
					want = []string{"n.pike", "w_catfish", "eel"}
					reject = nil
				}
				c := fishRollContext{loc: evLocOstrog, rigType: rig, baits: []string{bait}, now: weatherTimeAt(12), cache: newFishingRollCache()}
				_, _, byFish, _, _ := s.baitFirstCandidateTable(ctx, c, loc, neutralFishingSkillBonus())
				for _, key := range reject {
					if _, ok := byFish[key]; ok {
						t.Errorf("exact=%s gate=%s rig=%d %s 误放行 %s", exact, gate, rig, bait, key)
					}
				}
				for _, key := range want {
					if byFish[key].Weight <= 0 {
						t.Errorf("exact=%s gate=%s rig=%d %s 缺少 %s", exact, gate, rig, bait, key)
						continue
					}
					c.forcedSpecies = key
					f := s.rollFishWithRules(c.loc, bait, 0, neutralFishingSkillBonus(), c)
					if f == nil || f.Species != key {
						t.Errorf("exact=%s gate=%s rig=%d %s 预抽 %s 后判鱼失败，得到 %+v", exact, gate, rig, bait, key, f)
					}
				}
			}
		}
	}
}

// 常见拟鲤的食谱没有鱼块，用浮钓隔离底钓名单对证据分级的影响。
func TestFishPiecesCompanionFallback(t *testing.T) {
	s, _ := newStaticRigTestServer(t)
	const loc, bait, fish = "旧奥斯特罗格湖", "fish_pieces", "c.roach"
	setBaitShareGate(t, s, "5", "1", "0.2")
	s.loadRf4Share()
	check := func(tier int64, local, want bool) {
		t.Helper()
		cache := newFishingRollCache()
		cache.baitTierLoaded[bait] = true
		cache.baitTiers[bait] = map[string]int64{fish: tier}
		cache.localEvidence[localBaitEvidenceKey{loc: loc, bait: bait}] = map[string]bool{fish: local}
		keys, _ := s.filterFishBaitSet(loc, []string{bait}, []string{fish}, []float64{1}, weatherTimeAt(12), fishRollContext{rigType: 1, cache: cache})
		if (len(keys) > 0) != want {
			t.Errorf("鱼块 tier=%d local=%t 候选=%v，期望入选=%t", tier, local, keys, want)
		}
	}
	check(1, false, false)
	check(1, true, true)
	check(2, false, true)
	setBaitRuleTunable(t, s, "bait_share_strong", "0")
	check(1, false, true)
}
