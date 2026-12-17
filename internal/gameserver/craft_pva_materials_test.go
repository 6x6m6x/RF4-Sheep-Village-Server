package gameserver

import "testing"

func TestPVAMaterialSlots(t *testing.T) {
	db := openRecipeTestDB(t)
	s := newSkillsCraftServer(t, db)
	ctx := t.Context()
	for i, tc := range []struct {
		size    string
		dryEach int64
	}{{"s", 1}, {"m", 2}, {"l", 5}} {
		t.Run(tc.size, func(t *testing.T) {
			uid := int64(1050010 + i)
			if _, err := db.EnsureProfile(ctx, uid); err != nil {
				t.Fatal(err)
			}
			recipe := "craft_feed_pva_" + tc.size
			dry := feedTestSeed(t, s, uid, "feed_dry", 60, []string{"mix_groundpeas"})
			net := feedTestSeed(t, s, uid, "hvz_pva_material", 60, nil)
			thread := feedTestSeed(t, s, uid, "hvz_pva_string", 60, nil)
			stock := func() [4]int64 {
				return [4]int64{
					countOfItem(t, s, ctx, uid, "feed_dry"),
					countOfItem(t, s, ctx, uid, "hvz_pva_material"),
					countOfItem(t, s, ctx, uid, "hvz_pva_string"),
					countOfItem(t, s, ctx, uid, "pva_stick_"+tc.size),
				}
			}
			mix := craftSlot{ItemID: "craft_mat_feed_dry", GUID: dry.GUID}
			mesh := craftSlot{ItemID: "craft_feed_pva_material", GUID: net.GUID}
			for _, bad := range []struct {
				name  string
				slots []craftSlot
			}{
				{"缺干混合", []craftSlot{mesh}},
				{"缺网袋", []craftSlot{mix}},
				{"重复干混合", []craftSlot{mix, mesh, mix}},
				{"两个干混合槽", []craftSlot{mix, mix}},
				{"重复网袋", []craftSlot{mesh, mix, mesh}},
				{"未知网袋槽", []craftSlot{mix, {ItemID: "other", GUID: net.GUID}}},
				{"交换槽位", []craftSlot{{ItemID: mix.ItemID, GUID: net.GUID}, {ItemID: mesh.ItemID, GUID: dry.GUID}}},
				{"网袋错放在干混合槽", []craftSlot{{ItemID: mix.ItemID, GUID: net.GUID}, mesh}},
				{"同类水溶线不能代替网袋", []craftSlot{mix, {ItemID: mesh.ItemID, GUID: thread.GUID}}},
			} {
				t.Run(bad.name, func(t *testing.T) {
					before := stock()
					ok := craftOKSlots(t, s, uid, recipe, bad.slots, 1)
					if after := stock(); ok || after != before {
						t.Errorf("材料不符应整体拒绝，成功=%v，干混合、网袋、水溶线、棒子库存 %v → %v", ok, before, after)
					}
				})
			}
			// 临时网袋 GUID 没有关联库存实例，仍可按静态配方找到同款网袋。
			mesh.GUID = "00112233445566778899aabbccddeeff"
			mesh.Species = "hvz_pva_material"
			before := stock()
			if !craftOKSlots(t, s, uid, recipe, []craftSlot{mesh, mix}, 2) {
				t.Fatal("调换材料顺序并指定临时网袋 GUID 应可制作")
			}
			after := stock()
			if before[0]-after[0] != 2*tc.dryEach || before[1]-after[1] != 2 || before[2] != after[2] || after[3] <= before[3] {
				t.Errorf("调换材料顺序后耗料或产出不符，库存 %v → %v", before, after)
			}
		})
	}
}
