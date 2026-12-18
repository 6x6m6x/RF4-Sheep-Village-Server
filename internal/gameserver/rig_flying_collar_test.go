package gameserver

import (
	"testing"

	"rf4server/internal/logging"
	"rf4server/internal/proto"
)

func flyingCollarRod(t *testing.T, s *Server) string {
	t.Helper()
	ctx := t.Context()
	rod := economyTestItem(t, s, 1000001, "boatr_10222_SBH80_100", "backpack", 1)
	if !s.rigSetType(ctx, 1000001, rod.GUID, 58) {
		t.Fatal("无法切换到天平钓组")
	}
	paternosterMount(t, s, rod.GUID, 29, "seasinker_30662", 200)
	paternosterMount(t, s, rod.GUID, catHook, "mhook_20923", 250)
	return rod.GUID
}

func TestFlyingCollarFilletSlot(t *testing.T) {
	s, db := newStaticRigTestServer(t)
	ctx := t.Context()
	sess := newProbeSess(s)
	for _, id := range []string{"fb_sf_makrel", "fb_sf_saida", "fb_sf_seld"} {
		t.Run(id, func(t *testing.T) {
			rod := flyingCollarRod(t, s)
			source := economyTestItem(t, s, 1000001, id, "backpack", 3)
			s.mustSetStackCount(t, source, 3)
			tree := rigRequestTree(t, proto.U32(0), proto.Guid(rod), proto.U32(0), proto.Guid(source.GUID), proto.U32(300))
			body, ok := hRodSetComp(&Ctx{Sess: sess, Main: 17, Sub: 2, Tree: tree, DecodeOK: true, Log: logging.Discard()})
			if !ok {
				t.Fatal("17/2 未处理")
			}
			snap := decodeTreeValue(t, s, body)
			if snap.TypeID != 800 || len(snap.Fields[0].Val.Items) != 1 {
				t.Fatal("装配快照缺少拆出的鱼柳")
			}
			child := treeRootGUID(snap.Fields[0].Val.Items[0])
			var updated *proto.Value
			for _, row := range snap.Fields[1].Val.Items {
				if treeRootGUID(row) == rod {
					updated = protoFieldAt(row.Fields, row.Class, csRigObject)
				}
			}
			for name, comps := range map[string]map[int64]rigComp{"17/2": rigCompsOf(updated), "f5": s.storedRigComponents(ctx, rod)} {
				bait := comps[rigCompKey(catBait, 0)]
				if bait.GUID != child || bait.Extra != 300 || comps[rigCompKey(catHook, 0)].Extra != 250 {
					t.Fatalf("%s 鱼柳应在 300，海钩应在 250，实得 %+v", name, comps)
				}
			}
			rows, err := db.ListRigComponents(ctx, rod)
			if err != nil {
				t.Fatal(err)
			}
			var found bool
			for _, c := range rows {
				if c.GUID == child && c.Slot == catBait && c.Extra == 300 {
					found = true
				}
			}
			if !found || mustItem(t, db, source.GUID).Qty != 2 {
				t.Fatal("投影或来源堆数量错误")
			}
			runRodRemove(t, s, sess, rod, uint64(catBait), child, 300)
			if mustItem(t, db, source.GUID).Qty != 3 || len(rigCompKeysOfCategory(s.storedRigComponents(ctx, rod), catBait)) != 0 {
				t.Fatal("拆除鱼柳后应恢复原堆并清空饵位")
			}
		})
	}
}

func TestFlyingCollarLegacyFillet(t *testing.T) {
	s, db := newStaticRigTestServer(t)
	ctx := t.Context()
	rod := flyingCollarRod(t, s)
	source, child := baitTestMount(t, s, rod, "fb_sf_saida", 3, 300)
	// 模拟旧存档：鱼柳已经从背包拆出，但竿实例把它记在普通饵位。
	f5 := rigStoredF5(t, mustItem(t, db, rod))
	for _, item := range f5.Fields[2].Val.Items {
		if item.Fields[1].GuidHex() == child {
			item.Fields[2].Num = ptrU64(350)
		}
	}
	seedRigF5(t, s, rod, f5)
	if got := s.storedRigComponents(ctx, rod)[rigCompKey(catBait, 0)].Extra; got != 350 {
		t.Fatalf("旧档饵位 = %d", got)
	}
	for range 2 {
		if _, err := s.BackfillRigProjections(ctx); err != nil {
			t.Fatal(err)
		}
		bait := s.storedRigComponents(ctx, rod)[rigCompKey(catBait, 0)]
		if bait.GUID != child || bait.Extra != 300 || mustItem(t, db, source).Qty != 2 {
			t.Fatalf("重建投影应保留同一份鱼柳并修复饵位: %+v", bait)
		}
	}
	// 旧版可能还为不存在的第二饵位留下补饵记录，不能覆盖当前鱼柳。
	if err := db.UpsertRodSetting(ctx, rod, "rebait:1", "fb_sf_saida"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.reloadBaitForCast(ctx, 1000001, rod); err != nil {
		t.Fatal(err)
	}
	if got := s.storedRigComponents(ctx, rod)[rigCompKey(catBait, 0)].GUID; got != child {
		t.Fatal("旧第二饵位的请求替换了现有鱼柳")
	}
}

func TestFlyingCollarSwapAndRefill(t *testing.T) {
	s, db := newStaticRigTestServer(t)
	ctx := t.Context()
	rod := flyingCollarRod(t, s)
	sess := newProbeSess(s)
	worm := economyTestItem(t, s, 1000001, "sw_21204_2", "backpack", 1)
	runRodSet(t, s, sess, rod, worm.GUID, 300)
	source, _ := baitTestMount(t, s, rod, "fb_sf_seld", 5, 300)
	if mustItem(t, db, worm.GUID).Container != "backpack" {
		t.Fatal("换成鱼柳时硅胶海虫应退回背包")
	}
	runRodSet(t, s, sess, rod, worm.GUID, 300)
	if mustItem(t, db, source).Qty != 5 {
		t.Fatal("换成硅胶海虫时鱼柳应退回原堆")
	}
	runRodSet(t, s, sess, rod, source, 300)
	baitKey := rigCompKey(catBait, 0)
	child := s.storedRigComponents(ctx, rod)[baitKey].GUID
	for _, event := range []string{"refill", "replace"} {
		if _, err := s.consumeBaitEvent(ctx, 1000001, rod, event, []string{child}, false); err != nil {
			t.Fatal(err)
		}
		if event == "replace" {
			runRodSet(t, s, sess, rod, worm.GUID, 300)
		}
		if _, err := s.reloadBaitForCast(ctx, 1000001, rod); err != nil {
			t.Fatal(err)
		}
		comps := s.storedRigComponents(ctx, rod)
		if event == "refill" {
			next := comps[baitKey]
			if next.Extra != 300 || next.GUID == "" || next.GUID == child || mustItem(t, db, next.GUID).ItemID != "fb_sf_seld" {
				t.Fatalf("鱼柳续装错误: %+v", next)
			}
			child = next.GUID
		} else if comps[rigCompKey(catLure, 0)].GUID != worm.GUID || comps[baitKey].GUID != "" || mustItem(t, db, source).Qty != 3 {
			t.Fatalf("旧补饵记录挤掉新装的海虫或误扣鱼柳: %+v", comps)
		}
	}
}
