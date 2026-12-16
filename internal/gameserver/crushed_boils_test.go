package gameserver

import (
	"context"
	"testing"

	"rf4server/internal/proto"
	"rf4server/internal/store"
)

func TestCrushedBoilIconColors(t *testing.T) {
	s, db := newStaticRigTestServer(t)
	ctx := t.Context()
	row, err := s.prepareNewItem(ctx, 1000001, "crushed_boils", "backpack", 1, "")
	if err != nil {
		t.Fatal(err)
	}
	fields, err := FieldsFromJSON(row.FieldsJSON)
	if err != nil {
		t.Fatal(err)
	}
	icon := func(source string, stored uint64) uint64 {
		t.Helper()
		fields[0].Str, fields[1].Num = proto.S(source), ptrU64(stored)
		raw, err := FieldsToJSON(fields)
		if err != nil {
			t.Fatal(err)
		}
		row.FieldsJSON = raw
		tree, err := s.ItemToTree(ctx, row)
		if err != nil {
			t.Fatal(err)
		}
		if row.FieldsJSON != raw {
			t.Fatal("读取图标不应改写库存")
		}
		return u64Of(tree.Fields[1].Num)
	}
	if icon("", 0) != 0 || icon("boils_missing", 0) != 0 || icon("boil_red", 0xff112233) != 0xff112233 {
		t.Fatal("未知来源或已有颜色的库存不应被重染")
	}
	defs, err := db.ListItemDefsByCategory(ctx, catBait)
	if err != nil {
		t.Fatal(err)
	}
	colors := map[uint64]bool{}
	total := 0
	for _, def := range defs {
		if !isBoilItemID(def.ItemID) {
			continue
		}
		total++
		got := icon(def.ItemID, 0)
		want, _ := defAttrU64(def, "gnplnpfnkkj")
		if got == 0 || (want != 0 && got != want) {
			t.Fatalf("%s 碎饵颜色 %#08x，原料颜色 %#08x", def.ItemID, got, want)
		}
		if want == 0 {
			colors[got] = true
		}
	}
	if total == 0 || len(colors) != 6 {
		t.Fatalf("检查 %d 种原料，基础六色仅得到 %d 种颜色", total, len(colors))
	}
	t.Logf("已核对 %d 种原料的碎饵图标色值", total)
}

func TestCrushedBoilsKeepSource(t *testing.T) {
	db := openRecipeTestDB(t)
	s := newSkillsCraftServer(t, db)
	ctx := t.Context()
	const uid = int64(1000001)
	if _, err := db.EnsureProfile(ctx, uid); err != nil {
		t.Fatal(err)
	}
	legacy := economyTestItem(t, s, uid, "crushed_boils", "backpack", 2)
	colors := map[string]uint64{
		"boils_hvz_van12": 0xffffff66,
		"boils_hvz_van16": 0xffffff66,
		"boils_hvz_sc10":  0xffffd966,
		"boil_red":        0xffff0000,
	}
	stacks := map[string]string{}
	for _, id := range []string{"boils_hvz_van12", "boils_hvz_sc10", "boil_red", "boils_hvz_van16", "boils_hvz_van12"} {
		input := economyTestItem(t, s, uid, id, "backpack", 1)
		slots := []craftSlot{{ItemID: "craft_mat_boil", GUID: input.GUID, Species: id}}
		body, ok := hCraft(economyTestCtx(s, uid, craftTreeWithSlots("craft_crushed_boils", slots, 1)))
		if !ok {
			t.Fatal("未处理打碎请求")
		}
		result := decodeTreeValue(t, s, body)
		if u64Of(result.Fields[0].Num) != 1 {
			t.Fatalf("打碎 %s 失败", id)
		}
		check := func(tree *proto.Value, n uint64) string {
			t.Helper()
			if tree.TypeID != 125 || tree.Fields[0].Str == nil || *tree.Fields[0].Str != id {
				t.Fatalf("碎饵没有保留 %s 的原料名称", id)
			}
			if got := u64Of(tree.Fields[1].Num); got != colors[id] {
				t.Fatalf("%s 碎饵图标颜色 = %#08x，期望 %#08x", id, got, colors[id])
			}
			if u64Of(tree.Fields[2].Num) != n || u64Of(tree.Fields[14].Num) != n {
				t.Fatalf("%s 数量应为 %d，实得 %d/%d", id, n, u64Of(tree.Fields[2].Num), u64Of(tree.Fields[14].Num))
			}
			return treeRootGUID(tree)
		}
		guid := check(result.Fields[1].Val.Items[0], 1)
		if guid == "" || guid == legacy.GUID {
			t.Fatal("新碎饵不应并入未知来源的旧堆")
		}
		want := uint64(1)
		if prev := stacks[id]; prev != "" {
			if prev != guid {
				t.Fatal("同种碎饵应叠加")
			}
			want++
		}
		for other, g := range stacks {
			if other != id && g == guid {
				t.Fatalf("%s 和 %s 错误合堆", id, other)
			}
		}
		stacks[id] = guid
		if check(result.Fields[6].Val.Items[0], want) != guid {
			t.Fatal("制作与入包实例不一致")
		}
		row, err := db.GetItemByGUID(ctx, guid)
		if err != nil || row == nil || row.Qty != int64(want) {
			t.Fatalf("库存数量错误 %v %v", row, err)
		}
		tree, err := s.ItemToTree(ctx, row)
		if err != nil {
			t.Fatal(err)
		}
		check(tree, want)
	}
	mix := economyTestItem(t, s, uid, "mix_combi", "backpack", 1)
	slots := []craftSlot{
		{ItemID: "craft_feed_generic_mix_1", GUID: mix.GUID},
		{ItemID: "craft_feed_generic_add_1", GUID: stacks["boil_red"]},
		{ItemID: "craft_feed_generic_add_2", GUID: stacks["boils_hvz_sc10"]},
	}
	body, ok := hCraft(economyTestCtx(s, uid, craftTreeWithSlots("craft_feed_universal", slots, 1)))
	if !ok {
		t.Fatal("未处理窝料制作")
	}
	result := decodeTreeValue(t, s, body)
	if u64Of(result.Fields[0].Num) != 1 {
		t.Fatal("制作窝料失败")
	}
	checkFeed := func(feed *proto.Value) {
		t.Helper()
		adds := feed.Fields[2].Val.Items
		if len(adds) != 2 {
			t.Fatalf("窝料应保留两种碎饵，得到 %d 种", len(adds))
		}
		for i, id := range []string{"boil_red", "boils_hvz_sc10"} {
			if *adds[i].Fields[0].Str != "crushed_boils" || adds[i].Fields[1].Str == nil || *adds[i].Fields[1].Str != id {
				t.Fatalf("窝料中缺少 %s 碎饵", id)
			}
		}
	}
	feed := result.Fields[1].Val.Items[0]
	checkFeed(feed)
	// 两堆碎饵均已用尽，后续 PVA 制作只能从干混合自身恢复来源。
	net := economyTestItem(t, s, uid, "hvz_pva_material", "backpack", 1)
	body, ok = hCraft(economyTestCtx(s, uid, craftTreeWithSlots("craft_feed_pva_s", []craftSlot{
		{ItemID: "craft_mat_feed_dry", GUID: treeRootGUID(feed)},
		{ItemID: "craft_feed_pva_material", GUID: net.GUID},
	}, 1)))
	if !ok {
		t.Fatal("未处理 PVA 制作")
	}
	result = decodeTreeValue(t, s, body)
	if u64Of(result.Fields[0].Num) != 1 {
		t.Fatal("制作 PVA 失败")
	}
	checkFeed(result.Fields[1].Val.Items[0].Fields[1].Val)
}

func setCrushedBoilStack(t *testing.T, s *Server, it *store.Item, source string, qty int64) {
	t.Helper()
	fields, err := FieldsFromJSON(it.FieldsJSON)
	if err != nil {
		t.Fatal(err)
	}
	fields[0].Str = proto.S(source)
	setItemQty(it.WireClass, fields, uint64(qty))
	raw, err := FieldsToJSON(fields)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.DB.UpdateItemFields(context.Background(), it.GUID, raw, qty, it.Durability, it.Workmanship, it.RigGUID); err != nil {
		t.Fatal(err)
	}
	it.FieldsJSON = raw
	it.Qty = qty
}

func TestCrushedBoilsAddToStackSeparatesSource(t *testing.T) {
	db := openRecipeTestDB(t)
	s := newSkillsCraftServer(t, db)
	ctx := t.Context()
	const uid = int64(1000001)
	if _, err := db.EnsureProfile(ctx, uid); err != nil {
		t.Fatal(err)
	}

	sourced := economyTestItem(t, s, uid, "crushed_boils", "backpack", 1)
	setCrushedBoilStack(t, s, sourced, "boil_red", 1)

	rows, err := s.grantItemUnits(ctx, uid, "crushed_boils", "backpack", 3)
	if err != nil || len(rows) != 1 {
		t.Fatalf("grantItemUnits rows=%v err=%v", rows, err)
	}
	unsourced := rows[0]
	if unsourced.GUID == sourced.GUID {
		t.Fatal("后台/礼包发放的无来源碎饵并入了有口味来源的堆")
	}
	source, ok := crushedBoilSource(unsourced.FieldsJSON)
	if !ok || source != "" || unsourced.Qty != 3 {
		t.Fatalf("新无来源碎饵 source=%q ok=%t qty=%d", source, ok, unsourced.Qty)
	}
	old, err := db.GetItemByGUID(ctx, sourced.GUID)
	if err != nil || old.Qty != 1 {
		t.Fatalf("有来源碎饵被改写: %v %v", old, err)
	}

	merged, stacked, err := s.AddToStack(ctx, uid, "crushed_boils", "backpack", 2)
	if err != nil || !stacked || merged.GUID != unsourced.GUID || merged.Qty != 5 {
		t.Fatalf("同无来源碎饵应继续合堆: %+v stacked=%t err=%v", merged, stacked, err)
	}
}

func TestEventStageGiftCrushedBoilCapacityMatchesSource(t *testing.T) {
	db := openRecipeTestDB(t)
	s := newSkillsCraftServer(t, db)
	ctx := t.Context()
	const uid = int64(1000001)
	if _, err := db.EnsureProfile(ctx, uid); err != nil {
		t.Fatal(err)
	}

	limit := bundleQuantityLimit("deckldefiap")
	sourcedFull := economyTestItem(t, s, uid, "crushed_boils", "backpack", 1)
	setCrushedBoilStack(t, s, sourcedFull, "boil_red", limit)
	unsourced := economyTestItem(t, s, uid, "crushed_boils", "backpack", 1)
	setCrushedBoilStack(t, s, unsourced, "", 1)
	if _, err := db.SQL.Exec(`UPDATE item SET slot=0 WHERE guid=?; UPDATE item SET slot=1 WHERE guid=?`,
		sourcedFull.GUID, unsourced.GUID); err != nil {
		t.Fatal(err)
	}

	gift, err := s.prepareNewItem(ctx, uid, "crushed_boils", "backpack", 1, "")
	if err != nil {
		t.Fatal(err)
	}
	tx, err := beginEconomyTx(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	row, err := grantEventStageGiftItemTx(ctx, tx, gift)
	if err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	if row.GUID != unsourced.GUID || row.Qty != 2 {
		t.Fatalf("阶段奖励应并入可容纳的无来源堆: got %s qty=%d want %s qty=2",
			row.GUID, row.Qty, unsourced.GUID)
	}
	var n int
	if err := db.SQL.QueryRowContext(ctx, `SELECT COUNT(*) FROM item WHERE uid=? AND item_id='crushed_boils'`, uid).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 2 {
		t.Fatalf("阶段奖励不应因容量预检选错堆而新建行: count=%d", n)
	}
}
