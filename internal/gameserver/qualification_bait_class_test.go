package gameserver

// 资格任务饵型口径对齐：面板 5007.Idx10 与 item_def.fopbhlmkcpe 同源。
// 真实饵型（server_data/static.sqlite3）：8=Pop-up 煮饵(boils_*)、9=颗粒(plt_*)、
// 10=人造玉米(crn_*)、17=Zig(zbb_/zbs_*)、2=幼虫、7=昆虫。
// 7002/7102/7201 曾把 17 误当煮饵/颗粒；7202 曾按 zbs 前缀判人造玉米，导致永久不可完成。

import (
	"context"
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"rf4server/internal/config"
	"rf4server/internal/logging"
	"rf4server/internal/store"
)

// qualTestServer 用只含迁移的最小库起服：判定层用例直接构造事件，不依赖 item_def。
func qualTestServer(t *testing.T) (*Server, *store.DB) {
	t.Helper()
	db := openMigratedTestDB(t)
	srv := NewServer(config.Game{Tunnel: config.Tunnel{PSK: "qual-bait-class"}}, logging.Discard(), nil)
	srv.SetDB(db)
	return srv, db
}

// landOnce 在独立服务器上发一个上鱼事件，返回本次有变化的规则集合。
func landOnce(t *testing.T, ev qualificationEvent) map[int64]store.QualificationState {
	t.Helper()
	srv, _ := qualTestServer(t)
	sess := newProbeSess(srv)
	ctx := &Ctx{Sess: sess, Log: logging.Discard()}
	ev.Kind = qevFishLanded
	if ev.CatchGUID == "" {
		ev.CatchGUID = "bait-class-fish"
	}
	return srv.evaluateQualifications(ctx, ev)
}

func TestQualificationBaitClassParity(t *testing.T) {
	cases := []struct {
		name string
		rule int64
		ev   qualificationEvent
		want bool
	}{
		// 7202 仅含人造玉米（饵型 10）+ ≥20kg。
		{"7202 单挂玉米达标", 7202,
			qualificationEvent{WeightG: 20000, Bait: "crn_cb_bfc", BaitCat: 27, BaitClass: 10, BaitSizeMM: 10,
				MountedBait: []mountedBait{{Cat: 27, Class: 10, SizeMM: 10}}}, true},
		{"7202 不足 20kg", 7202,
			qualificationEvent{WeightG: 19999, Bait: "crn_cb_bfc", BaitCat: 27, BaitClass: 10, BaitSizeMM: 10,
				MountedBait: []mountedBait{{Cat: 27, Class: 10, SizeMM: 10}}}, false},
		{"7202 挂 Zig 不算", 7202,
			qualificationEvent{WeightG: 20000, Bait: "zbs_cb_fl_20", BaitCat: 27, BaitClass: 17, BaitSizeMM: 20,
				MountedBait: []mountedBait{{Cat: 27, Class: 17, SizeMM: 20}}}, false},
		{"7202 玉米混挂蛆虫", 7202,
			qualificationEvent{WeightG: 20000, Bait: "crn_cb_bfc", BaitCat: 27, BaitClass: 10, BaitSizeMM: 10,
				MountedBait: []mountedBait{{Cat: 27, Class: 10, SizeMM: 10}, {Cat: 27, Class: 2, SizeMM: 12}}}, false},
		{"7202 无组件快照", 7202,
			qualificationEvent{WeightG: 20000, Bait: "crn_cb_bfc", BaitCat: 27, BaitClass: 10, BaitSizeMM: 10}, false},

		// 7201 仅含 ≤10mm 煮饵/颗粒（饵型 8/9）+ 奖杯。
		{"7201 单挂 10mm 颗粒达标", 7201,
			qualificationEvent{Grade: 3, Bait: "plt_cb_cvr14", BaitCat: 27, BaitClass: 9, BaitSizeMM: 10,
				MountedBait: []mountedBait{{Cat: 27, Class: 9, SizeMM: 10}}}, true},
		{"7201 11mm 超尺寸", 7201,
			qualificationEvent{Grade: 3, Bait: "plt_cb_cvr14", BaitCat: 27, BaitClass: 9, BaitSizeMM: 11,
				MountedBait: []mountedBait{{Cat: 27, Class: 9, SizeMM: 11}}}, false},
		{"7201 Zig 不算", 7201,
			qualificationEvent{Grade: 3, Bait: "zbs_cb_fl_20", BaitCat: 27, BaitClass: 17, BaitSizeMM: 10,
				MountedBait: []mountedBait{{Cat: 27, Class: 17, SizeMM: 10}}}, false},
		{"7201 混挂玉米", 7201,
			qualificationEvent{Grade: 3, Bait: "plt_cb_cvr14", BaitCat: 27, BaitClass: 9, BaitSizeMM: 10,
				MountedBait: []mountedBait{{Cat: 27, Class: 9, SizeMM: 10}, {Cat: 27, Class: 10, SizeMM: 8}}}, false},
		{"7201 第二颗超尺寸", 7201,
			qualificationEvent{Grade: 3, Bait: "plt_cb_cvr14", BaitCat: 27, BaitClass: 9, BaitSizeMM: 10,
				MountedBait: []mountedBait{{Cat: 27, Class: 9, SizeMM: 10}, {Cat: 27, Class: 9, SizeMM: 14}}}, false},

		// 7002 十种味道：饵型 8/9。
		{"7002 颗粒计数", 7002,
			qualificationEvent{Bait: "plt_cb_cvr14", BaitCat: 27, BaitClass: 9}, true},
		{"7002 Pop-up 煮饵计数", 7002,
			qualificationEvent{Bait: "boils_hvz_sc10", BaitCat: 27, BaitClass: 8}, true},
		{"7002 Zig 不算", 7002,
			qualificationEvent{Bait: "zbs_cb_fl_20", BaitCat: 27, BaitClass: 17}, false},

		// 7102 饵型 8/9 + ≥25mm + ≥20kg。
		{"7102 颗粒 25mm 达标", 7102,
			qualificationEvent{WeightG: 20000, Bait: "plt_cb_cvr14", BaitCat: 27, BaitClass: 9, BaitSizeMM: 25}, true},
		{"7102 24mm 不算", 7102,
			qualificationEvent{WeightG: 20000, Bait: "plt_cb_cvr14", BaitCat: 27, BaitClass: 9, BaitSizeMM: 24}, false},
		{"7102 Zig 不算", 7102,
			qualificationEvent{WeightG: 20000, Bait: "zbs_cb_fl_20", BaitCat: 27, BaitClass: 17, BaitSizeMM: 26}, false},

		// 5202 昆虫（饵型 7）+ ≥3kg。
		{"5202 昆虫达标", 5202,
			qualificationEvent{WeightG: 3000, Bait: "cricket", BaitCat: 27, BaitClass: 7}, true},
		{"5202 幼虫不算", 5202,
			qualificationEvent{WeightG: 3000, Bait: "maggot", BaitCat: 27, BaitClass: 2}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ch := landOnce(t, tc.ev)
			if got := ch[tc.rule].RuleID == tc.rule; got != tc.want {
				t.Fatalf("rule %d counted=%v want %v（changed=%v）", tc.rule, got, tc.want, ch)
			}
		})
	}
}

func TestQualificationOnlyBaitFilters(t *testing.T) {
	onlyCorn := qOnlyBait(10)
	cases := []struct {
		name string
		ev   qualificationEvent
		want bool
	}{
		{"单挂玉米", qualificationEvent{MountedBait: []mountedBait{{Cat: 27, Class: 10}}}, true},
		{"两颗玉米", qualificationEvent{MountedBait: []mountedBait{{Cat: 27, Class: 10}, {Cat: 27, Class: 10}}}, true},
		{"混挂蛆虫", qualificationEvent{MountedBait: []mountedBait{{Cat: 27, Class: 10}, {Cat: 27, Class: 2}}}, false},
		{"挂拟饵", qualificationEvent{MountedBait: []mountedBait{{Cat: 27, Class: 10}, {Cat: 17}}}, false},
		{"未知组件", qualificationEvent{MountedBait: []mountedBait{{Cat: 27, Class: 10}, {Cat: mountedBaitUnknown}}}, false},
		{"空挂载", qualificationEvent{}, false},
	}
	for _, tc := range cases {
		if got := onlyCorn(tc.ev); got != tc.want {
			t.Errorf("%s: qOnlyBait(10)=%v want %v", tc.name, got, tc.want)
		}
	}

	onlySmall := qOnlyBaitSizeAtMost(10)
	sizeCases := []struct {
		name string
		ev   qualificationEvent
		want bool
	}{
		{"10mm 与 6mm", qualificationEvent{MountedBait: []mountedBait{{Cat: 27, Class: 9, SizeMM: 10}, {Cat: 27, Class: 9, SizeMM: 6}}}, true},
		{"含 11mm", qualificationEvent{MountedBait: []mountedBait{{Cat: 27, Class: 9, SizeMM: 10}, {Cat: 27, Class: 9, SizeMM: 11}}}, false},
		{"无尺寸组件", qualificationEvent{MountedBait: []mountedBait{{Cat: 27, Class: 9}}}, false},
		{"空挂载", qualificationEvent{}, false},
	}
	for _, tc := range sizeCases {
		if got := onlySmall(tc.ev); got != tc.want {
			t.Errorf("%s: qOnlyBaitSizeAtMost(10)=%v want %v", tc.name, got, tc.want)
		}
	}
}

// 快照层：主饵保持拟饵优先/天然饵取第一个，Mounted 收集钩上全部组件。
func TestQualificationMountedBaitSnapshot(t *testing.T) {
	srv, db := newDetachTestServer(t)
	if err := db.Migrate(); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	uid := int64(1000001)
	mk := func(itemID string) string {
		t.Helper()
		it, err := srv.prepareNewItem(ctx, uid, itemID, "backpack", 1, "")
		if err != nil {
			t.Fatalf("创建 %s: %v", itemID, err)
		}
		if err := srv.DB.InsertItem(ctx, it); err != nil {
			t.Fatalf("入库 %s: %v", itemID, err)
		}
		return it.GUID
	}
	const missingGUID = "deadbeefdeadbeefdeadbeefdeadbeef"
	corn := mk("crn_cb_bfc")  // 27/饵型 10/10mm
	maggot := mk("maggot")    // 27/饵型 2/12mm
	spoon := mk("spoon_2211") // 品类 17 拟饵

	bait := srv.qualificationMountedBait(ctx, strings.Join([]string{corn, maggot, missingGUID}, " "))
	if bait.ID != "crn_cb_bfc" || bait.Cat != 27 || bait.Class != 10 || bait.SizeMM != 10 {
		t.Fatalf("主饵应为首个天然饵玉米，实得 %+v", bait)
	}
	want := []mountedBait{
		{Cat: 27, Class: 10, SizeMM: 10},
		{Cat: 27, Class: 2, SizeMM: 12},
		{Cat: mountedBaitUnknown},
	}
	if !reflect.DeepEqual(bait.Mounted, want) {
		t.Fatalf("组件快照不符:\n got=%+v\nwant=%+v", bait.Mounted, want)
	}

	// 拟饵优先做主饵，但仍完整出现在组件快照里。
	lureFirst := srv.qualificationMountedBait(ctx, strings.Join([]string{maggot, spoon}, " "))
	if lureFirst.Cat != 17 || lureFirst.ID != "spoon_2211" {
		t.Fatalf("拟饵应优先做主饵，实得 %+v", lureFirst)
	}
	if len(lureFirst.Mounted) != 2 || lureFirst.Mounted[0].Cat != 27 || lureFirst.Mounted[1].Cat != 17 {
		t.Fatalf("拟饵场景组件快照不符: %+v", lureFirst.Mounted)
	}
}

func TestFishingFishQualBaitMountedRoundTrip(t *testing.T) {
	in := &RolledFish{
		FishGUID: "fish-down",
		Species:  "common_carp",
		QualBait: qualificationBait{
			ID: "crn_cb_bfc", Cat: 27, Class: 10, SizeMM: 10,
			Mounted: []mountedBait{{Cat: 27, Class: 10, SizeMM: 10}, {Cat: 27, Class: 2, SizeMM: 12}},
		},
	}
	sf := rolledFishToStore(in)
	if len(sf.QualBaitMounted) != 2 {
		t.Fatalf("存入快照应保留全部组件，实得 %+v", sf.QualBaitMounted)
	}
	raw, err := json.Marshal(sf)
	if err != nil {
		t.Fatal(err)
	}
	var back store.FishingFish
	if err := json.Unmarshal(raw, &back); err != nil {
		t.Fatal(err)
	}
	out := rolledFishFromStore(&back)
	if !reflect.DeepEqual(out.QualBait.Mounted, in.QualBait.Mounted) {
		t.Fatalf("往返后组件快照不符:\n got=%+v\nwant=%+v", out.QualBait.Mounted, in.QualBait.Mounted)
	}

	// 旧存档 JSON 没有 qual_bait_mounted，解出来必须为空，交给事件装配回落。
	var old store.FishingFish
	if err := json.Unmarshal([]byte(`{"fish_guid":"old","qual_bait_id":"crn_cb_bfc","qual_bait_cat":27,"qual_bait_class":10,"qual_bait_size_mm":10}`), &old); err != nil {
		t.Fatal(err)
	}
	if old.QualBaitMounted != nil {
		t.Fatalf("旧存档不应解析出组件快照，实得 %+v", old.QualBaitMounted)
	}
}

// 旧存档（缺 qual_bait_mounted）在事件装配处回落成主饵单元素，且能完成 7202。
func TestQualificationEventForCatchMountFallback(t *testing.T) {
	srv, db := newDetachTestServer(t)
	if err := db.Migrate(); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	f := &RolledFish{
		Species: "common_carp", Name: "鲤鱼", WeightG: 25000, FishGUID: "fallback-fish", Grade: 3,
		QualBait: qualificationBait{ID: "crn_cb_bfc", Cat: 27, Class: 10, SizeMM: 10},
	}
	ev := srv.qualificationEventForCatch(ctx, f, 0)
	want := []mountedBait{{Cat: 27, Class: 10, SizeMM: 10}}
	if !reflect.DeepEqual(ev.MountedBait, want) {
		t.Fatalf("旧存档应回落成主饵单元素，实得 %+v", ev.MountedBait)
	}
	sess := newProbeSess(srv)
	ch := srv.evaluateQualifications(&Ctx{Sess: sess, Log: logging.Discard()}, ev)
	if ch[7202].RuleID != 7202 || ch[7202].CompletedTS == 0 {
		t.Fatalf("旧存档回落后 7202 应完成，实得 %+v", ch[7202])
	}
}
