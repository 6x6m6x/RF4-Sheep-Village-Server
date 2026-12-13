package gameserver

import (
	"context"
	"testing"
)

func TestAdminSetItemQuantityCommandGuardsTargets(t *testing.T) {
	srv, db := newDetachTestServer(t)
	ctx := context.Background()
	const uid = int64(1000001)
	if err := srv.EnsurePlayer(ctx, uid); err != nil {
		t.Fatal(err)
	}

	stack, err := srv.CreateItem(ctx, uid, "worm_01", "backpack", 1)
	if err != nil {
		t.Fatal(err)
	}
	srv.setStackCount(ctx, stack, 3)
	srv.execAdminCmd(&AdminCommand{Op: "set_item_qty", UID: uid, GUIDs: []string{stack.GUID}, Qty: 5, Admin: "admin"})
	updated, err := db.GetItemByGUID(ctx, stack.GUID)
	if err != nil || updated == nil || updated.Qty != 5 || srv.stackCountOf(ctx, updated) != 5 {
		t.Fatalf("正常修改数量失败: row=%+v count=%d err=%v", updated, func() int64 {
			if updated == nil {
				return -1
			}
			return srv.stackCountOf(ctx, updated)
		}(), err)
	}

	hook, err := srv.CreateItem(ctx, uid, "clas_20163", "backpack", 1)
	if err != nil {
		t.Fatal(err)
	}
	hookBefore, _ := db.GetItemByGUID(ctx, hook.GUID)
	srv.execAdminCmd(&AdminCommand{Op: "set_item_qty", UID: uid, GUIDs: []string{hook.GUID}, Qty: 9, Admin: "admin"})
	hookAfter, _ := db.GetItemByGUID(ctx, hook.GUID)
	if hookAfter == nil || hookAfter.Qty != hookBefore.Qty {
		t.Fatalf("非堆叠物品不应被修改: before=%+v after=%+v", hookBefore, hookAfter)
	}

	const otherUID = int64(1000002)
	if err := srv.EnsurePlayer(ctx, otherUID); err != nil {
		t.Fatal(err)
	}
	foreign, err := srv.CreateItem(ctx, otherUID, "worm_01", "backpack", 1)
	if err != nil {
		t.Fatal(err)
	}
	srv.setStackCount(ctx, foreign, 2)
	srv.execAdminCmd(&AdminCommand{Op: "set_item_qty", UID: uid, GUIDs: []string{foreign.GUID}, Qty: 7, Admin: "admin"})
	foreignAfter, _ := db.GetItemByGUID(ctx, foreign.GUID)
	if foreignAfter == nil || foreignAfter.Qty != 2 {
		t.Fatalf("归属不符的物品不应被修改: %+v", foreignAfter)
	}

	rod := baitTestRod(t, srv)
	source, mounted := baitTestMount(t, srv, rod, "dip_op_s", 2, 450)
	sourceBefore, _ := db.GetItemByGUID(ctx, source)
	mountedBefore, _ := db.GetItemByGUID(ctx, mounted)
	srv.execAdminCmd(&AdminCommand{Op: "set_item_qty", UID: uid, GUIDs: []string{mounted}, Qty: 1000, Admin: "admin"})
	sourceAfter, _ := db.GetItemByGUID(ctx, source)
	mountedAfter, _ := db.GetItemByGUID(ctx, mounted)
	if sourceAfter == nil || mountedAfter == nil ||
		sourceAfter.Qty != sourceBefore.Qty || mountedAfter.Qty != mountedBefore.Qty {
		t.Fatalf("挂载子实例禁止直接改量: source %d->%d mounted %d->%d",
			sourceBefore.Qty, sourceAfter.Qty, mountedBefore.Qty, mountedAfter.Qty)
	}

	for _, action := range []string{"item_quantity_done", "item_quantity_failed"} {
		var count int64
		if err := db.SQL.QueryRow(`SELECT COUNT(*) FROM audit_log WHERE action=?`, action).Scan(&count); err != nil {
			t.Fatal(err)
		}
		if count == 0 {
			t.Fatalf("审计缺少 %s", action)
		}
	}
}
