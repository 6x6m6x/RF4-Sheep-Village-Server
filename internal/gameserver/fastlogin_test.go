package gameserver

import (
	"context"
	"testing"

	"rf4server/internal/store"
)

// TestEnsurePlayerShortCircuit 老玩家（背包已有物品）登录不应重发 starter。
// 短路前后行为必须一致：物品数不变、快捷栏不变。
func TestEnsurePlayerShortCircuit(t *testing.T) {
	srv, _ := newEconomyTxTestServer(t)
	ctx := context.Background()
	uid := int64(88001)

	// 首次：新玩家播种
	if err := srv.EnsurePlayer(ctx, uid); err != nil {
		t.Fatal(err)
	}
	before, err := srv.DB.CountItemsByContainers(ctx, uid, []string{"backpack", "rig", "keepnet"})
	if err != nil {
		t.Fatal(err)
	}
	if before == 0 {
		t.Fatal("首次播种后应有物品")
	}

	// 再次：老玩家登录（短路路径）
	if err := srv.EnsurePlayer(ctx, uid); err != nil {
		t.Fatal(err)
	}
	after, err := srv.DB.CountItemsByContainers(ctx, uid, []string{"backpack", "rig", "keepnet"})
	if err != nil {
		t.Fatal(err)
	}
	if after != before {
		t.Fatalf("重复登录改变了物品数: before=%d after=%d", before, after)
	}
	// 快捷栏必须仍在
	var n int64
	if err := srv.DB.SQL.QueryRow(`SELECT COUNT(*) FROM shortcut WHERE uid=?`, uid).Scan(&n); err == nil && n == 0 {
		t.Fatal("重复登录丢失快捷栏")
	}
	_ = store.Item{} // 保持 import
}

// TestReceiptSkipReadOnly 24/19 等只读命令须在回执豁免表里。
func TestReceiptSkipReadOnly(t *testing.T) {
	for _, k := range []string{"24/19", "24/18"} {
		if !receiptSkipCmds[k] {
			t.Errorf("%s 应免回执（纯读无副作用）", k)
		}
	}
}
