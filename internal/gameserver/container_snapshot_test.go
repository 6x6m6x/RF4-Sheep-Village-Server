package gameserver

import (
	"bytes"
	"testing"

	"rf4server/internal/proto"
)

// 按夹具指定的实例顺序逐棵对照，避免两个全量入口一起漏件也能通过。
func checkContainerItems(t *testing.T, s *Server, list *proto.Value, want []string) {
	t.Helper()
	if list.Kind != proto.KindArgs || list.ArgCodeStr() != "61" || list.ArgCount() != len(want) {
		t.Fatalf("物品列表应为 args(61) × %d，得到 %s(%s) × %d", len(want), list.Kind, list.ArgCodeStr(), list.ArgCount())
	}
	for i, guid := range want {
		row := mustItem(t, s.DB, guid)
		tree, err := s.ItemToTree(t.Context(), row)
		if err != nil {
			t.Fatal(err)
		}
		expected, err := proto.EncodeValue(tree, s.Table())
		if err != nil {
			t.Fatal(err)
		}
		got := list.Items[i]
		raw, err := proto.EncodeValue(got, s.Table())
		if err != nil || got.Class != row.WireClass || got.Field(fieldIdxByCS(row.WireClass, csGUID)).Hex != guid || !bytes.Equal(raw, expected) {
			t.Fatalf("第 %d 件应为 %s %s，实际物品树不符: %v", i, row.ItemID, guid, err)
		}
	}
}

func TestContainerSnapshots(t *testing.T) {
	s, db := newStaticRigTestServer(t)
	ctx := dynamicTestCtx(s, nil)
	uid := ctx.Sess.Userid
	check := func(backpack, rig, rigGUIDs []string) {
		t.Helper()
		before := splitState(t, db)
		var full []byte
		for _, cmd := range []key2{{3, 30}, {25, 1}, {3, 31}} {
			ctx.Main, ctx.Sub = int(cmd.main), int(cmd.sub)
			body, ok := s.dispatch.lookup(cmd.main, cmd.sub)(ctx)
			if reason := s.dispatch.checkRegisteredResponse(cmd.main, cmd.sub, body, s.Table()); !ok || reason != "" {
				t.Fatalf("%s 响应失败: %s", ctx.Key(), reason)
			}
			v, n, err := proto.DecodeValue(body, 0, s.Table())
			if err != nil || n != len(body) || v.Class != "dlbahppbdad" || v.TypeID != 800 || v.FieldCount() != 3 {
				t.Fatalf("%s 快照错误: %v", ctx.Key(), err)
			}
			for i, f := range v.Fields {
				if f.Op != "VAL" || f.Val == nil {
					t.Fatalf("%s f%d 不是 VAL", ctx.Key(), i)
				}
			}
			f0, f1, f2 := rigSeg(v, 0), rigSeg(v, 1), rigSeg(v, 2)
			checkContainerItems(t, s, f1, rig)
			if cmd.main == 3 && cmd.sub == 31 {
				if f0.Kind != proto.KindNull || f2.Kind != proto.KindGuidArr || f2.ArgCount() != len(rigGUIDs) {
					t.Fatal("3/31 应为 null、装备、原始 GUID 数组")
				}
				for i, guid := range rigGUIDs {
					if f2.Items[i].Hex != guid {
						t.Fatalf("3/31 f2[%d]=%s，期望 %s", i, f2.Items[i].Hex, guid)
					}
				}
				continue
			}
			checkContainerItems(t, s, f0, backpack)
			if f2.Kind != proto.KindNull || (full != nil && !bytes.Equal(full, body)) {
				t.Fatal("3/30 与 25/1 应返回相同的分容器快照，且 f2 为 null")
			}
			full = body
		}
		if splitState(t, db) != before {
			t.Fatal("读取快照改变了物品或装配状态")
		}
	}

	economyTestItem(t, s, uid, "worm_01", "house", 1)
	economyTestItem(t, s, uid+1, "worm_01", "backpack", 1)
	economyTestItem(t, s, uid+1, "worm_01", "rig", 1)
	check(nil, nil, nil)
	later := economyTestItem(t, s, uid, "worm_01", "rig", 2).GUID
	check(nil, []string{later}, []string{later})
	earlier := economyTestItem(t, s, uid, "worm_01", "rig", 3).GUID
	reel := economyTestItem(t, s, uid, "spin_5184", "rig", 1).GUID
	splitExec(t, db, "UPDATE item SET slot=1, created_ts=2 WHERE guid=?", later)
	splitExec(t, db, "UPDATE item SET slot=1, created_ts=1 WHERE guid=?", earlier)
	rod := baitTestRod(t, s)
	bait := economyTestItem(t, s, uid, "worm_01", "backpack", 4).GUID
	splitExec(t, db, "UPDATE item SET slot=1 WHERE guid=?", bait)
	bp := []string{rod, bait}
	ids := []string{reel, earlier, later}
	check(bp, ids, ids)

	// 读取失败、构树失败均跳过该树，但 3/31 f2 必须保留失败项及原顺序。
	splitExec(t, db, "UPDATE item SET buy_price='invalid' WHERE guid=?", reel)
	splitExec(t, db, "UPDATE item SET fields_json='[' WHERE guid=?", earlier)
	check(bp, []string{later}, ids)
	splitExec(t, db, "UPDATE item SET fields_json='[' WHERE guid=?", later)
	check(bp, nil, ids)
	splitExec(t, db, "UPDATE item SET container='house' WHERE uid=? AND container='rig'", uid)
	check(bp, nil, nil)
	hook := mountHookForBaitTest(t, s, rod, 0)
	check(bp, []string{hook}, []string{hook})
}

func TestContainerSnapshotFailures(t *testing.T) {
	s, db := newStaticRigTestServer(t)
	ctx := dynamicTestCtx(s, nil)
	bad := economyTestItem(t, s, ctx.Sess.Userid, "worm_01", "rig", 1)
	// 行和字段树仍可读，直到编码 GUID16 时才失败。
	splitExec(t, db, "UPDATE item SET fields_json=replace(fields_json,guid,'zz') WHERE guid=?", bad.GUID)
	if body, ok := hWorldSnapshot(ctx); !ok || !bytes.Equal(body, emptyArgsBody()) {
		t.Fatal("世界交互编码失败应返回空 args")
	}
	for _, h := range []Handler{hRigSyncBackpack, hRigSyncRig} {
		if body, ok := h(ctx); ok || body != nil {
			t.Fatal("同步编码失败应返回 nil, false")
		}
	}
	s.DB = nil
	for _, h := range []Handler{hRigSyncBackpack, hRigSyncRig, hWorldSnapshot} {
		if body, ok := h(ctx); ok || body != nil {
			t.Fatal("无数据库时应返回 nil, false")
		}
	}
}
