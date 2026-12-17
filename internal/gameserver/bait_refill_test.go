package gameserver

import (
	"database/sql"
	"fmt"
	"reflect"
	"testing"

	"rf4server/internal/store"
)

func refillFixture(t *testing.T, fish bool, quantity int64) (*Server, string, string, string, string) {
	t.Helper()
	var s *Server
	var rod, lure, id string
	if fish {
		s, _, rod, lure = marineAttractantRig(t, "pilkr_10212_90340", 50)
		id = "fish_pieces"
	} else {
		s, _ = newRigTestServer(t)
		rod = baitTestRod(t, s)
		baitTestMount(t, s, rod, "feeder_30037", 1, 200)
		mountHookForBaitTest(t, s, rod, 0)
		id = "feed_lesh"
	}
	source, child := baitTestMount(t, s, rod, id, quantity, 0)
	return s, rod, lure, source, child
}

func TestSlotBaitRefillInventoryAndPersistence(t *testing.T) {
	for _, fish := range []bool{false, true} {
		t.Run(fmt.Sprintf("fish=%v", fish), func(t *testing.T) {
			s, rod, lure, source, child := refillFixture(t, fish, 4)
			ctx := t.Context()
			before := s.storedRigComponents(ctx, rod)
			_, original, ok := rigCompKeyForGUID(before, child)
			if !ok {
				t.Fatal("missing mounted bait")
			}
			var hooks []string
			if lure != "" {
				hooks = lureTestHooks(t, s, lure)
			}
			if _, err := s.consumeBaitEvent(ctx, 1000001, rod, "use", []string{child}, !fish); err != nil {
				t.Fatal(err)
			}
			// A fresh server reads pending requests and f5 entirely from persistence.
			restarted := newFishingRecoveryServer(t, s.DB)
			// 来源堆口径（补饵手册 §2/§6）：consume 时来源堆 -1、挂载实例 GUID 不变，
			// 且不写 refill —— 下一抛竿无需补挂，reload 应为空回执。
			change, err := restarted.reloadBaitForCast(ctx, 1000001, rod)
			if err != nil {
				t.Fatal(err)
			}
			if len(change.Updated) != 0 || len(change.Removed) != 0 {
				t.Fatalf("来源堆命中不应补挂: %+v", change)
			}
			after := restarted.storedRigComponents(ctx, rod)
			var mounted string
			for _, c := range after {
				if c.Category == original.Category && c.Extra == original.Extra {
					mounted = c.GUID
				}
			}
			if mounted != child {
				t.Fatalf("挂载实例应保持不变: got=%s want=%s", mounted, child)
			}
			row, err := s.DB.GetItemByGUID(ctx, source)
			if err != nil || row == nil || row.Qty != 2 || baitQuantity(row) != 2 {
				t.Fatalf("source quantity: %+v %v", row, err)
			}
			row, err = s.DB.GetItemByGUID(ctx, mounted)
			if err != nil || row == nil || row.Qty != 1 || row.RigGUID != rod || row.Container != "rig" {
				t.Fatalf("mounted ownership: %+v %v", row, err)
			}
			for _, c := range before {
				if c.GUID == child {
					continue
				}
				_, got, ok := rigCompKeyForGUID(after, c.GUID)
				if !ok || got != c {
					t.Fatalf("other component changed: %+v => %+v", c, got)
				}
			}
			if lure != "" && !reflect.DeepEqual(hooks, lureTestHooks(t, s, lure)) {
				t.Fatal("lure hooks changed")
			}
			projection, err := s.DB.ListRigComponents(ctx, rod)
			if err != nil || len(projection) != len(after) {
				t.Fatalf("projection: %+v %v", projection, err)
			}
			again, err := restarted.reloadBaitForCast(ctx, 1000001, rod)
			if err != nil || len(again.Updated) != 0 || len(again.Removed) != 0 {
				t.Fatalf("repeated refill: %+v %v", again, err)
			}
			if _, err := s.consumeBaitEvent(ctx, 1000001, rod, "use", []string{mounted}, !fish); err != nil {
				t.Fatal(err)
			}
			row, _ = s.DB.GetItemByGUID(ctx, mounted)
			if row == nil || row.Qty != 1 {
				t.Fatal("event replay consumed replacement")
			}
		})
	}
}

func TestDetachElectricReelAfterMarineBaitRefill(t *testing.T) {
	s, rod, _, _, bait := refillFixture(t, true, 4)
	ctx := t.Context()
	const uid = 1000001
	_, reel := baitTestMount(t, s, rod, "elcon_5999", 1, 0)
	_, line := baitTestMount(t, s, rod, "braid_40888", 1, 0)
	if _, err := s.consumeBaitEvent(ctx, uid, rod, "use", []string{bait}, false); err != nil {
		t.Fatal(err)
	}
	if _, err := s.reloadBaitForCast(ctx, uid, rod); err != nil {
		t.Fatal(err)
	}
	if got := rigSlotGUIDs(t, s, rod)[catLine]; got != line {
		t.Errorf("mounted line = %q, want %q", got, line)
	}
	if res := s.rigRemoveComponentInstance(ctx, uid, rod, catReel, reel, 0); res == nil || res.ReturnedTree == nil {
		t.Fatal("electric reel missing from detach result")
	}
	old, err := s.DB.GetItemByGUID(ctx, reel)
	if err != nil || old == nil || old.Container != "backpack" || old.RigGUID != "" {
		t.Fatalf("original reel did not return to backpack: %v", err)
	}
}

func TestReplaceElectricReelAfterBaitOrdering(t *testing.T) {
	s, _ := newRigTestServer(t)
	rod, _, _ := selectedHookMarineRig(t, s, []string{"worm_01", "muckworm"})
	_, reel := baitTestMount(t, s, rod, "elcon_5999", 1, 0)
	if err := s.orderBaitsByHook(t.Context(), 1000001, rod); err != nil {
		t.Fatal(err)
	}
	_, replacement := baitTestMount(t, s, rod, "elcon_6003", 1, 0)
	if got := rigSlotGUIDs(t, s, rod)[catReel]; got != replacement {
		t.Fatalf("replacement reel = %q, want %q", got, replacement)
	}
	old, err := s.DB.GetItemByGUID(t.Context(), reel)
	if err != nil || old == nil || old.Container != "backpack" || old.RigGUID != "" {
		t.Fatalf("original reel did not return to backpack: %v", err)
	}
}

func TestSourceStackInvalidConsumesCurrentAndNoSubstitution(t *testing.T) {
	// 补饵手册 §2：来源堆失效（移出 backpack）时不得按 item_id 找同款替代，
	// 直接消耗当前挂载实例。PVA/窝料不写补挂；鱼片单钩仍写 refill。
	for _, fish := range []bool{false, true} {
		t.Run(fmt.Sprintf("fish=%v", fish), func(t *testing.T) {
			s, rod, _, source, child := refillFixture(t, fish, 4)
			ctx := t.Context()
			if _, err := s.DB.SQL.ExecContext(ctx, `UPDATE item SET container='bank' WHERE guid=?`, source); err != nil {
				t.Fatal(err)
			}
			change, err := s.consumeBaitEvent(ctx, 1000001, rod, "use", []string{child}, !fish)
			if err != nil {
				t.Fatal(err)
			}
			if len(change.Removed) != 1 || change.Removed[0] != child {
				t.Fatalf("来源堆失效应消耗当前挂载实例: %+v", change)
			}
			if containsGUID(change.Updated, source) || containsGUID(change.Removed, source) {
				t.Fatalf("不得触碰已失效来源堆: %+v", change)
			}
			if row, _ := s.DB.GetItemByGUID(ctx, child); row != nil {
				t.Fatal("挂载实例应被消耗")
			}
			// 不找同款替代：另一份同 item_id 的背包堆不应被拆挂。
			if row, _ := s.DB.GetItemByGUID(ctx, source); row == nil || row.Qty != 3 {
				t.Fatalf("失效来源堆数量不应变化: %+v", row)
			}
		})
	}
}

func TestSlotBaitRefillRecipeAndReopen(t *testing.T) {
	s, rod, _, source, child := refillFixture(t, false, 3)
	ctx := t.Context()
	for _, g := range []string{source, child} {
		if _, err := s.DB.SQL.Exec(`INSERT INTO groundbait_recipe(instance_guid,mats_json) VALUES(?,?)`, g, `["corn"]`); err != nil {
			t.Fatal(err)
		}
	}
	other, err := s.CreateItem(ctx, 1000001, "feed_lesh", "backpack", 8)
	if err != nil {
		t.Fatal(err)
	}
	s.setStackCount(ctx, other, 8)
	if _, err := s.consumeBaitEvent(ctx, 1000001, rod, "recipe", []string{child}, true); err != nil {
		t.Fatal(err)
	}
	path := s.DB.Path
	if err := s.DB.Close(); err != nil {
		t.Fatal(err)
	}
	db, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	s.SetDB(db)
	if _, err := s.reloadBaitForCast(ctx, 1000001, rod); err != nil {
		t.Fatal(err)
	}
	row, _ := db.GetItemByGUID(ctx, source)
	if row == nil || row.Qty != 1 {
		t.Fatalf("matching recipe not used: %+v", row)
	}
	row, _ = db.GetItemByGUID(ctx, other.GUID)
	if row == nil || row.Qty != 8 {
		t.Fatalf("unrelated recipe changed: %+v", row)
	}
	for _, c := range s.storedRigComponents(ctx, rod) {
		if c.Category != catGroundbaitMix {
			continue
		}
		var recipe string
		if err := db.SQL.QueryRow(`SELECT mats_json FROM groundbait_recipe WHERE instance_guid=?`, c.GUID).Scan(&recipe); err != nil || recipe != `["corn"]` {
			t.Fatalf("recipe not cloned: %q %v", recipe, err)
		}
	}
}

func TestSlotBaitRefillStandaloneHookAndHookRemoval(t *testing.T) {
	for _, standalone := range []bool{false, true} {
		for _, remove := range []bool{false, true} {
			t.Run(fmt.Sprintf("standalone=%v/remove=%v", standalone, remove), func(t *testing.T) {
				s, rod, lure, source, child := refillFixture(t, true, 3)
				ctx := t.Context()
				hook := ""
				if standalone {
					hook = mountHookForBaitTest(t, s, rod, 0)
					if err := s.DB.UpsertRodSetting(ctx, rod, "bait_hook:"+child, hook); err != nil {
						t.Fatal(err)
					}
				} else {
					hook = s.lureActiveHookGUID(ctx, lure)
				}
				if _, err := s.consumeBaitEvent(ctx, 1000001, rod, "hook", []string{child}, false); err != nil {
					t.Fatal(err)
				}
				if remove {
					if standalone {
						s.rigRemoveItemComponent(ctx, 1000001, rod, hook)
					} else {
						s.lureHookRemove(ctx, 1000001, lure, hook, 250)
					}
				}
				change, err := s.reloadBaitForCast(ctx, 1000001, rod)
				if err != nil {
					t.Fatal(err)
				}
				// 来源堆口径：consume 已扣来源堆 1 份（3→挂载 2→consume 1）；
				// 来源堆命中不写 refill，reload 不补挂，故 remove 与否 source 都是 1。
				want := int64(1)
				if remove && len(change.Updated) != 0 {
					t.Fatal("refilled without hook")
				}
				row, _ := s.DB.GetItemByGUID(ctx, source)
				if row == nil || row.Qty != want {
					t.Fatalf("quantity: %+v want %d", row, want)
				}
			})
		}
	}
}

func TestSlotBaitRefillPVAStaysWithSelectedStack(t *testing.T) {
	s, db := newRigTestServer(t)
	ctx := t.Context()
	const uid = 1000001
	rod := baitTestRod(t, s)
	other, err := s.CreateItem(ctx, uid, "pva_stick_s", "backpack", 5)
	if err != nil {
		t.Fatal(err)
	}
	// 两组都没有材料索引，确保按入库顺序挑选时会误取另一组。
	if _, err := db.SQL.ExecContext(ctx, "UPDATE item SET created_ts=1 WHERE guid=?", other.GUID); err != nil {
		t.Fatal(err)
	}
	source, child := baitTestMount(t, s, rod, "pva_stick_s", 3, 0)
	for i := 1; i <= 3; i++ {
		if _, err := s.consumeBaitEvent(ctx, uid, rod, fmt.Sprintf("pva-%d", i), []string{child}, true); err != nil {
			t.Fatal(err)
		}
		if _, err := s.reloadBaitForCast(ctx, uid, rod); err != nil {
			t.Fatal(err)
		}
		if row, err := db.GetItemByGUID(ctx, other.GUID); err != nil || row == nil || row.Qty != 5 {
			t.Fatalf("cast %d changed another PVA stack: %+v %v", i, row, err)
		}
		comps := s.storedRigComponents(ctx, rod)
		keys := rigCompKeysOfCategory(comps, catPVAStick)
		if i == 3 {
			if len(keys) != 0 {
				t.Fatal("PVA slot should stay empty after the selected stack runs out")
			}
			break
		}
		if len(keys) != 1 {
			t.Fatalf("cast %d: expected one mounted PVA, got %d", i, len(keys))
		}
		child = comps[keys[0]].GUID
		if i == 1 {
			if row, err := db.GetItemByGUID(ctx, child); err != nil || row == nil || splitSourceGUID(row) != source {
				t.Fatalf("wrong PVA source: %+v %v", row, err)
			}
		}
	}
}

func TestSlotBaitRefillPVAMatchesEmbeddedRecipe(t *testing.T) {
	s, db := newRigTestServer(t)
	ctx := t.Context()
	const uid = 1000001
	rod := baitTestRod(t, s)
	makeStack := func(mats ...string) string {
		t.Helper()
		row := feedTestSeed(t, s, uid, "pva_stick_s", 1, []string{"feed_dry", "hvz_pva_material"})
		tx, err := beginEconomyTx(ctx, db)
		if err != nil {
			t.Fatal(err)
		}
		defer tx.Rollback()
		if err := s.savePVARecipeTx(ctx, tx, row, nil, mats); err != nil {
			t.Fatal(err)
		}
		if _, err := tx.ExecContext(ctx, "UPDATE item SET fields_json=? WHERE guid=?", row.FieldsJSON, row.GUID); err != nil {
			t.Fatal(err)
		}
		if err := tx.Commit(); err != nil {
			t.Fatal(err)
		}
		return row.GUID
	}
	other := makeStack("mix_groundcrackers", "feedadds_cookies")
	selected := makeStack("mix_groundpeas", "feedadds_corn", "feedadds_cookies")
	same := makeStack("mix_groundpeas", "feedadds_cookies", "feedadds_corn")
	// 损坏的候选排在可用同款之前，不能阻断补装，也不能被当成同款。
	badFields := makeStack("mix_groundpeas")
	shortFeed := makeStack("mix_groundpeas")
	badMats := feedTestSeed(t, s, uid, "pva_stick_s", 1, []string{"mix_groundpeas"})
	if _, err := db.SQL.ExecContext(ctx, `UPDATE item SET created_ts=1, fields_json=CASE guid
		WHEN ? THEN '{' WHEN ? THEN json_set(fields_json,'$[1].v.fields',json('[]')) ELSE fields_json END
		WHERE guid IN (?,?,?)`, badFields, shortFeed, badFields, shortFeed, badMats.GUID); err != nil {
		t.Fatal(err)
	}
	if _, err := db.SQL.ExecContext(ctx, `UPDATE groundbait_recipe SET mats_json='[' WHERE instance_guid=?`, badMats.GUID); err != nil {
		t.Fatal(err)
	}
	mount := s.rigSetComponent(ctx, uid, rod, catPVAStick, selected, 0,
		rigSetOpts{ParentType: familyRod, EnforceCategory: true, SplitStack: true})
	if mount.Rejected || mount.MountedGUID == "" {
		t.Fatalf("mount PVA: %+v", mount)
	}
	child := mount.MountedGUID
	for i := 0; i < 2; i++ {
		if _, err := s.consumeBaitEvent(ctx, uid, rod, fmt.Sprintf("match-%d", i), []string{child}, true); err != nil {
			t.Fatal(err)
		}
		if _, err := s.reloadBaitForCast(ctx, uid, rod); err != nil {
			t.Fatal(err)
		}
		comps := s.storedRigComponents(ctx, rod)
		keys := rigCompKeysOfCategory(comps, catPVAStick)
		if len(keys) != 1-i {
			t.Fatalf("cast %d: got %d PVA sticks", i, len(keys))
		}
		if i == 0 {
			child = comps[keys[0]].GUID
		}
	}
	if row, err := db.GetItemByGUID(ctx, same); err != sql.ErrNoRows || row != nil {
		t.Fatalf("matching stack not consumed: %+v %v", row, err)
	}
	for _, guid := range []string{other, badFields, shortFeed, badMats.GUID} {
		if row, err := db.GetItemByGUID(ctx, guid); err != nil || row == nil || row.Qty != 1 {
			t.Fatalf("unexpected PVA consumed: %s %+v %v", guid, row, err)
		}
	}
	var pending int
	if err := db.SQL.QueryRowContext(ctx, `SELECT COUNT(*) FROM rod_setting WHERE guid=? AND key LIKE 'refill:%'`, rod).Scan(&pending); err != nil || pending != 0 {
		t.Fatalf("unmatched PVA request retained: %d %v", pending, err)
	}
}

func TestSlotBaitRefillPVACrushedBoilSource(t *testing.T) {
	s, db := newRigTestServer(t)
	feed, err := s.newFeedRecipe(t.Context(), db.SQL, []string{"mix_groundpeas", "crushed_boils"})
	if err != nil {
		t.Fatal(err)
	}
	if len(pvaIngredients(feed)) != 0 {
		t.Fatal("unknown crushed boil source must not match across stacks")
	}
	source := &feed.Fields[2].Val.Items[0].Fields[1]
	red, other := "boil_red", "boils_hvz_sc10"
	source.Str = &red
	first := pvaIngredients(feed)
	source.Str = &other
	second := pvaIngredients(feed)
	if len(first) == 0 || len(second) == 0 || reflect.DeepEqual(first, second) {
		t.Fatal("different crushed boil sources must distinguish PVA recipes")
	}
}

func TestSlotBaitRefillPVALegacyRecipe(t *testing.T) {
	for _, tc := range []struct {
		name, recipe string
		wantMounted  int
	}{
		{"vending", `["mix_groundpeas","feedadds_corn","aroma_vanila","hvz_pva_material"]`, 1},
		{"unknown dry mix", `["feed_dry","hvz_pva_material"]`, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, db := newRigTestServer(t)
			ctx := t.Context()
			const uid = 1000001
			rod := baitTestRod(t, s)
			_, child := baitTestMount(t, s, rod, "pva_stick_s", 1, 0)
			if _, err := s.consumeBaitEvent(ctx, uid, rod, "legacy", []string{child}, true); err != nil {
				t.Fatal(err)
			}
			// 旧记录只存 recipe。候选材料顺序不同，不能直接比较 JSON 字符串。
			if _, err := db.SQL.ExecContext(ctx, `UPDATE rod_setting SET value=json_set(
				json_remove(value,'$.pva_source','$.pva_ingredients'),'$.recipe',?)
				WHERE guid=? AND key LIKE 'refill:%'`, tc.recipe, rod); err != nil {
				t.Fatal(err)
			}
			feedTestSeed(t, s, uid, "pva_stick_s", 1, []string{"aroma_vanila", "feedadds_corn", "mix_groundpeas", "hvz_pva_material"})
			feedTestSeed(t, s, uid, "pva_stick_s", 1, []string{"feed_dry", "hvz_pva_material"})
			if _, err := s.reloadBaitForCast(ctx, uid, rod); err != nil {
				t.Fatal(err)
			}
			keys := rigCompKeysOfCategory(s.storedRigComponents(ctx, rod), catPVAStick)
			if len(keys) != tc.wantMounted {
				t.Fatalf("mounted PVA count: got %d, want %d", len(keys), tc.wantMounted)
			}
		})
	}
}

func TestSlotBaitRefillPVAAndNoSubstitution(t *testing.T) {
	s, _ := newRigTestServer(t)
	ctx := t.Context()
	rod := baitTestRod(t, s)
	source, child := baitTestMount(t, s, rod, "pva_stick", 2, 0)
	if _, err := s.consumeBaitEvent(ctx, 1000001, rod, "pva", []string{child}, true); err != nil {
		t.Fatal(err)
	}
	if _, err := s.reloadBaitForCast(ctx, 1000001, rod); err != nil {
		t.Fatal(err)
	}
	if row, _ := s.DB.GetItemByGUID(ctx, source); row != nil {
		t.Fatal("last source portion was duplicated")
	}
	for _, c := range s.storedRigComponents(ctx, rod) {
		if c.Category != catPVAStick {
			continue
		}
		row, _ := s.DB.GetItemByGUID(ctx, c.GUID)
		// 来源堆已扣空（source 行删除），竿上保留最后一个实例；其 csSplitSource
		// 仍指向已失效来源堆，下次 consume 走兜底直接消耗它，绝不找同款替代。
		if row == nil || row.Qty != 1 {
			t.Fatalf("last portion: %+v", row)
		}
		if _, err := s.consumeBaitEvent(ctx, 1000001, rod, "pva2", []string{c.GUID}, true); err != nil {
			t.Fatal(err)
		}
	}
	other, err := s.CreateItem(ctx, 1000001, "feed_lesh", "backpack", 3)
	if err != nil {
		t.Fatal(err)
	}
	s.setStackCount(ctx, other, 3)
	change, err := s.reloadBaitForCast(ctx, 1000001, rod)
	if err != nil || len(change.Updated) != 0 {
		t.Fatalf("substituted unrelated bait: %+v %v", change, err)
	}
}

func TestSlotBaitRefillSkipsRemovedFeeder(t *testing.T) {
	s, rod, _, source, child := refillFixture(t, false, 3)
	ctx := t.Context()
	if _, err := s.consumeBaitEvent(ctx, 1000001, rod, "feeder", []string{child}, true); err != nil {
		t.Fatal(err)
	}
	for _, c := range s.storedRigComponents(ctx, rod) {
		if c.Category == 31 {
			s.rigRemoveItemComponent(ctx, 1000001, rod, c.GUID)
		}
	}
	change, err := s.reloadBaitForCast(ctx, 1000001, rod)
	if err != nil || len(change.Updated) != 0 {
		t.Fatalf("refilled removed feeder: %+v %v", change, err)
	}
	row, _ := s.DB.GetItemByGUID(ctx, source)
	// 来源堆口径：consume 已扣 1 份（3→挂载 2→consume 1），reload 因来源堆命中不补挂。
	if row == nil || row.Qty != 1 {
		t.Fatalf("source changed: %+v", row)
	}
}

// 同样的原料名称不保证配比相同。整批制作的倍数不应影响续装。
func TestSlotBaitRefillPVAIngredientProportions(t *testing.T) {
	db := openRecipeTestDB(t)
	s := newSkillsCraftServer(t, db)
	ctx := t.Context()
	const uid = int64(1000001)
	if _, err := db.EnsureProfile(ctx, uid); err != nil {
		t.Fatal(err)
	}
	rod := baitTestRod(t, s)
	net := feedTestSeed(t, s, uid, "hvz_pva_material", 3, nil)
	makeStick := func(mats ...string) string {
		t.Helper()
		dry := feedTestSeed(t, s, uid, "feed_dry", 1, mats)
		slots := []craftSlot{
			{ItemID: "craft_mat_feed_dry", GUID: dry.GUID},
			{ItemID: "craft_feed_pva_material", GUID: net.GUID},
		}
		body, ok := hCraft(economyTestCtx(s, uid, craftTreeWithSlots("craft_feed_pva_s", slots, 1)))
		if !ok {
			t.Fatal("未处理制棒请求")
		}
		resp := decodeTreeValue(t, s, body)
		if u64Of(resp.Fields[0].Num) != 1 {
			t.Fatal("制棒失败")
		}
		guid := treeRootGUID(resp.Fields[1].Val.Items[0])
		row, err := db.GetItemByGUID(ctx, guid)
		if err != nil {
			t.Fatal(err)
		}
		// 从每堆只剩最后一根开始，确保下一次补装必须跨堆。
		s.setStackCount(ctx, row, 1)
		return guid
	}
	const mix, add = "mix_groundpeas", "feedadds_bloodworms"
	other := makeStick(mix, add)
	selected := makeStick(mix, add, add)
	same := makeStick(add, add, mix, mix, add, add)
	if _, err := db.SQL.ExecContext(ctx, "UPDATE item SET created_ts=1 WHERE guid=?", other); err != nil {
		t.Fatal(err)
	}
	m := s.rigSetComponent(ctx, uid, rod, catPVAStick, selected, 0,
		rigSetOpts{ParentType: familyRod, EnforceCategory: true, SplitStack: true})
	if m.Rejected || m.MountedGUID == "" {
		t.Fatalf("挂载失败: %+v", m)
	}
	child := m.MountedGUID
	for i := 0; i < 2; i++ {
		if _, err := s.consumeBaitEvent(ctx, uid, rod, fmt.Sprintf("ratio-%d", i), []string{child}, true); err != nil {
			t.Fatal(err)
		}
		if _, err := s.reloadBaitForCast(ctx, uid, rod); err != nil {
			t.Fatal(err)
		}
		if row, err := db.GetItemByGUID(ctx, other); err != nil || row == nil || row.Qty != 1 || row.Container != "backpack" {
			t.Fatalf("第 %d 次续装误用单份红虫配方: %v", i+1, err)
		}
		comps := s.storedRigComponents(ctx, rod)
		keys := rigCompKeysOfCategory(comps, catPVAStick)
		if len(keys) != 1-i {
			t.Fatalf("第 %d 次续装后有 %d 根棒，期望 %d", i+1, len(keys), 1-i)
		}
		if i == 0 {
			if _, err := db.GetItemByGUID(ctx, same); err != sql.ErrNoRows {
				t.Fatalf("等比例的双批库存未被使用: %v", err)
			}
			child = comps[keys[0]].GUID
		}
	}
}

func TestSlotBaitRefillPVASourceQuantities(t *testing.T) {
	mix := [3]string{"mix", "mix_groundpeas", ""}
	red := [3]string{"add", "crushed_boils", "boil_red"}
	other := [3]string{"add", "crushed_boils", "boils_hvz_sc10"}
	const base, crushed, mesh = "mix_groundpeas", "crushed_boils", "hvz_pva_material"
	for _, tc := range []struct {
		name  string
		parts [][3]string
		mats  []string
		want  [][3]string
	}{
		{"同款两份", [][3]string{red, mix}, []string{base, crushed, mesh, crushed}, [][3]string{red, red, mix}},
		{"各一份", [][3]string{red, other, mix}, []string{base, crushed, crushed}, [][3]string{red, other, mix}},
		{"多来源份数不明", [][3]string{red, other, mix}, []string{base, crushed, crushed, crushed}, nil},
		{"旧制作账", [][3]string{red, mix}, []string{"feed_dry", mesh}, [][3]string{red, mix}},
		{"材料记录缺项", [][3]string{red, mix}, []string{base, mesh}, [][3]string{red, mix}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := pvaRefillProportions(tc.parts, tc.mats); !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("续装配方 = %v，期望 %v", got, tc.want)
			}
		})
	}
}
