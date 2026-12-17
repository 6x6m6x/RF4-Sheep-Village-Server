package store

import "testing"

func TestCastingRodMissingPriceUsesMatchingPowerSeries(t *testing.T) {
	db := openStaticTestDB(t)
	ctx := t.Context()
	const id = "cast_10163_M100HH"
	for _, shop := range []string{"fishing_store_01", "fishing_store_02"} {
		rows, err := db.ShopItems(ctx, shop)
		if err != nil {
			t.Fatal(err)
		}
		base := findShopPrice(t, rows, "cast_10163_M88HH")
		if base.Silver != 2295776 || base.Gold != 11957 {
			t.Fatalf("%s 现有 M88HH 价目被覆盖: %+v", shop, base)
		}
		got := findShopPrice(t, rows, id)
		if got.Silver != 2433522 || got.Gold != 0 {
			t.Errorf("%s M100HH 应以同系列 HH 档 %d 分为基准估价，实得 %+v", shop, base.Silver, got)
		}
		quote, err := db.ShopItemGet(ctx, shop, id)
		if err != nil || quote.Silver != got.Silver || quote.Gold != got.Gold {
			t.Fatalf("结算价与货架不符: %+v, %v", quote, err)
		}
	}
	if err := db.SetAdminShopOverride(ctx, "fishing_store_01", id, 987654, 0, 2, "test"); err != nil {
		t.Fatal(err)
	}
	got, err := db.ShopItemGet(ctx, "fishing_store_01", id)
	if err != nil || got.Silver != 987654 || got.Gold != 0 {
		t.Fatalf("管理覆盖价应优先: %+v, %v", got, err)
	}
}

func TestCastingRodSeriesKeySeparatesPowerAndModel(t *testing.T) {
	key := shopSeriesKey("rod_casting", "Ultima CST-M100HH")
	if key == "" || key != shopSeriesKey("rod_casting", "Ultima CST-M88HH") {
		t.Fatalf("同系列 HH 档应共享估价依据，实得 %q", key)
	}
	for _, name := range []string{"Ultima CST-M87H", "Ultima CX-M88HH", "Other CST-M88HH"} {
		if key == shopSeriesKey("rod_casting", name) {
			t.Errorf("%q 不应参与 Ultima CST-M100HH 估价", name)
		}
	}
	if shopSeriesKey("rod_spinning", "Ultima S-M100HH") != "" || shopSeriesKey("rod_casting", "Model 100") != "rod_casting|model|100" {
		t.Fatal("其他品类和独立尺寸数字应沿用原估价规则")
	}
}
