package gameserver

import (
	"math"
	"testing"

	"rf4server/internal/proto"
	"rf4server/internal/store"
)

func assertFeedQuality(t *testing.T, obj *proto.Value, want float64) {
	t.Helper()
	if got := wireFloatForTest(t, obj, csWorkmanship); math.Abs(got-want) > 1e-6 {
		t.Errorf("类型 %d 工艺 = %.3f，预期 %.3f", obj.TypeID, got, want)
	}
	if obj.TypeID == 145 {
		feed := obj.Fields[1].Val
		if feed == nil || feed.TypeID != 120 {
			t.Fatal("PVA 棒缺少干混合快照")
		}
		assertFeedQuality(t, feed, want)
	}
}

func checkStoredFeedQuality(t *testing.T, s *Server, guid string, want float64) *store.Item {
	t.Helper()
	row, err := s.DB.GetItemByGUID(t.Context(), guid)
	if err != nil || row == nil {
		t.Fatalf("读取成品失败 %s: %v", guid, err)
	}
	if math.Abs(row.Workmanship-want) > 1e-6 {
		t.Errorf("%s 库存工艺 = %.3f，预期 %.3f", row.ItemID, row.Workmanship, want)
	}
	fields, err := FieldsFromJSON(row.FieldsJSON)
	if err != nil {
		t.Fatal(err)
	}
	assertFeedQuality(t, proto.Obj(row.WireClass, uint32(row.TypeID), fields...), want)
	tree, err := s.ItemToTree(t.Context(), row)
	if err != nil {
		t.Fatal(err)
	}
	assertFeedQuality(t, tree, want)
	return row
}

func craftAndCheckFeedQuality(t *testing.T, s *Server, uid int64, recipe string, slots []craftSlot, qty uint64, want float64) *store.Item {
	t.Helper()
	body, ok := hCraft(economyTestCtx(s, uid, craftTreeWithSlots(recipe, slots, qty)))
	if !ok || len(body) == 0 {
		t.Fatal("制作请求未处理")
	}
	resp := decodeTreeValue(t, s, body)
	if resp.Fields[0].U32() != 1 || resp.Fields[1].Val == nil || len(resp.Fields[1].Val.Items) != 1 {
		t.Fatalf("%s 制作失败", recipe)
	}
	preview := resp.Fields[1].Val.Items[0]
	assertFeedQuality(t, preview, want)
	guid := treeRootGUID(preview)
	for _, obj := range resp.Fields[6].Val.Items {
		if treeRootGUID(obj) == guid {
			assertFeedQuality(t, obj, want)
			return checkStoredFeedQuality(t, s, guid, want)
		}
	}
	t.Fatal("背包增量缺少成品")
	return nil
}

func TestCraftedFeedQuality(t *testing.T) {
	db := openRecipeTestDB(t)
	s := newSkillsCraftServer(t, db)
	ctx := t.Context()
	for i, tc := range []struct {
		recipe              string
		rank                int64
		mastery, roll, want float64
	}{
		{"craft_feed_dry", 0, 0, 0, .1},
		{"craft_feed_universal", 0, 0, .5, .35},
		{"craft_feed_universal", 0, 100, .5, .55},
		{"craft_feed_dry", 4, 100, 0, .75},
		{"craft_feed_universal", 5, 100, 0, .85},
		{"craft_feed_universal", 5, 100, .6, .95},
		{"craft_feed_dry", 5, 100, .99, 1},
	} {
		uid := int64(44001 + i)
		if _, err := db.EnsureProfile(ctx, uid); err != nil {
			t.Fatal(err)
		}
		if tc.rank > 0 {
			if err := db.SetSkillNode(ctx, uid, 401, tc.rank); err != nil {
				t.Fatal(err)
			}
		}
		if err := db.AddSkillPoints(ctx, uid, craftFeedSkillID, tc.mastery); err != nil {
			t.Fatal(err)
		}
		mix := feedTestSeed(t, s, uid, "mix_combi", 2, nil)
		s.randFloat = fixedRolls(tc.roll, .99)
		row := craftAndCheckFeedQuality(t, s, uid, tc.recipe, []craftSlot{{ItemID: "craft_feed_generic_mix_1", GUID: mix.GUID}}, 2, tc.want)
		if tc.rank > 0 {
			if err := db.DeleteSkillNodes(ctx, uid); err != nil {
				t.Fatal(err)
			}
			checkStoredFeedQuality(t, s, row.GUID, tc.want)
		}
	}
}

func TestCraftedFeedQualityRollback(t *testing.T) {
	db := openRecipeTestDB(t)
	s := newSkillsCraftServer(t, db)
	const uid = int64(1000001)
	if _, err := db.EnsureProfile(t.Context(), uid); err != nil {
		t.Fatal(err)
	}
	mix := feedTestSeed(t, s, uid, "mix_combi", 1, nil)
	// 在独立测试库中模拟扣料后读取技能失败。
	if _, err := db.SQL.Exec(`ALTER TABLE skill_node RENAME TO unavailable_skill_node`); err != nil {
		t.Fatal(err)
	}
	if craftOKSlots(t, s, uid, "craft_feed_dry", []craftSlot{{ItemID: "craft_feed_generic_mix_1", GUID: mix.GUID}}, 1) {
		t.Fatal("读取技能失败却仍制作成功")
	}
	rows, err := db.ListItemsByContainers(t.Context(), uid, []string{"backpack"})
	if err != nil || len(rows) != 1 || rows[0].GUID != mix.GUID || rows[0].Qty != mix.Qty {
		t.Fatalf("失败后未保留原材料或误发成品: %+v %v", rows, err)
	}
}

func TestPVAInheritsSelectedFeedQuality(t *testing.T) {
	db := openRecipeTestDB(t)
	s := newSkillsCraftServer(t, db)
	ctx := t.Context()
	const uid = int64(1000001)
	if _, err := db.EnsureProfile(ctx, uid); err != nil {
		t.Fatal(err)
	}
	rod := baitTestRod(t, s)
	feedTestSeed(t, s, uid, "feed_dry", 60, []string{"mix_combi"})
	dry := feedTestSeed(t, s, uid, "feed_dry", 60, []string{"mix_groundpeas"})
	// 旧快照还是满分。品质取所选原料行，不取同名的另一堆或陈旧的快照。
	if err := db.UpdateItemFields(ctx, dry.GUID, dry.FieldsJSON, dry.Qty, dry.Durability, .6, dry.RigGUID); err != nil {
		t.Fatal(err)
	}
	net := feedTestSeed(t, s, uid, "hvz_pva_material", 60, nil)
	s.randFloat = fixedRolls(.99)
	stick := craftAndCheckFeedQuality(t, s, uid, "craft_feed_pva_s", []craftSlot{
		{ItemID: "craft_mat_feed_dry", GUID: dry.GUID},
		{ItemID: "craft_feed_pva_material", GUID: net.GUID},
	}, 2, .6)
	mount := s.rigSetComponent(ctx, uid, rod, catPVAStick, stick.GUID, 0, rigSetOpts{ParentType: familyRod, EnforceCategory: true, SplitStack: true})
	if mount.Rejected || mount.MountedGUID == "" || mount.MountedGUID == stick.GUID {
		t.Fatal("PVA 拆分挂载失败")
	}
	checkStoredFeedQuality(t, s, mount.MountedGUID, .6)
	if _, err := s.consumeBaitEvent(ctx, uid, rod, "pva-quality", []string{mount.MountedGUID}, true); err != nil {
		t.Fatal(err)
	}
	checkStoredFeedQuality(t, s, stick.GUID, .6)
	if _, err := s.reloadBaitForCast(ctx, uid, rod); err != nil {
		t.Fatal(err)
	}
	components := s.storedRigComponents(ctx, rod)
	keys := rigCompKeysOfCategory(components, catPVAStick)
	if len(keys) != 1 {
		t.Fatal("PVA 续装失败")
	}
	checkStoredFeedQuality(t, s, components[keys[0]].GUID, .6)
}
