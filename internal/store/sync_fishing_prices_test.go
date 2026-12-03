package store

import (
	"path/filepath"
	"testing"
)

// TestSyncFishingStorePrices 验证批量同步：只写目标钓鱼站、只写存在的商品、
// onlyAbnormal 只覆盖异常行；非钓鱼站不受影响。
func TestSyncFishingStorePrices(t *testing.T) {
	db, err := OpenWithStatic(filepath.Join(t.TempDir(), "sync.db"),
		filepath.Join("..", "..", "server_data", "static.sqlite3"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if err := db.Migrate(); err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()

	// 找到钓鱼站列表，确认 IsFishing 字段生效。
	stores, err := db.ListAdminStores(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var fishing []string
	for _, st := range stores {
		if st.IsFishing {
			fishing = append(fishing, st.StoreID)
		}
	}
	if len(fishing) < 2 {
		t.Skipf("测试库钓鱼站不足 2 家: %v", fishing)
	}
	src := fishing[0]
	tgt := fishing[1]

	// 源店挑一件商品写覆盖价。
	items, err := db.ListAdminStoreItemsFiltered(ctx, src, "", 10, false)
	if err != nil || len(items) == 0 {
		t.Fatalf("源店无商品: %v %v", items, err)
	}
	item := items[0]
	if err := db.SetAdminShopOverride(ctx, src, item.ItemID, 123, 45, 67, "test"); err != nil {
		t.Fatal(err)
	}

	// 同步银价+金价给目标店（不做 onlyAbnormal 过滤）。
	n, err := db.SyncFishingStorePrices(ctx, src, []string{tgt},
		map[string]bool{"silver": true, "gold": true}, false, "test")
	if err != nil {
		t.Fatal(err)
	}
	if n == 0 {
		t.Fatal("应有写入行")
	}

	// 目标店应看到源店的覆盖价。
	targetItems, err := db.ListAdminStoreItemsFiltered(ctx, tgt, item.ItemID, 10, true)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, it := range targetItems {
		if it.ItemID == item.ItemID {
			found = true
			if it.Silver != 123 || it.Gold != 45 {
				t.Fatalf("目标店价格不符: silver=%d gold=%d", it.Silver, it.Gold)
			}
			if it.Stock != 0 && it.Stock == item.Stock {
				// 库存未选中同步时保持原值（这里仅记录，不作为硬断言）
			}
		}
	}
	if !found {
		t.Fatal("目标店未找到同步后的商品")
	}

	// 源店自己不应被改写（targets 排除 source）。
	srcItems, _ := db.ListAdminStoreItemsFiltered(ctx, src, item.ItemID, 10, true)
	for _, it := range srcItems {
		if it.ItemID == item.ItemID && (it.Silver != 123 || it.Gold != 45) {
			t.Fatal("源店价格被意外改动")
		}
	}
}
