package gameserver

import (
	"bytes"
	"fmt"
	"math"
	"testing"

	"rf4server/internal/proto"
	"rf4server/internal/wiregen"
)

func checkPVAStringer(t *testing.T, v *proto.Value, bait string, count int, grams float64) {
	t.Helper()
	if v == nil || v.TypeID != 3103 || v.FieldCount() != 18 {
		t.Fatalf("缺少 3103 水溶网实例: %+v", v)
	}
	mass := math.Float32frombits(v.Fields[0].U32())
	if v.Fields[1].StrOr() != bait || v.Fields[2].U32() != uint32(count) || math.Abs(float64(mass)-grams) > 0.001 {
		t.Errorf("水溶网 %q × %d，%g 克，期望 %q × %d，%g 克", v.Fields[1].StrOr(), v.Fields[2].U32(), mass, bait, count, grams)
	}
}

func TestPVAStringerFeederCast(t *testing.T) {
	db := openRecipeTestDB(t)
	s := newSkillsCraftServer(t, db)
	ctx := t.Context()
	const uid = 1000001
	if err := db.SetPlayerLocation(ctx, uid, "level_019_american_pond", "", 0); err != nil {
		t.Fatal(err)
	}
	h := newReceiptTestSession(t, s, 1, "1|2|1000001|stringer")
	send := func(main, sub uint8, call uint32, tree *proto.Value) []byte {
		t.Helper()
		body, err := proto.EncodeValue(tree, s.Table())
		if err != nil {
			t.Fatal(err)
		}
		h.send(main, sub, call, body, 0)
		reply := waitReceiptResponse(t, h)
		if reply.Marker != -2 || reply.CallID != call {
			t.Fatalf("%d/%d 失败: %+v", main, sub, reply)
		}
		return reply.Body
	}
	req := func(main, sub uint8, call uint32, args ...*proto.Value) *proto.Value {
		t.Helper()
		return decodeTreeValue(t, s, send(main, sub, call, proto.Args524(args...)))
	}

	// 复现玩家截图的 25 颗香煮成饵。钩上已有两种饵，水溶网单独装配。
	rod, err := s.CreateItem(ctx, uid, "feeder_10091_FM130XH", "backpack", 1)
	if err != nil {
		t.Fatal(err)
	}
	g := rod.GUID
	if !s.rigSetType(ctx, uid, g, 26) {
		t.Fatal("无法安装 Pop-up 钓组")
	}
	if err := s.applyRigBaitMount(ctx, g, 4096); err != nil {
		t.Fatal(err)
	}
	baitTestMount(t, s, g, "spin_5100", 1, 0)
	baitTestMount(t, s, g, "braid_15194", 1, 0)
	baitTestMount(t, s, g, "pyrsinker_30026", 1, 200)
	_, hook := baitTestMount(t, s, g, "clas_20550", 1, 250)
	baitTestMount(t, s, g, "boils_op_str_pu20", 5, 350)
	baitTestMount(t, s, g, "crn_op_sbcr", 5, 351)
	before := s.castDistanceForRig(ctx, uid, g, 26)

	const bait = "boils_cb_bg10" // 单颗 1.5 克
	stack := feedTestSeed(t, s, uid, bait, 30, nil)
	thread := feedTestSeed(t, s, uid, "hvz_pva_string", 2, nil)
	craft := craftTreeWithSlots("craft_pva_stinger_boil_25", []craftSlot{
		{ItemID: "craft_mat_boil", GUID: stack.GUID, Species: bait},
		{ItemID: "craft_feed_pva_material", GUID: thread.GUID, Species: thread.ItemID},
	}, 1)
	craft.ArgItem(0).Fields[4] = proto.FStr("U16STR", proto.S("PVA 水溶网 25"))
	reply := send(9, 1, 1, craft)
	if !bytes.Equal(send(9, 1, 1, craft), reply) {
		t.Fatal("重放制作响应不同")
	}
	result := decodeTreeValue(t, s, reply)
	if result.TypeID != 803 || result.Fields[0].U32() != 1 {
		t.Fatal("制作水溶网失败")
	}
	for _, i := range []int{1, 6} {
		checkPVAStringer(t, result.Field(i).Val.ArgItem(0), bait, 25, 37.5)
	}
	net := result.Field(1).Val.ArgItem(0).Field(5).Hex
	if left := mustItem(t, db, stack.GUID).Qty; left != 5 || mustItem(t, db, thread.GUID).Qty != 1 {
		t.Errorf("制作后香煮成饵剩 %d，期望剩 5 颗和 1 份水溶线", left)
	}
	if mustItem(t, db, net).Qty != 1 {
		t.Fatal("一串应为一个实例")
	}
	inventory := req(4, 5, 2, proto.U32(0), proto.GuidArr([]string{net})).ArgItem(0)
	checkPVAStringer(t, inventory, bait, 25, 37.5)
	if inventory.Fields[3].StrOr() != "PVA 水溶网 25" {
		t.Error("自定义名称丢失")
	}
	mount := req(17, 2, 3, proto.U32(0), proto.Guid(g), proto.U32(0), proto.Guid(net), proto.U32(0))
	found := false
	for _, i := range []int{0, 1} {
		part := mount.Field(i).Val
		for j := 0; j < part.ArgCount(); j++ {
			v := part.ArgItem(j)
			if v.TypeID == 3103 && v.Field(5).Hex == net {
				found = true
				checkPVAStringer(t, v, bait, 25, 37.5)
			}
		}
	}
	if !found || mustItem(t, db, net).RigGUID != g {
		t.Fatal("17/2 没有挂上原串饵")
	}
	if err := s.RepairItemPhysics(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := s.BackfillRigProjections(ctx); err != nil {
		t.Fatal(err)
	}
	checkPVAStringer(t, req(4, 5, 4, proto.U32(0), proto.GuidArr([]string{net})).ArgItem(0), bait, 25, 37.5)
	after := s.castDistanceForRig(ctx, uid, g, 26)
	if delta := after.PayloadWeightG - before.PayloadWeightG; math.Abs(delta-37.5) > 0.001 {
		t.Errorf("挂网载荷增加 %g 克，期望 37.5，分项 %s", delta, after.PayloadParts)
	}
	for _, ready := range []*proto.Value{req(17, 7, 5, proto.Guid(g)), req(14, 1, 6, proto.Guid(g))} {
		if ready.TypeID != 158 || ready.Field(0).Hex != g || ready.Field(3).Hex != hook || !(math.Float32frombits(ready.Fields[1].U32()) > 0) {
			t.Fatal("取竿或备抛时手持钓组无效")
		}
	}
	target := wiregen.MustMakeObj("olieodeoaof", map[int]*proto.Value{0: proto.F32(17.5), 8: proto.U32(1)})
	cast := req(14, 2, 7, proto.Guid(g), target)
	parts := rigCompsOf(cast.Field(0).Val.ArgItem(0).Field(5).Val)
	if parts[catPVAStringer].GUID != net || parts[catHook].GUID != hook || len(rigCompKeysOfCategory(parts, catBait)) != 2 {
		t.Fatalf("14/2 抛投快照丢失水溶网或钩饵: %+v", parts)
	}
	st := s.fishingStateForRod(uid, g)
	st.mu.Lock()
	defer st.mu.Unlock()
	if !st.CastActive || st.CastM != 17.5 {
		t.Errorf("抛投未生效: active=%t distance=%v", st.CastActive, st.CastM)
	}
}

func TestPVAStringerSizes(t *testing.T) {
	db := openRecipeTestDB(t)
	s := newSkillsCraftServer(t, db)
	const uid = 1000001
	if _, err := db.EnsureProfile(t.Context(), uid); err != nil {
		t.Fatal(err)
	}
	feedTestSeed(t, s, uid, "hvz_pva_string", 8, nil)
	for _, tc := range []struct {
		kind, bait string
		grams      float64
	}{
		{"boil", "boils_op_str_pu20", 3.8}, {"pellets", "plt_cb_cvr14", 2},
	} {
		for _, count := range []int{5, 10, 15, 25} {
			recipe := fmt.Sprintf("craft_pva_stinger_%s_%d", tc.kind, count)
			t.Run(recipe, func(t *testing.T) {
				material := feedTestSeed(t, s, uid, tc.bait, int64(count), nil)
				tree := craftTreeWithSlots(recipe, []craftSlot{{ItemID: "craft_mat_" + tc.kind, GUID: material.GUID}}, 1)
				body, ok := hCraft(economyTestCtx(s, uid, tree))
				if !ok {
					t.Fatal("制作未处理")
				}
				reply := decodeTreeValue(t, s, body)
				if reply.Fields[0].U32() != 1 {
					t.Fatal("制作失败")
				}
				removed := reply.Fields[8].Val
				if removed == nil || len(removed.Items) == 0 || removed.Items[0].GuidHex() != material.GUID {
					t.Error("未通知客户端移除耗尽的钓饵")
				}
				v := reply.Field(1).Val.ArgItem(0)
				checkPVAStringer(t, v, tc.bait, count, tc.grams*float64(count))
				fields, err := FieldsFromJSON(mustItem(t, db, v.Field(5).Hex).FieldsJSON)
				if err != nil {
					t.Fatal(err)
				}
				checkPVAStringer(t, proto.Obj("cddbbllbjim", 3103, fields...), tc.bait, count, tc.grams*float64(count))
				if row, _ := db.GetItemByGUID(t.Context(), material.GUID); row != nil {
					t.Error("未扣完选中的钓饵")
				}
			})
		}
	}
}

func TestPVAStringerLegacy(t *testing.T) {
	db := openRecipeTestDB(t)
	s := newSkillsCraftServer(t, db)
	ctx := t.Context()
	const uid = 1000001
	for _, tc := range []struct {
		item, saved, want string
		count             int
		grams             float64
	}{
		{"pvas_b25", "", "boils_cb_bg10", 25, 37.5},
		{"pvas_p10", "", "plt_cb_cvr14", 10, 20},
		{"pvas_b25", "boils_op_str_pu20", "boils_op_str_pu20", 25, 95},
	} {
		t.Run(tc.item+"_"+tc.saved, func(t *testing.T) {
			rod := baitTestRod(t, s)
			stock := feedTestSeed(t, s, uid, tc.want, 30, nil)
			_, net := baitTestMount(t, s, rod, tc.item, 1, 0)
			row := mustItem(t, db, net)
			fields, err := FieldsFromJSON(row.FieldsJSON)
			if err != nil {
				t.Fatal(err)
			}
			fields[0] = proto.FNum("U32", 0)
			fields[1] = proto.FStr("U32N", nil)
			if tc.saved != "" {
				fields[1] = proto.FStr("U32N", proto.S(tc.saved))
			}
			fields[2] = proto.FNum("U32", 0)
			raw, err := FieldsToJSON(fields)
			if err != nil {
				t.Fatal(err)
			}
			if err := db.UpdateItemFields(ctx, net, raw, row.Qty, row.Durability, row.Workmanship, rod); err != nil {
				t.Fatal(err)
			}
			if err := s.RepairItemPhysics(ctx); err != nil {
				t.Fatal(err)
			}
			if _, err := s.BackfillRigProjections(ctx); err != nil {
				t.Fatal(err)
			}
			// 启动修复会归一化容器和时间戳。原料、颗数、重量应保持原值。
			reloaded := mustItem(t, db, net)
			stored, err := FieldsFromJSON(reloaded.FieldsJSON)
			if err != nil {
				t.Fatal(err)
			}
			checkPVAStringer(t, proto.Obj("cddbbllbjim", 3103, stored...), tc.saved, 0, 0)
			got, err := s.ItemToTree(ctx, reloaded)
			if err != nil {
				t.Fatal(err)
			}
			checkPVAStringer(t, got, tc.want, tc.count, tc.grams)
			weight, _, _ := s.castPayloadWeights(ctx, rod)
			if math.Abs(weight-tc.grams) > 0.001 {
				t.Errorf("旧网载荷 %g 克，期望 %g", weight, tc.grams)
			}
			if saved := mustItem(t, db, net); saved.RigGUID != rod || saved.FieldsJSON != reloaded.FieldsJSON {
				t.Error("下发或计算载荷时卸下了旧网或改写了原始字段")
			}
			if mustItem(t, db, stock.GUID).Qty != 30 {
				t.Error("旧网不应追扣饵料")
			}
		})
	}
}

func TestPVAStringerRejectsInvalidMaterials(t *testing.T) {
	db := openRecipeTestDB(t)
	s := newSkillsCraftServer(t, db)
	ctx := t.Context()
	const uid, other = 46000, 46001
	for _, id := range []int64{uid, other} {
		if _, err := db.EnsureProfile(ctx, id); err != nil {
			t.Fatal(err)
		}
	}
	thread := feedTestSeed(t, s, uid, "hvz_pva_string", 1, nil)
	line := craftSlot{ItemID: "craft_feed_pva_material", GUID: thread.GUID, Species: thread.ItemID}
	boils := feedTestSeed(t, s, uid, "boils_cb_bg10", 50, nil)
	short := feedTestSeed(t, s, uid, "boils_cb_bg10", 24, nil)
	pellets := feedTestSeed(t, s, uid, "plt_cb_cvr14", 25, nil)
	foreign := feedTestSeed(t, s, other, "boils_cb_bg10", 25, nil)
	bait := craftSlot{ItemID: "craft_mat_boil", GUID: boils.GUID}
	for _, tc := range []struct {
		name   string
		player int64
		slots  []craftSlot
	}{
		{"只选线", uid, []craftSlot{line}},
		{"选中堆不足25颗", uid, []craftSlot{line, {ItemID: "craft_mat_boil", GUID: short.GUID}}},
		{"缺水溶线", other, []craftSlot{{ItemID: "craft_mat_boil", GUID: foreign.GUID}}},
		{"颗粒串到香煮饵网", uid, []craftSlot{line, {ItemID: "craft_mat_boil", GUID: pellets.GUID}}},
		{"申报型号与实例不符", uid, []craftSlot{line, {ItemID: "craft_mat_boil", GUID: boils.GUID, Species: "boils_op_str_pu20"}}},
		{"重复选饵", uid, []craftSlot{line, bait, bait}},
		{"他人材料", uid, []craftSlot{line, {ItemID: "craft_mat_boil", GUID: foreign.GUID}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if craftOKSlots(t, s, tc.player, "craft_pva_stinger_boil_25", tc.slots, 1) {
				t.Fatal("非法制作成功")
			}
			for guid, qty := range map[string]int64{thread.GUID: 1, boils.GUID: 50, short.GUID: 24, pellets.GUID: 25, foreign.GUID: 25} {
				if mustItem(t, db, guid).Qty != qty {
					t.Error("失败后材料数量变化")
				}
			}
			if countOfItem(t, s, ctx, tc.player, "pvas_b25") != 0 {
				t.Error("失败后仍有产出")
			}
		})
	}
}

func TestPVAStringerVending(t *testing.T) {
	db := openRecipeTestDB(t)
	s := newSkillsCraftServer(t, db)
	ctx := t.Context()
	const uid = 1000001
	if _, err := db.EnsureProfile(ctx, uid); err != nil {
		t.Fatal(err)
	}
	if _, err := db.SQL.Exec("UPDATE profile SET silver=100000 WHERE uid=?", uid); err != nil {
		t.Fatal(err)
	}
	stock := feedTestSeed(t, s, uid, "boils_op_str_pu20", 30, nil)
	tree := vendCraftTree("craft_pva_stinger_boil_25_vend", []craftSlot{
		{ItemID: "craft_feed_pva_material", GUID: "f240a0e29ed5d148bd1574391f593faa", Species: "hvz_pva_string"},
		{ItemID: "craft_mat_boil", GUID: "9f75588faa9c4e8a20b6b8316f02aa13", Species: stock.ItemID},
	}, 1)
	quote, ok := hCraftCost(economyTestCtx(s, uid, tree))
	if !ok {
		t.Fatal("贩卖机询价未处理")
	}
	price := int64(decodeTreeValue(t, s, quote).Fields[1].U32())
	body, ok := hCraft(economyTestCtx(s, uid, tree))
	if !ok {
		t.Fatal("贩卖机制作未处理")
	}
	reply := decodeTreeValue(t, s, body)
	if reply.Fields[0].U32() != 1 {
		t.Fatal("贩卖机制作失败")
	}
	checkPVAStringer(t, reply.Field(1).Val.ArgItem(0), stock.ItemID, 25, 95)
	if price <= 0 || silverOf(t, s, uid) != 100000-price || mustItem(t, db, stock.GUID).Qty != 30 {
		t.Errorf("贩卖机扣款与报价 %d 不一致或误扣背包原料", price)
	}
}
