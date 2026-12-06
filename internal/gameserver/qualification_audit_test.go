package gameserver

import (
	"slices"
	"strconv"
	"testing"
	"time"

	"rf4server/internal/logging"
	"rf4server/internal/proto"
	"rf4server/internal/store"
	"rf4server/internal/wiregen"
)

// 期望取自客户端 4.0.25034 的 5007，而非中文任务文案的概括。
func TestQualificationMarineReferenceConditions(t *testing.T) {
	cases := []struct {
		id   int64
		ev   qualificationEvent
		want bool
	}{
		{8202, qualificationEvent{RigType: 52, Species: "atl_cod"}, true},
		{8202, qualificationEvent{RigType: 50, Species: "atl_cod"}, false},
		{8302, qualificationEvent{RigType: 58, Species: "turbot", Grade: 3}, true},
		{8302, qualificationEvent{RigType: 58, Species: "atl_cod", Grade: 3}, false},
		{8402, qualificationEvent{RigType: 50, Species: "p_zubatka", Grade: 3}, true},
		{8403, qualificationEvent{RigType: 57, Species: "sebastes_n", Grade: 3}, true},
		{8403, qualificationEvent{RigType: 57, Species: "sebastes_m", Grade: 3}, true},
		{8601, qualificationEvent{RigType: 50, Species: "halibut_b", Grade: 3}, true},
		{8603, qualificationEvent{RigType: 50, Rarity: 1, Grade: 2}, false},
		{8603, qualificationEvent{RigType: 50, Rarity: 1, Grade: 3}, true},
	}
	for _, tc := range cases {
		for _, rule := range qualificationRules {
			if rule.ID != tc.id {
				continue
			}
			tc.ev.LocLevel, tc.ev.CatchGUID = evLocNorthSea, "reference-fish"
			if got := rule.Counted(tc.ev) != ""; got != tc.want {
				t.Errorf("rule %d event %+v: counted=%v want=%v", tc.id, tc.ev, got, tc.want)
			}
		}
	}
}

func TestQualificationCarpNineBottomHairRigs(t *testing.T) {
	s, db := newDetachTestServer(t)
	if err := db.Migrate(); err != nil {
		t.Fatal(err)
	}
	sess := newProbeSess(s)
	ctx := &Ctx{Sess: sess, Log: logging.Discard()}
	catch := func(rig int64) {
		t.Helper()
		s.evaluateQualifications(ctx, qualificationEvent{
			Kind: qevFishLanded, CatchGUID: "hair-" + strconv.FormatInt(rig, 10),
			Species: "carp", RigType: rig, Grade: 3,
		})
	}
	catch(30) // 浮钓发丝不在任务的九种底部钓组中。
	for i, rig := range []int64{24, 25, 26, 27, 28, 29, 16, 32, 34} {
		catch(rig)
		catch(rig)
		states, err := db.QualificationStates(t.Context(), sess.Userid)
		if err != nil {
			t.Fatal(err)
		}
		st := states[7502]
		if len(st.Counted) != i+1 || (st.CompletedTS > 0) != (i == 8) {
			t.Fatalf("rig %d: got %d/9 complete=%v", rig, len(st.Counted), st.CompletedTS > 0)
		}
	}
}

func TestQualificationEvent12301ExactBiteWindow(t *testing.T) {
	var rule qualificationRuleDef
	for _, r := range qualificationRules {
		if r.ID == 12301 {
			rule = r
		}
	}
	ev := qualificationEvent{CatchGUID: "night-fish", LocLevel: evLocSevDon, WeightG: 3001, IsNight: true}
	if rule.Counted(ev) != "" {
		t.Fatal("legacy snapshot without precise bite time must not use settlement time")
	}
	for _, hour := range []int64{19, 22, 23, 0, 3, 4, 5} {
		ev.BiteUnix = worldDayEpochUnix + 3600 + hour*realSecPerGameHour
		if got, want := rule.Counted(ev) != "", hour >= 23 || hour < 4; got != want {
			t.Errorf("hour %d: counted=%v want=%v", hour, got, want)
		}
	}
	copy := rolledFishFromStore(rolledFishToStore(&RolledFish{BiteUnix: ev.BiteUnix}))
	if copy.BiteUnix != ev.BiteUnix {
		t.Fatal("precise bite time lost on persistence roundtrip")
	}
}

func TestQualificationEventScopeStopsInactiveProgress(t *testing.T) {
	for _, tc := range []struct {
		name          string
		on            bool
		branches      string
		expired, want bool
	}{
		{"off", false, "19", false, false},
		{"other-branch", true, "9", false, false},
		{"expired", true, "19", true, false},
		{"active", true, "19", false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := eventTestServerBranches(t, false, tc.on, tc.branches)
			if err := s.DB.Migrate(); err != nil {
				t.Fatal(err)
			}
			end := time.Now().Unix() + 3600
			if tc.expired {
				end = time.Now().Unix() - 1
			}
			s.tunMu.Lock()
			s.tunCache[eventEndKey] = float64(end)
			s.tunMu.Unlock()
			sess := newProbeSess(s)
			ev := qualificationEvent{Kind: qevFishLanded, CatchGUID: "event-scope", Species: "gudgeon", WeightG: 80, LocLevel: evLocVyunok}
			changed := s.evaluateQualifications(&Ctx{Sess: sess, Log: logging.Discard()}, ev)
			if got := changed[19002].CompletedTS > 0; got != tc.want {
				t.Fatalf("completed=%v want=%v", got, tc.want)
			}
			if len(changed[1001].Counted) != 1 {
				t.Fatal("event switch must not stop permanent qualifications")
			}
		})
	}
}

func TestQualificationEventAlternativesDoNotMix(t *testing.T) {
	s := eventTestServerBranches(t, false, true, "20")
	if err := s.DB.Migrate(); err != nil {
		t.Fatal(err)
	}
	sess := newProbeSess(s)
	ctx := &Ctx{Sess: sess, Log: logging.Discard()}
	catch := func(guid, species string, grade, rarity int64) {
		t.Helper()
		s.evaluateQualifications(ctx, qualificationEvent{
			Kind: qevFishLanded, CatchGUID: guid, Species: species,
			Grade: grade, Rarity: rarity, RodPower: "UL",
		})
	}
	catch("trophy-1", "ordinary", 3, 0)
	catch("rare-1", "rare-a", 2, 1)
	catch("rare-repeat", "rare-a", 2, 1)
	states, err := s.DB.QualificationStates(t.Context(), sess.Userid)
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []int64{20602, 20603} {
		if len(states[id].Counted) != 1 || states[id].CompletedTS != 0 {
			t.Fatalf("rule %d must not combine one trophy with one rare species: %+v", id, states[id])
		}
	}
	// 下次事件从持久化证据恢复：第二种罕见鱼无需达到星。
	catch("rare-2", "rare-b", 1, 2)
	states, err = s.DB.QualificationStates(t.Context(), sess.Userid)
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []int64{20602, 20603} {
		if len(states[id].Counted) != 2 || states[id].CompletedTS == 0 {
			t.Fatalf("rule %d must complete on two distinct rare species: %+v", id, states[id])
		}
	}
	if changed := s.evaluateQualifications(ctx, qualificationEvent{Kind: qevFishLanded, Species: "rare-b", CatchGUID: "rare-2", Rarity: 2, RodPower: "UL"}); changed[20602].RuleID != 0 {
		t.Fatal("completed alternative must not emit repeated progress")
	}
}

// 走完整 14/4，证明额外鱼不仅落库，还把最终资格计数放进客户端响应。
func TestQualificationMarineExtrasSettleAndDeliverProgress(t *testing.T) {
	s, db := newStaticRigTestServer(t)
	defer db.Close()
	sess := newProbeSess(s)
	uid := sess.Userid
	if _, err := db.EnsureProfile(t.Context(), uid); err != nil {
		t.Fatal(err)
	}
	rod, err := s.CreateItem(t.Context(), uid, "boatr_10222_SBH80_100", "backpack", 1)
	if err != nil {
		t.Fatal(err)
	}
	if !s.rigSetType(t.Context(), uid, rod.GUID, 59) {
		t.Fatal("marine rig setup failed")
	}
	fish := make([]*RolledFish, 3)
	for i := range fish {
		fish[i] = &RolledFish{
			FishGUID: qualificationCountedGUID("multi-qualification-" + strconv.Itoa(i)),
			Species:  "atl_cod", Grade: 3, WeightG: 10000,
			LocLevel: evLocNorthSea, BaitsKnown: true,
		}
	}
	fish[0].GearGUID = rod.GUID
	st := s.selectFishingRod(uid, rod.GUID)
	st.mu.Lock()
	st.GearGuid, st.RigType, st.Hooked = rod.GUID, 59, true
	st.Pending, st.Extra = fish[0], fish[1:]
	st.mu.Unlock()
	body, ok := s.fishingEndSettle(&Ctx{Sess: sess, Main: 14, Sub: 4, CallID: 1, ExpectResponse: true, Log: logging.Discard()})
	if !ok {
		t.Fatal("14/4 not handled")
	}
	root, _, err := proto.DecodeValue(body, 0, wiregen.Table())
	if err != nil {
		t.Fatal(err)
	}
	states, err := db.QualificationStates(t.Context(), uid)
	if err != nil {
		t.Fatal(err)
	}
	if len(states[8502].Counted) != 3 || states[8502].CompletedTS == 0 {
		t.Fatalf("three same-species fish must complete 8502: %+v", states[8502])
	}
	assertResponse := func(root *proto.Value) {
		t.Helper()
		for _, counter := range root.Field(3).Val.Field(2).Val.Items {
			id := counter.Field(0)
			if id.U32() == 8502 {
				if len(counter.Field(1).Val.Items) != 3 || *counter.Field(2).Num == 0 {
					t.Fatal("14/4 must deliver final 3/3 progress, not main-fish-only 1/3")
				}
				return
			}
		}
		t.Fatal("14/4 response missing 8502 counter")
	}
	assertResponse(root)
	body, ok = s.fishingEndSettle(&Ctx{Sess: sess, Main: 14, Sub: 4, CallID: 2, ExpectResponse: true, Log: logging.Discard()})
	if !ok {
		t.Fatal("14/4 retry not handled")
	}
	root, _, err = proto.DecodeValue(body, 0, wiregen.Table())
	if err != nil {
		t.Fatal(err)
	}
	assertResponse(root)
	states, err = db.QualificationStates(t.Context(), uid)
	if err != nil || len(states[8502].Counted) != 3 {
		t.Fatalf("14/4 retry changed counted fish: %+v err=%v", states[8502], err)
	}
}

// 5603「用竞赛竿+钓组钓名单内鱼种 32kg 以上」：面板列出的 17 种鲤鱼变种必须都能计数，
// 而名单外的普通鲤鱼 carp 不能计数。改前服务端只判 carp —— 面板列出的鱼一条都不认，
// 反而算进名单里没有的鱼，任务永远做不完。
func TestQualificationMatchRodCarpSpeciesFollowsWireList(t *testing.T) {
	s, db := newDetachTestServer(t)
	if err := db.Migrate(); err != nil {
		t.Fatal(err)
	}
	sess := newProbeSess(s)
	ctx := &Ctx{Sess: sess, Log: logging.Discard()}
	state := func() (int, float64) {
		t.Helper()
		states, err := db.QualificationStates(t.Context(), sess.Userid)
		if err != nil {
			t.Fatal(err)
		}
		return len(states[5603].Counted), states[5603].CompletedTS
	}
	catch := func(guid, species string, weightG int64) map[int64]store.QualificationState {
		t.Helper()
		return s.evaluateQualifications(ctx, qualificationEvent{
			Kind: qevFishLanded, CatchGUID: guid, Species: species,
			WeightG: weightG, RigType: 21, RodType: rodTypeMatch,
		})
	}

	// 名单外的普通鲤鱼不计（32kg 也满足重量）。
	catch("carp-1", "carp", 33000)
	if n, ts := state(); n != 0 || ts != 0 {
		t.Fatalf("5603 不应把名单外的普通鲤鱼算进去，实得 %d/%g", n, ts)
	}
	// 名单内鱼种但不足 32kg 不计。
	catch("din-1", "din_n_carp", 31999)
	if n, _ := state(); n != 0 {
		t.Fatalf("5603 不足 32kg 不应计数，实得 %d", n)
	}
	// 名单内的「C2超级怪胎」与竞赛钓组满足重量即完成。
	if ch := catch("freaks-1", "s_freaks", 32000); ch[5603].CompletedTS == 0 {
		t.Fatalf("5603 名单内 32kg 鱼应完成，实得 %+v", ch[5603])
	}
	if n, ts := state(); n != 1 || ts == 0 {
		t.Fatalf("5603 应为 1/已完成，实得 %d/%g", n, ts)
	}
}

// 3503/5303/7603 的鱼种名单同样按 5007.Idx16 补齐：
// 3503 公告写「任何哲罗鱼」含贝加尔白鲑 b_omul；5303 写「欧鳊或东方欧鳊」；
// 7603 文案列举的 5 种鲤里含丁克斯带形鲤 din_l_carp。
func TestQualificationCarpAndBreamListsFollowWireRules(t *testing.T) {
	s, db := newDetachTestServer(t)
	if err := db.Migrate(); err != nil {
		t.Fatal(err)
	}
	sess := newProbeSess(s)
	ctx := &Ctx{Sess: sess, Log: logging.Discard()}
	state := func(id int64) (int, float64) {
		t.Helper()
		states, err := db.QualificationStates(t.Context(), sess.Userid)
		if err != nil {
			t.Fatal(err)
		}
		return len(states[id].Counted), states[id].CompletedTS
	}
	seq := 0
	catch := func(ev qualificationEvent) {
		t.Helper()
		seq++
		ev.Kind = qevFishLanded
		if ev.CatchGUID == "" {
			ev.CatchGUID = qualificationCountedGUID("wire-list-" + strconv.Itoa(seq))
		}
		s.evaluateQualifications(ctx, ev)
	}

	// 3503：超轻竿钓到的贝加尔白鲑奖杯个体。
	catch(qualificationEvent{Species: "b_omul", RodPower: "UL", Grade: 3})
	if n, ts := state(3503); n != 1 || ts == 0 {
		t.Fatalf("3503 应计入贝加尔白鲑，实得 %d/%g", n, ts)
	}
	// 5303：顺流钓到的东方欧鳊奖杯个体。
	catch(qualificationEvent{Species: "e_bream", Drift: true, Grade: 3, RodType: rodTypeMatch})
	if n, ts := state(5303); n != 1 || ts == 0 {
		t.Fatalf("5303 应计入东方欧鳊，实得 %d/%g", n, ts)
	}
	// 7603：名单 + 奖杯档 + 发丝钓组。5007 F9 是发丝名单、F12=[3,4]，文案亦写
	// trophy 与 any Hair Rig，三者缺一不可。
	catch(qualificationEvent{Species: "n_carp", Grade: 2, RigType: 24})
	if n, _ := state(7603); n != 0 {
		t.Fatalf("7603 未达标个体不应计数，实得 %d", n)
	}
	catch(qualificationEvent{Species: "n_carp", Grade: 3, RigType: 0})
	if n, _ := state(7603); n != 0 {
		t.Fatalf("7603 未装配发丝钓组不应计数，实得 %d", n)
	}
	for _, species := range []string{"n_carp", "r_carp", "l_carp", "m_carp_red"} {
		catch(qualificationEvent{Species: species, Grade: 3, RigType: 24})
	}
	if n, _ := state(7603); n != 4 {
		t.Fatalf("7603 四种奖杯鲤后应为 4，实得 %d", n)
	}
	catch(qualificationEvent{Species: "din_l_carp", Grade: 3, RigType: 24})
	if n, ts := state(7603); n != 5 || ts == 0 {
		t.Fatalf("7603 丁克斯带形鲤应作为第 5 种完成，实得 %d/%g", n, ts)
	}
}

// 分支 7「任何发丝钓组」的名单必须与 5007.Idx9 一致。
// 旧实现把 BottomMethod(16) 与浮钓 PopUp(31) 弄反了：按面板用 16 号发丝钓组钓的鱼
// 不计数，而面板没写的 31 反而计数，玩家按面板做任务会白钓。
func TestQualificationHairRigTypesFollowWire(t *testing.T) {
	s, db := newDetachTestServer(t)
	if err := db.Migrate(); err != nil {
		t.Fatal(err)
	}
	sess := newProbeSess(s)
	ctx := &Ctx{Sess: sess, Log: logging.Discard()}
	land := func(guid, species string, rig int64) map[int64]store.QualificationState {
		t.Helper()
		return s.evaluateQualifications(ctx, qualificationEvent{
			Kind: qevFishLanded, CatchGUID: guid, Species: species, RigType: rig,
		})
	}

	// 5603 之外再验 7001：16 号发丝钓组必须计数。
	if ch := land("hair16", "carp", 16); ch[7001].RuleID == 0 {
		t.Fatal("7001 应计入 BottomMethod(16) 发丝钓组")
	}
	// 31 是浮钓 PopUp，不在 5007 名单里，不应计数。
	before, _ := db.QualificationStates(t.Context(), sess.Userid)
	n := len(before[7001].Counted)
	land("hair31", "tench", 31)
	after, _ := db.QualificationStates(t.Context(), sess.Userid)
	if len(after[7001].Counted) != n {
		t.Fatalf("7001 不应计入 31 号浮钓 PopUp，实得 %d -> %d", n, len(after[7001].Counted))
	}

	// 判定侧的钓组白名单必须与 5007.Idx9 完全一致：直接读 wire 表比对，
	// 不写字面量——否则常量与 5007 漂移时测试仍会通过（名不副实）。
	want := qualificationRuleWireByID[7001].F9
	got := make([]int64, len(hairRigTypes))
	copy(got, hairRigTypes)
	wantI64 := make([]int64, len(want))
	for i, r := range want {
		wantI64[i] = int64(r)
	}
	slices.Sort(got)
	slices.Sort(wantI64)
	if !slices.Equal(got, wantI64) {
		t.Fatalf("hairRigTypes 与 5007.Idx9 不一致:\nserver=%v\nwire=%v", got, wantI64)
	}
}

// 分支 1/2 里文案写死「Lure Rig」「Jig Rig」的任务，5007.Idx9 只给单一钓组，
// 判定侧必须同样只认它——文案里的「Lure」「Jig」是具体钓组名，不是整个收索／
// 汲钩族。逐条遍历全部钓组枚举，计数结果必须与 wire 的 F9 完全一致。
func TestQualificationBranch12RigListsFollowWire(t *testing.T) {
	events := map[int64]qualificationEvent{
		1201: {Species: "taimen", WeightG: 6000, LocLevel: "level_010_belaya"},
		1202: {Species: "sevan_trout", WeightG: 8000},
		1203: {Species: "gc_smelt", Grade: 3},
		1401: {Species: "perch"},
		1503: {Species: "a_salmon", Grade: 3},
		1601: {Species: "nelma", Grade: 3, IsShore: true},
		1602: {Species: "k_salmon", Grade: 3},
		1603: {Species: "taimen", Grade: 3},
		2001: {Species: "perch"},
		2002: {Species: "perch", WeightG: 3000},
		2003: {Species: "e.pikeperch"},
		2101: {Species: "perch"},
		2102: {Species: "perch", WeightG: 6000},
		2201: {Species: "perch"},
		2401: {Species: "perch"},
		2503: {Species: "w_catfish", Grade: 3},
	}
	byID := make(map[int64]qualificationRuleDef, len(qualificationRules))
	for _, r := range qualificationRules {
		byID[r.ID] = r
	}
	for id, ev := range events {
		r, ok := byID[id]
		if !ok {
			t.Fatalf("规则 %d 未注册", id)
		}
		wire := qualificationRuleWireByID[uint64(id)].F9
		want := make(map[int64]bool, len(wire))
		for _, rig := range wire {
			want[int64(rig)] = true
		}
		ev.CatchGUID, ev.Kind = "wire-rig", qevFishLanded
		for rig := int64(0); rig <= 60; rig++ {
			ev.RigType = rig
			got := r.Counted(ev) != ""
			if got != want[rig] {
				t.Fatalf("规则 %d 钓组 %d：计数=%v，5007.Idx9=%v 要求=%v", id, rig, got, wire, want[rig])
			}
		}
	}
}

// 5501 文案写 Hair Rig，5007 只给浮钓发丝(30)；31 浮钓 PopUp 不计。
// 2601「除维基外的汲钩钓组」在 5007 里含 Sbirolino 软饵(20)，服务端必须一并接受。
func TestQualificationRigListsFollowWire(t *testing.T) {
	s, db := newDetachTestServer(t)
	if err := db.Migrate(); err != nil {
		t.Fatal(err)
	}
	sess := newProbeSess(s)
	ctx := &Ctx{Sess: sess, Log: logging.Discard()}
	land := func(guid string, rig int64, grade int64) map[int64]store.QualificationState {
		t.Helper()
		return s.evaluateQualifications(ctx, qualificationEvent{
			Kind: qevFishLanded, CatchGUID: guid, Species: "perch",
			Grade: grade, RigType: rig, RodType: rodTypeMatch,
		})
	}
	// land2 允许指定鱼种：用于按鱼种去重的规则（如 2601 qCountSpecies）做反向断言，
	// 否则同一鱼种会命中去重键，第二次 land 拿到 RuleID=0，断言恒真。
	land2 := func(guid, species string, rig int64, grade int64) map[int64]store.QualificationState {
		t.Helper()
		return s.evaluateQualifications(ctx, qualificationEvent{
			Kind: qevFishLanded, CatchGUID: guid, Species: species,
			Grade: grade, RigType: rig, RodType: rodTypeMatch,
		})
	}

	// 5501：竞赛竿 + 浮钓发丝(30) 奖杯鱼计数；31 不计。
	// 5501 的 F3 是 1，达标后 CompletedTS>0 会短路后续判定，因此反向断言必须先跑，
	// 否则 31 号那次 land 根本不会被判定，断言恒真。
	if ch := land("5501-31", 31, 3); ch[5501].RuleID != 0 {
		t.Fatal("5501 不应接受 31 号浮钓 PopUp（5007 只列 30）")
	}
	if ch := land("5501-30", 30, 3); ch[5501].CompletedTS == 0 {
		t.Fatal("5501 应接受浮钓发丝钓组(30)")
	}

	// 2601：Sbirolino 软饵(20) 在 5007 名单内，奖杯鱼应计数。
	// 2601 用 qCountSpecies 按鱼种去重，拒绝侧必须换一个未计过的鱼种：
	// 若沿用 "perch"，rig=11 即便被接受也会因去重键重复而短路，断言恒真。
	if ch := land("2601-20", 20, 3); ch[2601].RuleID == 0 {
		t.Fatal("2601 应接受 Sbirolino 软饵钓组(20)")
	}
	// 维基(11) 按文案显式排除。用未计过的鱼种，确保真正走到钓组判定。
	if ch := land2("2601-11", "2601-distinct", 11, 3); ch[2601].RuleID != 0 {
		t.Fatal("2601 应排除维基钓组(11)")
	}
}

// 竿型闸门必须作用在计数路径上，而不只是查表结果。
//
// 5007 对 3302/3501/3601 的 F5 都是 [1,2]（纺车+枪柄）。旧实现里
// qualificationRodTypesFor 虽已放行竿型 2，但 Counted 里的 qLightSpinning/qULSpinning
// 硬编码 RodType==1，导致枪柄竿「过了闸门、死在过滤」——面板显示允许、实际白钓。
// 本用例走 evaluateQualifications 完整判定，竿型 2 必须计数、竿型 3 必须拒绝。
func TestQualificationLightSpinningAcceptsCastingRod(t *testing.T) {
	s, db := newDetachTestServer(t)
	if err := db.Migrate(); err != nil {
		t.Fatal(err)
	}
	sess := newProbeSess(s)
	ctx := &Ctx{Sess: sess, Log: logging.Discard()}
	land := func(guid, species string, rod int64, power string) map[int64]store.QualificationState {
		t.Helper()
		return s.evaluateQualifications(ctx, qualificationEvent{
			Kind: qevFishLanded, CatchGUID: guid, Species: species,
			RodType: rod, RodPower: power, WeightG: 12000, Grade: 3,
		})
	}

	// 3302：轻纺车/枪柄、10kg+、奖杯。5007.Idx6=[2] 只列「轻」，UL 不得计数。
	// 同 5501：F3=1，先验拒绝再验达标；顺序反了会被完成状态短路。
	if ch := land("3302-rod3", "perch", rodTypeTelescope, "L"); ch[3302].RuleID != 0 {
		t.Fatal("3302 不应接受手竿(竿型 3)")
	}
	if ch := land("3302-ul", "perch3202ul", rodTypeSpinning, "UL"); ch[3302].RuleID != 0 {
		t.Fatal("3302 不应接受超轻(UL)竿：5007.Idx6 只列「轻」")
	}
	if ch := land("3302-rod2", "perch", rodTypeCasting, "L"); ch[3302].RuleID == 0 {
		t.Fatal("3302 应接受枪柄竿(竿型 2)")
	}

	// 3501：超轻纺车/枪柄、10 种奖杯鱼。5007.Idx6=[1] 只列「超轻」，L 不得计数。
	if ch := land("3501-l", "sp3501L", rodTypeCasting, "L"); ch[3501].RuleID != 0 {
		t.Fatal("3501 不应接受轻(L)竿：5007.Idx6 只列「超轻」")
	}
	// 逐种不同，避免按鱼种去重。
	for i := 0; i < 10; i++ {
		land("3501-"+strconv.Itoa(i), "sp3501_"+strconv.Itoa(i), rodTypeCasting, "UL")
	}
	st, err := db.QualificationStates(t.Context(), sess.Userid)
	if err != nil {
		t.Fatal(err)
	}
	if n := len(st[3501].Counted); n < 10 || st[3501].CompletedTS == 0 {
		t.Fatalf("3501 应接受枪柄竿累计 10 种奖杯鱼，实得 %d/%v", n, st[3501].CompletedTS > 0)
	}

	// 3601：超轻纺车/枪柄、50 种鱼。
	for i := 0; i < 50; i++ {
		land("3601-"+strconv.Itoa(i), "sp3601_"+strconv.Itoa(i), rodTypeCasting, "UL")
	}
	st, err = db.QualificationStates(t.Context(), sess.Userid)
	if err != nil {
		t.Fatal(err)
	}
	if n := len(st[3601].Counted); n < 50 || st[3601].CompletedTS == 0 {
		t.Fatalf("3601 应接受枪柄竿累计 50 种鱼，实得 %d/%v", n, st[3601].CompletedTS > 0)
	}
}

// 7603 文案与 5007 都要求「any Hair Rig」，判定侧必须过滤钓组。
// 旧实现只加了档位、没加钓组，导致不带钓组（rig=0）或任意非发丝钓组都能刷满。
func TestQualification7603RequiresHairRig(t *testing.T) {
	s, db := newDetachTestServer(t)
	if err := db.Migrate(); err != nil {
		t.Fatal(err)
	}
	sess := newProbeSess(s)
	ctx := &Ctx{Sess: sess, Log: logging.Discard()}
	// 每条规则按鱼种去重，用不同鱼种逐次验证钓组维度是否放行。
	species := []string{"n_carp", "r_carp", "l_carp", "m_carp_red", "carp_red", "din_l_carp"}
	i := 0
	land := func(rig int64) map[int64]store.QualificationState {
		t.Helper()
		sp := species[i%len(species)]
		i++
		return s.evaluateQualifications(ctx, qualificationEvent{
			Kind: qevFishLanded, CatchGUID: "7603-rig" + strconv.FormatInt(rig, 10),
			Species: sp, Grade: 3, RigType: rig,
		})
	}
	// 非发丝钓组一律不计：0（未装配）、5、21 都不是 Hair Rig。
	for _, rig := range []int64{0, 5, 21} {
		if ch := land(rig); ch[7603].RuleID != 0 {
			t.Fatalf("7603 不应接受非发丝钓组 rig=%d", rig)
		}
	}
	// 发丝钓组 24 放行。
	if ch := land(24); ch[7603].RuleID == 0 {
		t.Fatal("7603 应接受发丝钓组 rig=24")
	}
}

// 5007 给 2202/2203/2301/2302/2502/2602/3103 的 F9 都含 Sbirolino 软饵(20)，
// 判定侧必须一并接受；而 F9 只给 {6} 的规则不能被顺带放宽。
func TestQualificationJigRulesAcceptSbirolino(t *testing.T) {
	s, db := newDetachTestServer(t)
	if err := db.Migrate(); err != nil {
		t.Fatal(err)
	}
	sess := newProbeSess(s)
	ctx := &Ctx{Sess: sess, Log: logging.Discard()}
	land := func(guid, species string, rig int64, ev qualificationEvent) map[int64]store.QualificationState {
		t.Helper()
		ev.Kind = qevFishLanded
		ev.CatchGUID = guid
		ev.Species = species
		ev.RigType = rig
		return s.evaluateQualifications(ctx, ev)
	}

	// 3103：超轻 + 汲钩/软饵钓组 + 奖杯塘鳢。
	if ch := land("3103-20", "a.sleeper", 20,
		qualificationEvent{RodPower: "UL", Grade: 3}); ch[3103].RuleID == 0 {
		t.Fatal("3103 应接受 Sbirolino 软饵(20)")
	}
	// 2202：7kg+ 狗鱼。
	if ch := land("2202-20", "n.pike", 20,
		qualificationEvent{WeightG: 8000}); ch[2202].RuleID == 0 {
		t.Fatal("2202 应接受 Sbirolino 软饵(20)")
	}
	// 2602：奖杯鳗鱼。
	if ch := land("2602-20", "eel", 20,
		qualificationEvent{Grade: 3}); ch[2602].RuleID == 0 {
		t.Fatal("2602 应接受 Sbirolino 软饵(20)")
	}
	// 反向保护：2001 的 5007 F9 只有 {6}，不能被放宽到 20。
	if ch := land("2001-20", "perch", 20, qualificationEvent{}); ch[2001].RuleID != 0 {
		t.Fatal("2001 的 5007 F9 只列 SimpleJig(6)，不应接受 Sbirolino(20)")
	}
	// 同保护好分支 2 的其它「Jig Rig」任务与分支 1 的「Lure Rig」任务：
	// 它们的 F9 同样只给单一钓组，不能按文案泛化成整个族。
	if ch := land("2002-7", "perch", 7, qualificationEvent{WeightG: 3000}); ch[2002].RuleID != 0 {
		t.Fatal("2002 的 5007 F9 只列 SimpleJig(6)，不应接受 Texas(7)")
	}
	if ch := land("1201-7", "taimen", 7, qualificationEvent{
		WeightG: 6000, LocLevel: "level_010_belaya",
	}); ch[1201].RuleID != 0 {
		t.Fatal("1201 的 5007 F9 只列 Lure(5)，不应接受 Texas(7)")
	}
}

// 1301 文案与 5007 都写「至少四米深」（F20=4.0 米），服务端必须按 400cm 判；
// 旧值写成 300cm，会让 3 米抛投的鱼也计入。
func TestQualification1301DepthIsFourMeters(t *testing.T) {
	s, db := newDetachTestServer(t)
	if err := db.Migrate(); err != nil {
		t.Fatal(err)
	}
	sess := newProbeSess(s)
	ctx := &Ctx{Sess: sess, Log: logging.Discard()}
	land := func(guid string, depthCM int64) map[int64]store.QualificationState {
		t.Helper()
		return s.evaluateQualifications(ctx, qualificationEvent{
			Kind: qevFishLanded, CatchGUID: guid, Species: "perch",
			Grade: 3, Bait: "crank_probe", BaitCat: 17, DepthCM: depthCM,
		})
	}
	if ch := land("1301-300", 300); ch[1301].RuleID != 0 {
		t.Fatal("1301 不应接受 3 米深度（文案与 5007 均为至少 4 米）")
	}
	if ch := land("1301-400", 400); ch[1301].CompletedTS == 0 {
		t.Fatal("1301 应接受 4 米深度")
	}
}

// 分支 3 的硬度档（5007.Idx6）必须与 wire 一致，不能按文案推。
//
// 旧实现里 3001/3002/3101 用 qLight 多收了 UL，3201 用 qLight 多收了 L；
// 3003/3602 用 qUltralight 少收了 L；3302/3501/3601 的过滤器也没按各自 F6 收窄。
// 两边都会造成面板与判定漂移。
//
// 断言用 wire 的 F6 反推允许的硬度集合，避免把具体编码写死在测试里。
// 其余分支 3 规则还叠了鱼种、重量或拟饵条件，因此为每条规则提供能满足其它维度的
// 基线事件，只让硬度维度随 UL/L 改变。
func TestQualificationRodPowerFollowsWire(t *testing.T) {
	// wire 的 Idx6 编码：1=UL 2=L（与 qualificationRodPowerFor 一致）。
	powerName := map[uint32]string{1: "UL", 2: "L"}
	events := map[uint64]qualificationEvent{
		3001: {Species: "rp_species"},
		3002: {Species: "rp_species", WeightG: 20000},
		3003: {Species: "rp_species", Bait: "spinner_test", Grade: 3},
		3101: {Species: "rp_species", WeightG: 20000},
		3201: {Species: "rp_species", WeightG: 20000},
		3302: {Species: "rp_species", Grade: 3, WeightG: 20000},
		3501: {Species: "rp_species", Grade: 3},
		3601: {Species: "rp_species"},
		3602: {Species: "nelma", Grade: 3},
	}
	for _, id := range []uint64{3001, 3002, 3003, 3101, 3201, 3302, 3501, 3601, 3602} {
		wire := qualificationRuleWireByID[id]
		allowed := make(map[string]bool, len(wire.F6))
		for _, p := range wire.F6 {
			if name, ok := powerName[p]; ok {
				allowed[name] = true
			}
		}
		if len(allowed) == 0 {
			t.Fatalf("规则 %d 的 5007.Idx6=%v 无已知硬度编码", id, wire.F6)
		}
		for _, power := range []string{"UL", "L"} {
			s, db := newDetachTestServer(t)
			if err := db.Migrate(); err != nil {
				t.Fatal(err)
			}
			sess := newProbeSess(s)
			ctx := &Ctx{Sess: sess, Log: logging.Discard()}
			ev := events[id]
			ev.Kind, ev.CatchGUID = qevFishLanded, "rp-"+strconv.FormatUint(id, 10)+"-"+power
			ev.RodType, ev.RodPower = rodTypeSpinning, power
			ch := s.evaluateQualifications(ctx, ev)
			got := ch[int64(id)].RuleID != 0
			if got != allowed[power] {
				t.Fatalf("规则 %d 硬度 %s：计数=%v，5007.Idx6=%v 要求=%v",
					id, power, got, wire.F6, allowed[power])
			}
		}
	}
}

// qLOnly 在无硬度尾缀的竿上必须交回 qLightSpinning 判定，不能自己再判一次。
//
// 手竿等没有 "L"/"UL" 尾缀，档位由测试上限推导（qLight/qUltralight 的语义）。
// 若 qLOnly 对空 RodPower 也按测试上限判「轻」，会与 qLight 的超轻阈值打架：
// RodTestMax=10g 时 qLight 判非轻型、qLOnly 判轻型，两条并列后恒为 false，
// 3302 对这类竿永远无法完成——这是本用例要锁住的回归。
func TestQualification3302NoSuffixRodKeepsLegacySemantics(t *testing.T) {
	// 与改动前一致：无后缀竿按测试上限判，<=5g 视为超轻（计入 qLight 的轻型）。
	for _, tc := range []struct {
		name    string
		testMax float64
		want    bool
	}{
		{"无后缀 3g 超轻", 3, true},
		{"无后缀 5g 超轻", 5, true},
		{"无后缀 10g 非超轻", 10, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, db := newDetachTestServer(t)
			if err := db.Migrate(); err != nil {
				t.Fatal(err)
			}
			sess := newProbeSess(s)
			ctx := &Ctx{Sess: sess, Log: logging.Discard()}
			ch := s.evaluateQualifications(ctx, qualificationEvent{
				Kind: qevFishLanded, CatchGUID: "nosuffix",
				Species: "rp_nosuffix", Grade: 3, RodType: rodTypeSpinning,
				RodTestMax: tc.testMax, WeightG: 20000,
			})
			if got := ch[3302].RuleID != 0; got != tc.want {
				t.Fatalf("3302 无后缀竿测试上限 %vg：计数=%v，期望 %v（应沿用 qLight 语义）",
					tc.testMax, got, tc.want)
			}
		})
	}
}
