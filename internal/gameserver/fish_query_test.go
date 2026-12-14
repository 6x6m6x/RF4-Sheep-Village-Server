package gameserver

import (
	"context"
	"fmt"
	"math"
	"math/rand"
	"strings"
	"testing"
	"time"

	"rf4server/internal/proto"
)

func TestFishQueryMatchesProduction(t *testing.T) {
	t.Setenv("GODEBUG", "randseednop=0")
	for _, fallback := range []bool{false, true} {
		for _, rules := range []string{"0", "1"} {
			name := "database/"
			if fallback {
				name = "pool/"
			}
			t.Run(name+rules, func(t *testing.T) {
				rand.Seed(271828)
				s, db := seedBaitWeightTest(t)
				for key, value := range map[string]string{"fish_bait_rules_enabled": rules, "fish_weather_enabled": rules, "fish_weight_scale": "1.25", "bite_probability": "0.6"} {
					if err := db.TunableSet(t.Context(), key, value, "test"); err != nil {
						t.Fatal(err)
					}
				}
				s.execAdminCmd(&AdminCommand{Op: "reload_tunables"})
				loc := "level_900_rules"
				if fallback {
					loc = "query-fallback"
				}
				bonus := neutralFishingSkillBonus()
				bonus.TrophyLuck = .35
				c := fishRollContext{loc: loc, now: time.Unix(1794096000, 0), cache: newFishingRollCache(), forRig: true, rigType: 1, depthCM: 150, happyBite: .05,
					weather: fishingWeather{known: true, kind: 1, airTemp: 18, previousAirTemp: 18, wind: 2}}
				c.skill = bonus
				q := &fishQueryCapture{fish: "c.roach", grade: 2}
				inspect := c
				inspect.query = q
				if fish := s.rollFishWithRules(loc, "rule_worm", .8, bonus, inspect); fish != nil {
					t.Fatal("inspection generated a fish")
				}
				const attempts = 4000
				matched := 0
				for range attempts {
					fish := s.rollFishWithRules(loc, "rule_worm", .8, bonus, c)
					if fish != nil && fish.Species == q.fish && fish.Grade >= q.grade {
						matched++
					}
				}
				observed := .6 * float64(matched) / attempts
				if q.chance <= 0 || math.Abs(observed-q.chance) > .025 {
					t.Fatalf("estimated=%g observed=%g selection=%g acceptance=%g grade=%g", q.chance, observed, q.selection, q.acceptance, q.gradeShare)
				}
				t.Logf("estimated=%.4f sampled=%.4f", q.chance, observed)
			})
		}
	}
}

func TestFishQueryCaptureUsesWeightsAndBiteGate(t *testing.T) {
	s, db := seedBaitWeightTest(t)
	if err := db.TunableSet(t.Context(), "bite_probability", "0.5", "test"); err != nil {
		t.Fatal(err)
	}
	q := &fishQueryCapture{fish: "c.roach", grade: 1}
	c := fishRollContext{query: q, cache: newFishingRollCache(), forRig: true}
	law := fishWeightLaw{lower: 1, upper: 10000, scale: 1, mass: func(lo, hi float64) float64 { return hi - lo }}
	s.captureFishQuery([]string{"c.roach", "frog"}, []float64{3, 1}, map[string]float64{"c.roach": .4, "frog": .8}, true, neutralFishingSkillBonus(), c, true, func(string) fishWeightLaw { return law })
	if math.Abs(q.selection-.75) > 1e-12 || math.Abs(q.acceptance-.4) > 1e-12 || math.Abs(q.chance-.15) > 1e-12 {
		t.Fatalf("wrong weighted bite probability: %+v", q)
	}
	if math.Abs(q.fishShare-.6) > 1e-12 {
		t.Fatalf("wrong share among successful bites: %g", q.fishShare)
	}
}

func TestFishQueryReadOnlyAndCatalog(t *testing.T) {
	t.Setenv("GODEBUG", "randseednop=0")
	s, db := seedBaitWeightTest(t)
	seedFishQueryFavorite(t, s, db, "常见拟鲤")
	const uid int64 = 1000001
	const mapKey = "level_015_tunguska"
	if _, err := db.SQL.Exec(`UPDATE loc_alias SET alias=? WHERE alias='level_900_rules'`, mapKey); err != nil {
		t.Fatal(err)
	}
	if _, err := db.EnsureProfile(t.Context(), uid); err != nil {
		t.Fatal(err)
	}
	if err := db.SetPlayerLocation(t.Context(), uid, mapKey, mapKey, 11); err != nil {
		t.Fatal(err)
	}
	if _, err := db.SQL.Exec(`INSERT INTO spot_fish(loc,spot,fish_key,catches) VALUES('rules-test','67:57','c.roach',5)`); err != nil {
		t.Fatal(err)
	}
	// query_only rejects writes even when they would be hidden inside a helper.
	db.SQL.SetMaxOpenConns(1)
	if _, err := db.SQL.Exec(`PRAGMA query_only=ON`); err != nil {
		t.Fatal(err)
	}
	rand.Seed(314159)
	wantNext := rand.Int63()
	rand.Seed(314159)
	req := FishQueryRequest{UID: uid, Fish: "c.roach", Map: mapKey, Grade: 3}
	result, err := s.QueryFish(t.Context(), req)
	if err != nil || len(result.Plans) == 0 {
		t.Fatalf("query=%+v err=%v", result, err)
	}
	if rand.Int63() != wantNext {
		t.Fatal("query consumed production random numbers")
	}
	for _, plan := range result.Plans {
		if plan.Map != req.Map || plan.Chance <= 0 || plan.Chance > 1 || plan.CoordinateKind != "region_uniform" || plan.X != nil || plan.Region != nil || len(plan.References) != 0 {
			t.Fatalf("invalid plan or invented world coordinates: %+v", plan)
		}
	}
	if result.Maps != 1 || result.BaitGroups > 48 || result.Evaluated > 96 || result.CandidateRegions != 0 {
		t.Fatalf("query exceeded candidate bounds: %+v", result)
	}
	if key, err := s.resolveFishQuerySpecies(t.Context(), "常见拟鲤"); err != nil || key != "c.roach" {
		t.Fatalf("species=%s err=%v", key, err)
	}
	if key, err := s.resolveFishQueryMap(t.Context(), "rules-test"); err != nil || key != req.Map {
		t.Fatalf("map=%s err=%v", key, err)
	}
	if _, err := s.resolveFishQuerySpecies(t.Context(), "%"); err == nil {
		t.Fatal("punctuation matched a fish")
	}
	if reply := s.fishQueryReply(t.Context(), &Session{Srv: s, Userid: uid}, "常见拟鲤 "+mapKey); !strings.Contains(reply, "爱吃的饵：") || !strings.Contains(reply, "地图：") || strings.Contains(reply, "67:57") || strings.Contains(reply, "区域") || strings.Contains(reply, "【路亚】") {
		t.Fatalf("reply=%s", reply)
	}
	req.Map = ""
	if _, err := s.QueryFish(t.Context(), req); err == nil {
		t.Fatal("query accepted an unbounded map search")
	}
	req.Map, req.Fish = mapKey, "absent-fish"
	if empty, err := s.QueryFish(t.Context(), req); err != nil || len(empty.Plans) != 0 {
		t.Fatalf("absent fish=%+v err=%v", empty, err)
	}
	cancelled, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := s.QueryFish(cancelled, req); err == nil {
		t.Fatal("cancelled query did not stop")
	}
}

func TestFishQueryPlanFamilies(t *testing.T) {
	for rig, want := range map[int64]fishQueryFamily{
		5: fishQueryFamilyLure, 50: fishQueryFamilyLure, 52: fishQueryFamilyLure,
		1: fishQueryFamilyFloat, 21: fishQueryFamilyFloat,
		12: fishQueryFamilyBottom, 55: fishQueryFamilyBottom,
		0: fishQueryFamilyOther,
	} {
		if got := fishQueryFamilyForRig(rig); got != want {
			t.Fatalf("rig %d family=%v want=%v", rig, got, want)
		}
	}
	candidates := []FishQueryPlan{
		{Map: "m", Bait: "lure-low", RigType: 5, TheoreticalPerHour: 10},
		{Map: "m", Bait: "float-1", RigType: 1, TheoreticalPerHour: 40},
		{Map: "m", Bait: "bottom-1", RigType: 12, TheoreticalPerHour: 30},
		{Map: "m", Bait: "lure-high", RigType: 5, TheoreticalPerHour: 90},
		{Map: "m", Bait: "float-2", RigType: 1, TheoreticalPerHour: 50},
		{Map: "m", Bait: "bottom-2", RigType: 12, TheoreticalPerHour: 20},
		{Map: "m", Bait: "lure-mid", RigType: 50, TheoreticalPerHour: 60},
		{Map: "m", Bait: "float-3", RigType: 21, TheoreticalPerHour: 70},
		{Map: "m", Bait: "bottom-3", RigType: 55, TheoreticalPerHour: 80},
		{Map: "m", Bait: "lure-extra", RigType: 51, TheoreticalPerHour: 5},
		{Map: "m", Bait: "float-extra", RigType: 2, TheoreticalPerHour: 4},
		{Map: "m", Bait: "bottom-extra", RigType: 13, TheoreticalPerHour: 3},
	}
	got := selectFishQueryPlans(candidates)
	want := map[fishQueryFamily][]string{
		fishQueryFamilyLure:   {"lure-high", "lure-mid", "lure-low"},
		fishQueryFamilyFloat:  {"float-3", "float-2", "float-1"},
		fishQueryFamilyBottom: {"bottom-3", "bottom-1", "bottom-2"},
	}
	if len(got) != 9 {
		t.Fatalf("selected %d plans; want 9", len(got))
	}
	index := map[fishQueryFamily]int{}
	for _, plan := range got {
		family := fishQueryFamilyForRig(plan.RigType)
		i := index[family]
		if i >= len(want[family]) || plan.Bait != want[family][i] {
			t.Fatalf("family %v plan %d=%q; want %v", family, i, plan.Bait, want[family])
		}
		index[family]++
	}
	duplicate := selectFishQueryPlans([]FishQueryPlan{
		{Map: "m", Bait: "same", RigType: 1, TheoreticalPerHour: 10},
		{Map: "m", Bait: "same", RigType: 1, TheoreticalPerHour: 20},
	})
	if len(duplicate) != 1 || duplicate[0].TheoreticalPerHour != 20 {
		t.Fatalf("duplicate key was not collapsed to its best plan: %+v", duplicate)
	}
}

func TestFishQueryReplyKeepsFamiliesBeforeGlobalLimit(t *testing.T) {
	s, db := seedBaitWeightTest(t)
	seedFishQueryFavorite(t, s, db, "常见拟鲤")
	const uid int64 = 1000001
	const mapKey = "level_015_tunguska"
	if _, err := db.SQL.Exec(`UPDATE loc_alias SET alias=? WHERE alias='level_900_rules'`, mapKey); err != nil {
		t.Fatal(err)
	}
	if _, err := db.EnsureProfile(t.Context(), uid); err != nil {
		t.Fatal(err)
	}
	// Keep every candidate distinct instead of folding equal bait tiers. The
	// added lures then outrank the natural-bait candidates and reproduce the
	// old global top-12 truncation.
	if err := db.TunableSet(t.Context(), "fish_ecology_enabled", "1", "test"); err != nil {
		t.Fatal(err)
	}
	s.execAdminCmd(&AdminCommand{Op: "reload_tunables"})
	for i := 1; i <= 15; i++ {
		baitID := fmt.Sprintf("query_family_lure_%02d", i)
		if _, err := db.SQL.Exec(`INSERT INTO item_def(numeric_id,item_id,category,attrs_json) VALUES(?,?,17,?)`,
			999900+i, baitID, `{"mbemakijdeh":4}`); err != nil {
			t.Fatal(err)
		}
		if _, err := db.SQL.Exec(`INSERT INTO item_catalog(item_id,name_zh) VALUES(?,?)`,
			baitID, fmt.Sprintf("分组测试路亚%02d", i)); err != nil {
			t.Fatal(err)
		}
		if _, err := db.SQL.Exec(`INSERT INTO companion_bait_fish(bait_id,fish_key,tier,evidence) VALUES(?,'c.roach',3,10000)`, baitID); err != nil {
			t.Fatal(err)
		}
	}

	result, err := s.QueryFish(t.Context(), FishQueryRequest{UID: uid, Fish: "c.roach", Map: mapKey, Grade: 1})
	if err != nil {
		t.Fatal(err)
	}
	counts := map[fishQueryFamily]int{}
	lastRate := map[fishQueryFamily]float64{}
	minLureRate, maxBottomRate := math.Inf(1), 0.0
	for _, plan := range result.Plans {
		family := fishQueryFamilyForRig(plan.RigType)
		if family == fishQueryFamilyOther {
			t.Fatalf("unexpected family for rig %d: %+v", plan.RigType, plan)
		}
		if counts[family] >= fishQueryPlansPerFamily {
			t.Fatalf("family %s has more than %d plans: %+v", family.label(), fishQueryPlansPerFamily, result.Plans)
		}
		if previous, ok := lastRate[family]; ok && plan.TheoreticalPerHour > previous+1e-9 {
			t.Fatalf("family %s is not descending: previous=%.6f current=%.6f", family.label(), previous, plan.TheoreticalPerHour)
		}
		lastRate[family] = plan.TheoreticalPerHour
		counts[family]++
		switch family {
		case fishQueryFamilyLure:
			minLureRate = min(minLureRate, plan.TheoreticalPerHour)
		case fishQueryFamilyBottom:
			maxBottomRate = max(maxBottomRate, plan.TheoreticalPerHour)
		}
	}
	if len(result.Plans) > fishQueryPlansLimit {
		t.Fatalf("selected %d plans; limit is %d", len(result.Plans), fishQueryPlansLimit)
	}
	for _, family := range []fishQueryFamily{fishQueryFamilyLure, fishQueryFamilyFloat, fishQueryFamilyBottom} {
		if counts[family] == 0 {
			t.Fatalf("family %s was truncated from the real query path: %+v", family.label(), result.Plans)
		}
	}
	if counts[fishQueryFamilyLure] != fishQueryPlansPerFamily {
		t.Fatalf("top lures were not capped at %d: counts=%+v plans=%+v", fishQueryPlansPerFamily, counts, result.Plans)
	}
	if counts[fishQueryFamilyBottom] == 0 || minLureRate <= maxBottomRate {
		t.Fatalf("fixture did not force lure plans above the retained bottom plan: lureMin=%.3f bottomMax=%.3f", minLureRate, maxBottomRate)
	}

	// 用户定制口径：回复只显示爱吃的饵与地图，不再输出钓组/钓法行。
	reply := s.fishQueryReply(t.Context(), &Session{Srv: s, Userid: uid}, "常见拟鲤 "+mapKey)
	if !strings.HasPrefix(reply, "【常见拟鲤】\n爱吃的饵：") || !strings.Contains(reply, "\n地图：") {
		t.Fatalf("unexpected reply: %s", reply)
	}
	if strings.Contains(reply, "【路亚】") || strings.Contains(reply, "信息仅供参考") {
		t.Fatalf("reply should not show rig families: %s", reply)
	}
}

func TestFishQueryContactAndMailReplay(t *testing.T) {
	s, db := newProgressSrv(t)
	const uid int64 = 1000001
	if _, err := db.EnsureProfile(t.Context(), uid); err != nil {
		t.Fatal(err)
	}
	first := newMailTestSession(t, s, 1, uid)
	second := newMailTestSession(t, s, 2, uid+1)
	first.sess.SetState("channel", map[string]any{"name": "nav1_03"})
	second.sess.SetState("channel", map[string]any{"name": "nav1_03"})
	first.sess.Token = "fish-query-test"
	env := &dlineTestEnv{srv: s, db: db, sess: first.sess}
	members := env.invoke(t, 24, 4, proto.Args524(proto.U32(0), proto.StrVal("")))
	// 用户补丁：联系人含全部角色（不只在线），断言前两项仍是虚拟助手、
	// 且必须包含已建档玩家 uid（离线也可见）。
	if members.Kind != proto.KindU32Arr || len(members.Items) < 3 || members.Items[0].Num != uint64(fishQueryContactUID) || members.Items[1].Num != uint64(gearAssistantUID) {
		t.Fatalf("contact missing from members: %+v", members)
	}
	foundUID := false
	for _, it := range members.Items {
		if it.Num == uint64(uid) {
			foundUID = true
		}
	}
	if !foundUID {
		t.Fatalf("联系人列表缺少已建档玩家 %d: %+v", uid, members)
	}
	card := decodeWrappedBytes(t, env.invoke(t, 24, 19, proto.Args524(proto.U32(uint32(fishQueryContactUID)))))
	if card.TypeID != 2002 || card.Fields[1].StrOr() != fishQueryContactName || card.Fields[3].U32() != 0 {
		t.Fatalf("invalid contact card: %+v", card)
	}
	body, err := proto.EncodeValue(proto.Args524(proto.U32(uint32(fishQueryContactUID)), proto.StrVal("帮助")), s.Table())
	if err != nil {
		t.Fatal(err)
	}
	send := func() {
		s.handleEnvelopePayload(first.sess, proto.BuildRequestEnvelope(601, 19, 1, append(append([]byte(nil), body...), 0)))
		select {
		case response := <-first.envelopes:
			if response.Marker != -2 || response.CallID != 601 || len(response.Body) != 1 || response.Body[0] != 0 {
				t.Fatalf("message acknowledgement must precede reply: %+v", response)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("no message acknowledgement")
		}
	}
	send()
	mails, err := db.MailList(t.Context(), uid, false)
	if err != nil || len(mails) != 1 || mails[0].Sender != fishQueryContactUID || mails[0].Text != fishQueryHelp {
		t.Fatalf("query reply not persisted: mails=%+v err=%v", mails, err)
	}
	assertMailTestNotification(t, first, mails[0])
	assertNoMailTestPush(t, second)
	send()
	assertNoMailTestPush(t, first)
	mails, err = db.MailList(t.Context(), uid, false)
	if err != nil || len(mails) != 1 {
		t.Fatalf("replay created another reply: mails=%+v err=%v", mails, err)
	}
	var profiles int
	if err := db.SQL.QueryRow(`SELECT COUNT(*) FROM profile WHERE uid=?`, fishQueryContactUID).Scan(&profiles); err != nil || profiles != 0 {
		t.Fatalf("virtual contact created a player account: count=%d err=%v", profiles, err)
	}
}

func TestFishQueryContactDoesNotTakeItems(t *testing.T) {
	env := newDLineTestEnv(t, 1000001)
	// A valid owned item would be transferred by the regular player-mail path.
	seedEconomyItemDef(t, env.db, 9451, "query_mail_item", 27)
	item := economyTestItem(t, env.srv, env.sess.Userid, "query_mail_item", "backpack", 3)
	env.invoke(t, 19, 2, proto.Args524(proto.U32(uint32(fishQueryContactUID)), proto.U32(1), proto.Guid(item.GUID)))
	var qty int
	if err := env.db.SQL.QueryRow(`SELECT qty FROM item WHERE guid=? AND uid=?`, item.GUID, env.sess.Userid).Scan(&qty); err != nil || qty != 3 {
		t.Fatalf("assistant took player items: qty=%d err=%v", qty, err)
	}
}

// 24/4 默认聊天框联系人：查鱼助手对所有玩家可见并置顶；所有角色（含离线）都在列表。
func TestSocialMembersAllPlayersAndAssistantPinned(t *testing.T) {
	s, db := newProgressSrv(t)
	const caller int64 = 1000001
	const offline int64 = 2000002 // 建档但从不建立会话 = 离线玩家
	if _, err := db.EnsureProfile(t.Context(), caller); err != nil {
		t.Fatal(err)
	}
	if _, err := db.EnsureProfile(t.Context(), offline); err != nil {
		t.Fatal(err)
	}
	sess := newMailTestSession(t, s, 1, caller)
	env := &dlineTestEnv{srv: s, db: db, sess: sess.sess}
	members := env.invoke(t, 24, 4, proto.Args524(proto.U32(0), proto.StrVal("")))
	if members.Kind != proto.KindU32Arr || len(members.Items) < 3 {
		t.Fatalf("unexpected members: %+v", members)
	}
	// 查鱼助手置顶首位（对所有玩家可见，不再依赖会员）。
	if members.Items[0].Num != uint64(fishQueryContactUID) {
		t.Fatalf("查鱼助手未置顶: first=%+v", members.Items[0])
	}
	seenCaller, seenOffline := false, false
	for _, it := range members.Items {
		if it.Num == uint64(caller) {
			seenCaller = true
		}
		if it.Num == uint64(offline) {
			seenOffline = true
		}
	}
	if !seenCaller || !seenOffline {
		t.Fatalf("联系人缺少玩家(含离线): caller=%v offline=%v members=%+v", seenCaller, seenOffline, members)
	}
}

func TestFishQueryReplyReadOnDetail(t *testing.T) {
	const uid int64 = 1000001
	env := newDLineTestEnv(t, uid)
	insert := func(owner, sender int64) int64 {
		t.Helper()
		id, err := env.db.MailInsert(t.Context(), owner, sender, 0, "点位", nil)
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	first, second := insert(uid, fishQueryContactUID), insert(uid, fishQueryContactUID)
	gear := insert(uid, gearAssistantUID)
	pending := insert(uid, fishQueryContactUID)
	player := insert(uid, uid+1)
	foreign := insert(uid+1, fishQueryContactUID)
	attachment := insert(uid, fishQueryContactUID)
	if _, err := env.db.SQL.Exec("UPDATE mail SET items_json='[]' WHERE id=?", attachment); err != nil {
		t.Fatal(err)
	}
	// kind 与附件快照是两条独立过滤条件：任一成立都必须保持未读，
	// 否则读一眼详情就会把还没领取的附件藏掉。
	kindOnly := insert(uid, fishQueryContactUID)
	if _, err := env.db.SQL.Exec("UPDATE mail SET kind=1 WHERE id=?", kindOnly); err != nil {
		t.Fatal(err)
	}
	snapshot := insert(uid, gearAssistantUID)
	if _, err := env.db.SQL.Exec("UPDATE mail SET attachment_snapshot_version=1 WHERE id=?", snapshot); err != nil {
		t.Fatal(err)
	}
	unread := func(want int) {
		t.Helper()
		list := env.invoke(t, 19, 6, proto.Args524())
		info := env.invoke(t, 19, 5, proto.Args524())
		if len(list.Items) != want || info.Fields[0].U32() != uint32(want) {
			t.Fatalf("未读列表 %d，计数 %d，期望 %d", len(list.Items), info.Fields[0].U32(), want)
		}
	}
	unread(8)
	for range 2 {
		details := env.invoke(t, 19, 7, proto.Args524(proto.GuidArr([]string{
			mailIDToGUID(first), mailIDToGUID(second), mailIDToGUID(gear), mailIDToGUID(player),
			mailIDToGUID(attachment), mailIDToGUID(kindOnly), mailIDToGUID(snapshot), mailIDToGUID(foreign),
		})))
		if len(details.Items) != 7 || details.Items[0].Fields[0].StrOr() != "点位" {
			t.Fatalf("邮件详情异常: %+v", details)
		}
		unread(5)
	}
	for _, id := range []int64{pending, player, attachment, kindOnly, snapshot, foreign} {
		owner := uid
		if id == foreign {
			owner++
		}
		m, err := env.db.MailGet(t.Context(), owner, id)
		if err != nil || m.Read != 0 {
			t.Fatalf("不应置读 %d: %+v, %v", id, m, err)
		}
	}
	for _, id := range []int64{first, second, gear} {
		m, err := env.db.MailGet(t.Context(), uid, id)
		if err != nil || m.Read != 1 {
			t.Fatalf("应置读 %d: %+v, %v", id, m, err)
		}
	}
}
