package store

import (
	"context"
	"path/filepath"
	"testing"
)

// newBoxPriceTestDB 复刻实机的价目结构：箱装 SKU 挂在 item_catalog.kind='container'、
// 单件（scolytinae）另有银价，container 价目池的中位价为 9980
// （9604 / 23275 / 9980×4）。
func newBoxPriceTestDB(t *testing.T) *DB {
	t.Helper()
	db, err := Open(filepath.Join(t.TempDir(), "box-price.db"))
	if err != nil {
		t.Fatalf("打开测试库失败: %v", err)
	}
	t.Cleanup(func() { db.Close() })
	if err := db.Migrate(); err != nil {
		t.Fatalf("建表失败: %v", err)
	}
	if _, err := db.SQL.Exec(`
		INSERT INTO item_def(numeric_id,item_id,category,kind,brand,attrs_json) VALUES
			(900001,'scolytinae',27,'nature','','{}'),
			(900002,'box_scolytinae_10',55,'nature','','{}'),
			(900003,'box_scolytinae_20',55,'nature','','{}'),
			(900004,'box_scolytinae_50',55,'nature','','{}'),
			(900011,'box_filler_a',55,'nature','','{}'),
			(900012,'box_filler_b',55,'nature','','{}'),
			(900013,'box_filler_c',55,'nature','','{}'),
			(900021,'box_worm_volh_10',55,'nature','','{}'),
			(900022,'box_worm_volh_20',55,'nature','','{}'),
			(900023,'box_worm_volh_50',55,'nature','','{}'),
			(900024,'box_worm_volh_100',55,'nature','','{}'),
			(900031,'box_pancake_10',55,'nature','','{}'),
			(900032,'box_pancake_20',55,'nature','','{}'),
			(900033,'box_pancake_50',55,'nature','','{}'),
			(900041,'solo',27,'nature','','{}'),
			(900042,'box_solo_10',55,'nature','','{}'),
			(900043,'box_solo_20',55,'nature','','{}'),
			(900051,'box_gbase_10',55,'nature','','{}'),
			(900052,'box_gbase_100',55,'nature','','{}'),
			(900053,'box_gbase_20',55,'nature','','{}'),
			(900054,'box_gbase_50',55,'nature','','{}'),
			(900061,'box_gglobal_10',55,'nature','','{}'),
			(900062,'box_gglobal_20',55,'nature','','{}'),
			(900063,'box_gglobal_50',55,'nature','','{}'),
			(900064,'box_gglobal_100',55,'nature','','{}');
		INSERT INTO item_catalog(item_id,name,kind) VALUES
			('scolytinae','树皮甲虫幼虫','misc'),
			('box_scolytinae_10','','container'),
			('box_scolytinae_20','','container'),
			('box_scolytinae_50','','container'),
			('box_filler_a','','container'),
			('box_filler_b','','container'),
			('box_filler_c','','container'),
			('box_worm_volh_10','','container'),
			('box_worm_volh_20','','container'),
			('box_worm_volh_50','','container'),
			('box_worm_volh_100','','container'),
			('box_pancake_10','','container'),
			('box_pancake_20','','container'),
			('box_pancake_50','','container'),
			('solo','单件饵','misc'),
			('box_solo_10','','container'),
			('box_solo_20','','container'),
			('box_gbase_10','','container'),
			('box_gbase_100','','container'),
			('box_gbase_20','','container'),
			('box_gbase_50','','container'),
			('box_gglobal_10','','container'),
			('box_gglobal_20','','container'),
			('box_gglobal_50','','container'),
			('box_gglobal_100','','container');
		-- gglobal 的 100 箱真价只在全局价目里，本店货架没有这一档，
		-- 用来覆盖 realTotals / realMax 的全局来源分支。
		INSERT INTO item_price(item_id,silver,gold,stock) VALUES
			('box_gglobal_100',10000,0,0);
		INSERT INTO shop_item(store_id,item_id,silver,gold,stock) VALUES
			('t1','scolytinae',490,0,100),
			('t1','box_scolytinae_20',9604,0,100),
			('t1','box_scolytinae_50',23275,0,100),
			('t1','box_filler_a',9980,0,100),
			('t1','box_filler_b',9980,0,100),
			('t1','box_filler_c',9980,0,100),
			('t1','box_worm_volh_20',58408,0,100),
			('t1','box_worm_volh_50',141550,0,100),
			('t1','box_worm_volh_100',9980,0,100),
			('t1','solo',100,0,100),
			('t1','box_gbase_10',1000,0,100),
			('t1','box_gbase_100',10000,0,100),
			('t1','box_gglobal_10',1000,0,100);
	`); err != nil {
		t.Fatalf("准备数据失败: %v", err)
	}
	return db
}

// TestAugmentedBoxSkuPriceFollowsSiblingBox 复现并守住"箱越大越便宜"的口径。
//
// 实机现象：树皮甲虫幼虫（scolytinae）货架只有 20 箱 / 50 箱 与单件真实价，
// 10 箱（300 份）由货架补齐生成；旧逻辑用跨品类中位价估价，填出 10479
// （104.79），比 20 箱（600 份，96.04）还贵。
func TestAugmentedBoxSkuPriceFollowsSiblingBox(t *testing.T) {
	db := newBoxPriceTestDB(t)
	ctx := context.Background()
	if err := db.loadShopSupplement(ctx); err != nil {
		t.Fatalf("加载价目失败: %v", err)
	}

	// 旧口径：box_scolytinae_10 落到 container 中位 9980，再按 item_id 上浮
	// 5%（stableHash%11=5），得 10479——这就是被修掉的旧值。
	oldMeta := db.shopSupplement.metas["box_scolytinae_10"]
	if got := db.estimateSilver("box_scolytinae_10", oldMeta); got != 10479 {
		t.Fatalf("夹具应能复现旧值 10479，实得 %d", got)
	}

	// 与实机一致：货架有单件与 20/50 箱的真实价，唯独缺 10 箱。
	shelf := []*ShopPrice{
		{ItemID: "scolytinae", Silver: 490, Stock: 100},
		{ItemID: "box_scolytinae_20", Silver: 9604, Stock: 100},
		{ItemID: "box_scolytinae_50", Silver: 23275, Stock: 100},
	}
	out, added, err := db.augmentShopShelf(ctx, shopStoreDefinition{Kind: 1}, shelf, nil)
	if err != nil {
		t.Fatalf("补齐货架失败: %v", err)
	}
	if added == 0 {
		t.Fatal("应补齐缺失的箱装 SKU")
	}
	price := func(id string) int64 {
		for _, p := range out {
			if p.ItemID == id {
				return p.Silver
			}
		}
		t.Fatalf("货架里没有 %s", id)
		return 0
	}

	small := price("box_scolytinae_10")
	mid := price("box_scolytinae_20")
	large := price("box_scolytinae_50")
	// 10 箱按最小已知更大箱（20 箱）的每箱价折算：9604×10/20 = 4802，
	// 不能再用 50 箱的每箱价，否则 10 箱每箱单价比 20 箱还低。
	if want := int64(4802); small != want {
		t.Fatalf("10 箱应按 20 箱每箱价折算为 %d，实得 %d", want, small)
	}
	if small >= mid {
		t.Fatalf("10 箱应比 20 箱便宜：10 箱=%d 20 箱=%d", small, mid)
	}
	if mid >= large {
		t.Fatalf("20 箱应比 50 箱便宜：20 箱=%d 50 箱=%d", mid, large)
	}
	// 每箱单价不随箱量上升。
	if small/10 < mid/20 || mid/20 < large/50 {
		t.Fatalf("每箱单价应随箱量不升：10 箱=%d/箱 20 箱=%d/箱 50 箱=%d/箱", small/10, mid/20, large/50)
	}
	// 真上界：不得 ≥ 任何已知更大箱的总价。
	if small >= mid || small >= large {
		t.Fatalf("10 箱价格 %d 不得达到更大箱总价（20 箱=%d，50 箱=%d）", small, mid, large)
	}
	// 真实价零漂移。
	if mid != 9604 || large != 23275 {
		t.Fatalf("真实货架价不能被改写：20 箱=%d 50 箱=%d", mid, large)
	}
}

// TestEffectiveShopShelfRecalculatesBoxAfterOverride 覆盖后台改价路径：覆盖价
// 落在箱位上时，同组生成行必须按覆盖后的档位重算，不能继续用覆盖前的旧档位。
// 20 箱被改成 1000 后，10 箱应重算为 500（2×10 箱 = 1×20 箱），而不是旧档位
// 下的 4802；覆盖价落在生成箱位（pancake 只有目录、没有真实价）上同样生效。
func TestEffectiveShopShelfRecalculatesBoxAfterOverride(t *testing.T) {
	db := newBoxPriceTestDB(t)
	ctx := context.Background()
	if _, err := db.SQL.Exec(`
		INSERT INTO shop_item_override(store_id,item_id,silver) VALUES
			('t1','box_scolytinae_20',1000),
			('t1','box_pancake_20',1000);`); err != nil {
		t.Fatalf("准备覆盖价失败: %v", err)
	}
	shelf, err := db.effectiveShopShelf(ctx, "t1")
	if err != nil {
		t.Fatalf("解析生效货架失败: %v", err)
	}
	price := func(rows []*ShopPrice, id string) int64 {
		t.Helper()
		for _, p := range rows {
			if p.ItemID == id {
				return p.Silver
			}
		}
		t.Fatalf("货架里没有 %s", id)
		return 0
	}

	// 真实箱位被覆盖：10 箱随 20 箱重算，50 箱真实价不变。
	if got := price(shelf.Effective, "box_scolytinae_10"); got != 500 {
		t.Fatalf("20 箱覆盖为 1000 后，10 箱应重算为 500，实得 %d", got)
	}
	if got := price(shelf.Effective, "box_scolytinae_20"); got != 1000 {
		t.Fatalf("20 箱覆盖价应为 1000，实得 %d", got)
	}
	if got := price(shelf.Effective, "box_scolytinae_50"); got != 23275 {
		t.Fatalf("50 箱真实价不应被改写，实得 %d", got)
	}

	// 覆盖价落在生成箱位上：同组 10/50 箱也必须按覆盖后的档位折算。
	if got := price(shelf.Effective, "box_pancake_10"); got != 500 {
		t.Fatalf("生成箱位覆盖后，10 箱应为 500，实得 %d", got)
	}
	if got := price(shelf.Effective, "box_pancake_20"); got != 1000 {
		t.Fatalf("生成箱位覆盖后，20 箱应为 1000，实得 %d", got)
	}
	if got := price(shelf.Effective, "box_pancake_50"); got != 2500 {
		t.Fatalf("生成箱位覆盖后，50 箱应按 20 箱折算为 2500，实得 %d", got)
	}

	// Base 保持覆盖前的基准价，后台才能显示覆盖差值。
	if got := price(shelf.Base, "box_scolytinae_10"); got != 4802 {
		t.Fatalf("Base 10 箱应保持覆盖前 4802，实得 %d", got)
	}
	if got := price(shelf.Base, "box_scolytinae_20"); got != 9604 {
		t.Fatalf("Base 20 箱应保持真实价 9604，实得 %d", got)
	}
}

// TestEffectiveShopShelfIgnoresOverrideAboveUnitPrice 覆盖「单件价 × 箱数」上界：
// 20 箱覆盖价 9900 超过 490×20=9800，但低于同组真实最大档 23275，只有单件价
// 上界能拦住它。若该守卫失效，10 箱会按 9900/20 外推成 4950（真实应为 4802）。
// 覆盖值本身仍原样生效，只是不参与同组折算。
func TestEffectiveShopShelfIgnoresOverrideAboveUnitPrice(t *testing.T) {
	db := newBoxPriceTestDB(t)
	ctx := context.Background()
	if _, err := db.SQL.Exec(`
		INSERT INTO shop_item_override(store_id,item_id,silver) VALUES
			('t1','box_scolytinae_20',9900);`); err != nil {
		t.Fatalf("准备覆盖价失败: %v", err)
	}
	shelf, err := db.effectiveShopShelf(ctx, "t1")
	if err != nil {
		t.Fatalf("解析生效货架失败: %v", err)
	}
	price := func(rows []*ShopPrice, id string) int64 {
		t.Helper()
		for _, p := range rows {
			if p.ItemID == id {
				return p.Silver
			}
		}
		t.Fatalf("货架里没有 %s", id)
		return 0
	}

	// 10 箱按真实 20 箱档折算，而不是按被单件价上界拒绝的 9900 外推。
	if got := price(shelf.Effective, "box_scolytinae_10"); got != 4802 {
		t.Fatalf("超过单件价上界的覆盖值不应影响生成的小箱：10 箱应为 4802，实得 %d", got)
	}
	if got := price(shelf.Effective, "box_scolytinae_20"); got != 9900 {
		t.Fatalf("覆盖值应原样生效：20 箱应为 9900，实得 %d", got)
	}
	if got := price(shelf.Effective, "box_scolytinae_50"); got != 23275 {
		t.Fatalf("50 箱真实价不应被改写，实得 %d", got)
	}
}

// TestEffectiveShopShelfIgnoresOverrideAboveRealMax 覆盖「同组真实最大档」上界：
// gbase 没有单件价（单件价上界失效），20 箱覆盖价 20000 超过真实 100 箱的
// 10000，必须不并入档位；否则真实最大档会被「总价不增」去重剔掉，50 箱按
// 20000/20 外推成 50000。
func TestEffectiveShopShelfIgnoresOverrideAboveRealMax(t *testing.T) {
	db := newBoxPriceTestDB(t)
	ctx := context.Background()
	if _, err := db.SQL.Exec(`
		INSERT INTO shop_item_override(store_id,item_id,silver) VALUES
			('t1','box_gbase_20',20000);`); err != nil {
		t.Fatalf("准备覆盖价失败: %v", err)
	}
	shelf, err := db.effectiveShopShelf(ctx, "t1")
	if err != nil {
		t.Fatalf("解析生效货架失败: %v", err)
	}
	price := func(rows []*ShopPrice, id string) int64 {
		t.Helper()
		for _, p := range rows {
			if p.ItemID == id {
				return p.Silver
			}
		}
		t.Fatalf("货架里没有 %s", id)
		return 0
	}

	if got := price(shelf.Effective, "box_gbase_10"); got != 1000 {
		t.Fatalf("10 箱真实价不应被改写，实得 %d", got)
	}
	if got := price(shelf.Effective, "box_gbase_20"); got != 20000 {
		t.Fatalf("覆盖值应原样生效：20 箱应为 20000，实得 %d", got)
	}
	if got := price(shelf.Effective, "box_gbase_50"); got != 5000 {
		t.Fatalf("超过真实最大档的覆盖值不应参与外推：50 箱应为 5000，实得 %d", got)
	}
	if got := price(shelf.Effective, "box_gbase_100"); got != 10000 {
		t.Fatalf("100 箱真实价不应被改写，实得 %d", got)
	}
}

// TestEffectiveShopShelfKeepsRealTierWhenOverrideTiesIt 覆盖「覆盖价恰好等于
// 同组真实最大档」的边界：20 箱覆盖价 10000 == 真实 100 箱总价时，覆盖值不
// 并入档位、保留真实档；否则 100 箱档会被去重剔掉，50 箱外推成 25000。
func TestEffectiveShopShelfKeepsRealTierWhenOverrideTiesIt(t *testing.T) {
	db := newBoxPriceTestDB(t)
	ctx := context.Background()
	if _, err := db.SQL.Exec(`
		INSERT INTO shop_item_override(store_id,item_id,silver) VALUES
			('t1','box_gbase_20',10000);`); err != nil {
		t.Fatalf("准备覆盖价失败: %v", err)
	}
	shelf, err := db.effectiveShopShelf(ctx, "t1")
	if err != nil {
		t.Fatalf("解析生效货架失败: %v", err)
	}
	price := func(rows []*ShopPrice, id string) int64 {
		t.Helper()
		for _, p := range rows {
			if p.ItemID == id {
				return p.Silver
			}
		}
		t.Fatalf("货架里没有 %s", id)
		return 0
	}

	if got := price(shelf.Effective, "box_gbase_10"); got != 1000 {
		t.Fatalf("10 箱真实价不应被改写，实得 %d", got)
	}
	if got := price(shelf.Effective, "box_gbase_20"); got != 10000 {
		t.Fatalf("覆盖值应原样生效：20 箱应为 10000，实得 %d", got)
	}
	if got := price(shelf.Effective, "box_gbase_50"); got != 5000 {
		t.Fatalf("与真实档同价的覆盖值不应参与外推：50 箱应为 5000，实得 %d", got)
	}
	if got := price(shelf.Effective, "box_gbase_100"); got != 10000 {
		t.Fatalf("100 箱真实价不应被覆盖值挤掉，实得 %d", got)
	}
}

// TestEffectiveShopShelfKeepsGlobalTierWhenOverrideTiesIt 覆盖 realTotals 的
// 全局价目来源：gglobal 的 100 箱真价只登记在 item_price，本店货架没有这一档，
// 只能由全局价目提供。20 箱覆盖价 10000 == 该档总价时，覆盖值必须不并入档位；
// 否则全局真实档会被去重剔掉，50 箱按覆盖档外推成 25000（应为 5000）。
func TestEffectiveShopShelfKeepsGlobalTierWhenOverrideTiesIt(t *testing.T) {
	db := newBoxPriceTestDB(t)
	ctx := context.Background()
	if _, err := db.SQL.Exec(`
		INSERT INTO shop_item_override(store_id,item_id,silver) VALUES
			('t1','box_gglobal_20',10000);`); err != nil {
		t.Fatalf("准备覆盖价失败: %v", err)
	}
	shelf, err := db.effectiveShopShelf(ctx, "t1")
	if err != nil {
		t.Fatalf("解析生效货架失败: %v", err)
	}
	price := func(rows []*ShopPrice, id string) int64 {
		t.Helper()
		for _, p := range rows {
			if p.ItemID == id {
				return p.Silver
			}
		}
		t.Fatalf("货架里没有 %s", id)
		return 0
	}

	if got := price(shelf.Effective, "box_gglobal_10"); got != 1000 {
		t.Fatalf("本店 10 箱真实价不应被改写，实得 %d", got)
	}
	if got := price(shelf.Effective, "box_gglobal_20"); got != 10000 {
		t.Fatalf("覆盖值应原样生效：20 箱应为 10000，实得 %d", got)
	}
	if got := price(shelf.Effective, "box_gglobal_50"); got != 5000 {
		t.Fatalf("与全局真实档同价的覆盖值不应参与外推：50 箱应为 5000，实得 %d", got)
	}
	if got := price(shelf.Effective, "box_gglobal_100"); got != 10000 {
		t.Fatalf("全局 100 箱真实价不应被覆盖值挤掉，实得 %d", got)
	}
}

// TestEffectiveShopShelfUsesGlobalTierAsRealMax 覆盖 realMax 的全局价目来源：
// gglobal 本店货架最高只有 10 箱（1000），100 箱真价 10000 只在全局价目里。
// 20 箱覆盖价 5000 介于两者之间、且不等于任何真实档总价，必须并入档位；
// 否则真实的 100 箱档不会进入上界，覆盖值被当成「超过真实最大档」拒绝，
// 50 箱退回 10→100 的直线插值 5000，而不是按 20 箱档插值的 6875。
func TestEffectiveShopShelfUsesGlobalTierAsRealMax(t *testing.T) {
	db := newBoxPriceTestDB(t)
	ctx := context.Background()
	if _, err := db.SQL.Exec(`
		INSERT INTO shop_item_override(store_id,item_id,silver) VALUES
			('t1','box_gglobal_20',5000);`); err != nil {
		t.Fatalf("准备覆盖价失败: %v", err)
	}
	shelf, err := db.effectiveShopShelf(ctx, "t1")
	if err != nil {
		t.Fatalf("解析生效货架失败: %v", err)
	}
	price := func(rows []*ShopPrice, id string) int64 {
		t.Helper()
		for _, p := range rows {
			if p.ItemID == id {
				return p.Silver
			}
		}
		t.Fatalf("货架里没有 %s", id)
		return 0
	}

	if got := price(shelf.Effective, "box_gglobal_20"); got != 5000 {
		t.Fatalf("覆盖值应原样生效：20 箱应为 5000，实得 %d", got)
	}
	if got := price(shelf.Effective, "box_gglobal_50"); got != 6875 {
		t.Fatalf("50 箱应按 20 箱覆盖档与全局 100 箱档插值为 6875，实得 %d", got)
	}
	if got := price(shelf.Effective, "box_gglobal_100"); got != 10000 {
		t.Fatalf("全局 100 箱真实价不应被改写，实得 %d", got)
	}
}

// newShelfOnlyBoxDB 在基础夹具上补一组「本店货架价与全局价目分歧」的箱装 SKU：
// 同一 100 箱档，本店货架 12000、全局价目 10000。真库多店箱价恒等
// （shelfOnly=0、shelfDiffers=0），构造不出这种差异，只能显式造。
// 用来区分覆盖价可信性判断里 realMax / realTotals 的「货架来源」两条分支：
// 这两条分支是防御性冗余，缺了不影响真库出价，但必须有用例单独锁住。
func newShelfOnlyBoxDB(t *testing.T) *DB {
	t.Helper()
	db := newBoxPriceTestDB(t)
	if _, err := db.SQL.Exec(`
		INSERT INTO item_def(numeric_id,item_id,category,kind,brand,attrs_json) VALUES
			(900071,'box_so_10',55,'nature','','{}'),
			(900072,'box_so_20',55,'nature','','{}'),
			(900073,'box_so_50',55,'nature','','{}'),
			(900074,'box_so_100',55,'nature','','{}');
		INSERT INTO item_catalog(item_id,name,kind) VALUES
			('box_so_10','','container'),
			('box_so_20','','container'),
			('box_so_50','','container'),
			('box_so_100','','container');
		-- 100 箱：全局价目 10000，本店货架 12000。两边分歧，boxTiers 本店优先。
		INSERT INTO item_price(item_id,silver,gold,stock) VALUES
			('box_so_100',10000,0,0);
		INSERT INTO shop_item(store_id,item_id,silver,gold,stock) VALUES
			('t1','box_so_10',1000,0,100),
			('t1','box_so_100',12000,0,100);`); err != nil {
		t.Fatalf("准备货架分歧夹具失败: %v", err)
	}
	return db
}

// TestEffectiveShopShelfUsesShelfTierAsRealMax 覆盖 realMax 的货架来源：同一
// 100 箱档本店货架 12000、全局价目 10000，覆盖价 11000 介于两者之间。真实的
// 最大档上界只能由本店货架提供，覆盖值必须被接受并入档位，50 箱按 20→100
// 插值为 11375；若 realMax 漏掉货架来源（退回全局 10000），覆盖值会被判
// 「超过真实最大档」拒绝，50 箱退回 10→100 的 5889。
func TestEffectiveShopShelfUsesShelfTierAsRealMax(t *testing.T) {
	db := newShelfOnlyBoxDB(t)
	ctx := context.Background()
	if _, err := db.SQL.Exec(`
		INSERT INTO shop_item_override(store_id,item_id,silver) VALUES
			('t1','box_so_20',11000);`); err != nil {
		t.Fatalf("准备覆盖价失败: %v", err)
	}
	shelf, err := db.effectiveShopShelf(ctx, "t1")
	if err != nil {
		t.Fatalf("解析生效货架失败: %v", err)
	}
	price := func(rows []*ShopPrice, id string) int64 {
		t.Helper()
		for _, p := range rows {
			if p.ItemID == id {
				return p.Silver
			}
		}
		t.Fatalf("货架里没有 %s", id)
		return 0
	}

	if got := price(shelf.Effective, "box_so_20"); got != 11000 {
		t.Fatalf("覆盖值应原样生效：20 箱应为 11000，实得 %d", got)
	}
	if got := price(shelf.Effective, "box_so_50"); got != 11375 {
		t.Fatalf("50 箱应按货架上界接受 20 箱覆盖档插值为 11375，实得 %d", got)
	}
	if got := price(shelf.Effective, "box_so_100"); got != 12000 {
		t.Fatalf("本店 100 箱真实价不应被改写，实得 %d", got)
	}
}

// TestEffectiveShopShelfKeepsShelfTierWhenOverrideTiesIt 覆盖 realTotals 的货架
// 来源：覆盖价 20 箱 12000 与本店 100 箱真实档同价，但全局价目（10000）没有这个
// 总价。若 realTotals 漏掉货架来源，覆盖值会被并入档位；boxTiers 按「总价必须
// 递增」去重时会把真实 100 箱档剔掉，50 箱按 20 箱档外推成 30000。正确时应跳过
// 同价覆盖值，50 箱按 10→100 插值为 5889。
func TestEffectiveShopShelfKeepsShelfTierWhenOverrideTiesIt(t *testing.T) {
	db := newShelfOnlyBoxDB(t)
	ctx := context.Background()
	if _, err := db.SQL.Exec(`
		INSERT INTO shop_item_override(store_id,item_id,silver) VALUES
			('t1','box_so_20',12000);`); err != nil {
		t.Fatalf("准备覆盖价失败: %v", err)
	}
	shelf, err := db.effectiveShopShelf(ctx, "t1")
	if err != nil {
		t.Fatalf("解析生效货架失败: %v", err)
	}
	price := func(rows []*ShopPrice, id string) int64 {
		t.Helper()
		for _, p := range rows {
			if p.ItemID == id {
				return p.Silver
			}
		}
		t.Fatalf("货架里没有 %s", id)
		return 0
	}

	if got := price(shelf.Effective, "box_so_20"); got != 12000 {
		t.Fatalf("覆盖值应原样生效：20 箱应为 12000，实得 %d", got)
	}
	if got := price(shelf.Effective, "box_so_50"); got != 5889 {
		t.Fatalf("与本店真实档同价的覆盖值不应参与外推：50 箱应为 5889，实得 %d", got)
	}
	if got := price(shelf.Effective, "box_so_100"); got != 12000 {
		t.Fatalf("本店 100 箱真实价不应被覆盖值挤掉，实得 %d", got)
	}
}

// TestBoxSkuSilverInterpolatesAndExtrapolates 覆盖相邻档插值、超出两端的外推，
// 以及"更大箱"上界：比最大已知箱更大时必须外推，不能压成最大箱价 −1。
func TestBoxSkuSilverInterpolatesAndExtrapolates(t *testing.T) {
	db := newBoxPriceTestDB(t)
	ctx := context.Background()
	if err := db.loadShopSupplement(ctx); err != nil {
		t.Fatalf("加载价目失败: %v", err)
	}
	shelfBase := map[string]int64{"scolytinae": 490}
	shelfBoxes := map[string]map[int64]int64{
		"scolytinae": {20: 9604, 50: 23275},
	}
	price := func(packs int64) int64 {
		t.Helper()
		silver, ok := db.boxSkuSilver(shelfBase, shelfBoxes, "scolytinae", packs)
		if !ok {
			t.Fatalf("%d 箱应能估价", packs)
		}
		return silver
	}

	cases := []struct {
		packs int64
		want  int64
	}{
		{15, 7203},  // 比最小档小：9604×15/20
		{40, 18718}, // 相邻档插值：9604 + (23275−9604)×20/30
		{50, 23275}, // 已知档原样返回
		{100, 46550},
	}
	for _, c := range cases {
		if got := price(c.packs); got != c.want {
			t.Fatalf("%d 箱应估为 %d，实得 %d", c.packs, c.want, got)
		}
	}
	if got := price(100); got == 23274 {
		t.Fatal("比最大已知箱更大的箱位必须外推，不能被压成最大箱价−1")
	}
}

// TestBoxSkuSilverSkipsAnomalousTier 覆盖官方数据里 100 箱（9980）反而比
// 50 箱（141550）便宜的异常档位：它不能当参考价，也不能当上界。
func TestBoxSkuSilverSkipsAnomalousTier(t *testing.T) {
	db := newBoxPriceTestDB(t)
	ctx := context.Background()
	if err := db.loadShopSupplement(ctx); err != nil {
		t.Fatalf("加载价目失败: %v", err)
	}
	if got := db.shopSupplement.boxPacks["worm_volh"][100]; got != 9980 {
		t.Fatalf("夹具应包含异常档位 100 箱=9980，实得 %d", got)
	}
	shelfBase := map[string]int64{}
	shelfBoxes := map[string]map[int64]int64{}

	small, ok := db.boxSkuSilver(shelfBase, shelfBoxes, "worm_volh", 10)
	if !ok {
		t.Fatal("10 箱应能估价")
	}
	// 参考 20 箱（58408/20），不是 100 箱的 9980/100。
	if want := int64(29204); small != want {
		t.Fatalf("10 箱应参考 20 箱折算为 %d，实得 %d", want, small)
	}
	big, ok := db.boxSkuSilver(shelfBase, shelfBoxes, "worm_volh", 100)
	if !ok {
		t.Fatal("100 箱应能估价")
	}
	if big <= 141550 {
		t.Fatalf("比最大可信箱更大的箱位应外推：100 箱=%d", big)
	}
}

// TestAugmentedBoxSkuWithoutPriceIsGrouped 覆盖完全没有箱价、也没有单件价的
// 饵料：同一 base 的整组箱位必须按同一基准等比折算，不能逐 SKU 独立上浮。
func TestAugmentedBoxSkuWithoutPriceIsGrouped(t *testing.T) {
	db := newBoxPriceTestDB(t)
	ctx := context.Background()
	shelf := []*ShopPrice{
		{ItemID: "scolytinae", Silver: 490, Stock: 100},
		{ItemID: "box_scolytinae_20", Silver: 9604, Stock: 100},
	}
	out, _, err := db.augmentShopShelf(ctx, shopStoreDefinition{Kind: 1}, shelf, nil)
	if err != nil {
		t.Fatalf("补齐货架失败: %v", err)
	}
	price := func(id string) int64 {
		for _, p := range out {
			if p.ItemID == id {
				return p.Silver
			}
		}
		t.Fatalf("货架里没有 %s", id)
		return 0
	}
	small, mid, large := price("box_pancake_10"), price("box_pancake_20"), price("box_pancake_50")
	if !(small < mid && mid < large) {
		t.Fatalf("无箱价品类也必须总价随箱数递增：%d / %d / %d", small, mid, large)
	}
	if small/10 < mid/20 || mid/20 < large/50 {
		t.Fatalf("每箱单价应随箱量不升：%d / %d / %d", small/10, mid/20, large/50)
	}
	// 买 5 个 10 箱不得比 1 个 50 箱便宜。
	if small*5 < large {
		t.Fatalf("5×10 箱=%d 不应低于 50 箱=%d", small*5, large)
	}
}

// TestBoxSkuSilverFallsBackToUnitPrice 覆盖没有箱价但有单件价：单件价 × 箱数。
func TestBoxSkuSilverFallsBackToUnitPrice(t *testing.T) {
	db := newBoxPriceTestDB(t)
	ctx := context.Background()
	shelf := []*ShopPrice{
		{ItemID: "solo", Silver: 100, Stock: 100},
		{ItemID: "box_scolytinae_20", Silver: 9604, Stock: 100},
	}
	out, _, err := db.augmentShopShelf(ctx, shopStoreDefinition{Kind: 1}, shelf, nil)
	if err != nil {
		t.Fatalf("补齐货架失败: %v", err)
	}
	want := map[string]int64{"box_solo_10": 1000, "box_solo_20": 2000}
	for id, silver := range want {
		var got int64
		for _, p := range out {
			if p.ItemID == id {
				got = p.Silver
			}
		}
		if got != silver {
			t.Fatalf("%s 应按单件价×箱数估为 %d，实得 %d", id, silver, got)
		}
	}
}

// TestBoxSkuSilverUpperBound 覆盖退化数据下的真上界钳位：插值结果不得
// 达到任何更大箱的总价。
func TestBoxSkuSilverUpperBound(t *testing.T) {
	db := newBoxPriceTestDB(t)
	ctx := context.Background()
	if err := db.loadShopSupplement(ctx); err != nil {
		t.Fatalf("加载价目失败: %v", err)
	}
	shelfBoxes := map[string]map[int64]int64{"clampy": {10: 1000, 20: 1001}}
	got, ok := db.boxSkuSilver(map[string]int64{}, shelfBoxes, "clampy", 15)
	if !ok {
		t.Fatal("15 箱应能估价")
	}
	if got >= 1001 {
		t.Fatalf("15 箱价格 %d 不得达到更大箱总价 1001", got)
	}
}

// TestSplitBoxSKU 覆盖箱装 SKU 的解析边界。
func TestSplitBoxSKU(t *testing.T) {
	cases := []struct {
		id    string
		base  string
		packs int64
		ok    bool
	}{
		{"box_scolytinae_10", "scolytinae", 10, true},
		{"box_feedadds_flymaggots_20", "feedadds_flymaggots", 20, true},
		{"box_maggot_50", "maggot", 50, true},
		{"box_scolytinae", "", 0, false},
		{"box_scolytinae_0", "", 0, false},
		{"box_scolytinae_x", "", 0, false},
		{"scolytinae", "", 0, false},
	}
	for _, c := range cases {
		base, packs, ok := splitBoxSKU(c.id)
		if ok != c.ok || base != c.base || packs != c.packs {
			t.Fatalf("splitBoxSKU(%q) = (%q,%d,%v)，应为 (%q,%d,%v)", c.id, base, packs, ok, c.base, c.packs, c.ok)
		}
	}
}
