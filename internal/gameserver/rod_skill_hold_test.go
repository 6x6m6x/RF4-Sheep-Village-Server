package gameserver

import (
	"testing"

	"rf4server/internal/proto"
)

func TestPutRodClearsOnlyHeldSkillBonuses(t *testing.T) {
	db := openSkillCraftTestDB(t)
	s := newSkillsCraftServer(t, db)
	ctx := t.Context()
	const uid = int64(1000001)
	if _, err := db.EnsureProfile(ctx, uid); err != nil {
		t.Fatal(err)
	}
	if _, err := db.SQL.ExecContext(ctx, "UPDATE profile SET level=32 WHERE uid=?", uid); err != nil {
		t.Fatal(err)
	}
	if err := db.AddSkillPoints(ctx, uid, 2, 100); err != nil {
		t.Fatal(err)
	}
	rod, err := s.CreateItem(ctx, uid, "cast_10163_M100HH", "backpack", 1)
	if err != nil {
		t.Fatal(err)
	}
	plain, err := s.CreateItem(ctx, uid, "tele_10012_tl16", "backpack", 1)
	if err != nil {
		t.Fatal(err)
	}
	command := func(main, sub uint8, args ...*proto.Value) *proto.Value {
		t.Helper()
		body, ok := (&handlerBox{srv: s, sess: newProbeSess(s), main: main, sub: sub, tree: proto.Args524(args...)}).invoke(t)
		if !ok {
			t.Fatalf("%d/%d 未处理", main, sub)
		}
		if main == 17 && sub == 8 {
			if len(body) != 0 {
				t.Fatal("放竿不应返回物品数据")
			}
			return nil
		}
		return decodeTreeValue(t, s, body)
	}
	check := func(step string, mastery float32, ranks [3]uint32) {
		t.Helper()
		cat := skillCategoryForTest(t, command(5, 1), 2)
		var got [3]uint32
		for i, node := range []int64{704, 716, 703} {
			got[i] = skillNodeForTest(t, cat, node).Fields[3].U32()
		}
		learned := proto.F32FromBits(cat.Fields[1].U32())
		bonus := proto.F32FromBits(cat.Fields[2].U32())
		if learned != 100 || bonus != mastery || got != ranks {
			t.Errorf("%s 熟练度 %g+%g，节点等级 %v，期望 100+%g、%v", step, learned, bonus, got, mastery, ranks)
		}
	}

	none, equipped := [3]uint32{}, [3]uint32{3, 2, 2}
	check("未持竿", 0, none)
	command(17, 7, proto.Guid(plain.GUID))
	command(17, 7, proto.Guid(rod.GUID))
	check("取竿", 10, equipped)
	command(17, 8, proto.Guid(plain.GUID))
	check("放下另一根竿", 10, equipped)
	command(17, 8, proto.Guid(newFishGUID()))
	check("未知竿的放竿通知", 10, equipped)
	s = newFishingRecoveryServer(t, db)
	check("持竿重连", 10, equipped)
	// 赠级已令 704 显示满级，仍可投入永久点数。重置只退还实际投入。
	before := treeAvailPoints(t, command(5, 1))
	if got := treeAvailPoints(t, command(5, 2, proto.U32(2), proto.U32(704))); got != before-1 {
		t.Fatalf("永久加点后有 %d 点，期望 %d", got, before-1)
	}
	if got := treeAvailPoints(t, command(5, 3, proto.U32(2))); got != before {
		t.Fatalf("重置后有 %d 点，期望 %d", got, before)
	}
	check("持竿重置", 10, equipped)

	command(17, 8, proto.Guid(rod.GUID))
	check("放竿", 0, none)
	s = newFishingRecoveryServer(t, db)
	check("放竿重连", 0, none)
	// 水中的竿继续按实际装备判鱼，显式指定竿时不看手持状态。
	effects, err := s.effectiveFishingSkills(ctx, uid, rod.GUID)
	if err != nil || effects.mastery(2) != 110 || effects.GearNodes[704] != 3 {
		t.Fatalf("放竿后丢失该竿自身的鱼口加成: %+v %v", effects, err)
	}
	command(17, 7, proto.Guid(rod.GUID))
	check("重新取竿", 10, equipped)
	command(17, 7, proto.Guid(plain.GUID))
	check("换普通竿", 0, none)

	// 后台竿的快照可能更新得更晚，不应在重连后被认成手持竿。
	other := s.fishingStateForRod(uid, rod.GUID)
	other.mu.Lock()
	other.DepthCM++
	other.mu.Unlock()
	s = newFishingRecoveryServer(t, db)
	check("普通竿重连", 0, none)

	// 取竿被拒或装备失效后，快照仍保留原竿键，但已清空有效装备。
	command(17, 7, proto.Guid(rod.GUID))
	st := s.fishingStateForRod(uid, rod.GUID)
	st.mu.Lock()
	st.GearGuid = ""
	st.mu.Unlock()
	check("装备失效", 0, none)
	s = newFishingRecoveryServer(t, db)
	check("装备失效重连", 0, none)
}
