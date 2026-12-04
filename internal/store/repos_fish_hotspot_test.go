package store

import (
	"context"
	"path/filepath"
	"testing"
)

func TestUpdateFishActiveBoostValueKeepsRarity(t *testing.T) {
	db, err := OpenWithStatic(filepath.Join(t.TempDir(), "hotspot-boost.db"), filepath.Join("..", "..", "server_data", "static.sqlite3"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if err := db.Migrate(); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if err := db.SetFishActiveBoost(ctx, "boost-loc", "bream", 2, 2, "csv"); err != nil {
		t.Fatal(err)
	}
	if err := db.UpdateFishActiveBoostValue(ctx, "boost-loc", "bream", 3.5, "test"); err != nil {
		t.Fatal(err)
	}
	var boost float64
	var rarity int64
	var source string
	if err := db.SQL.QueryRowContext(ctx,
		`SELECT boost,rarity_class,source FROM fish_active_boost WHERE loc='boost-loc' AND fish_key='bream'`,
	).Scan(&boost, &rarity, &source); err != nil {
		t.Fatal(err)
	}
	if boost != 3.5 || rarity != 2 || source != "test" {
		t.Fatalf("boost row = %v / rarity %d / source %s", boost, rarity, source)
	}
	// 缺失行按 rarity_class=4 落库（分档标签，不是倍率数值）。
	if err := db.UpdateFishActiveBoostValue(ctx, "boost-loc", "newfish", 1, "test"); err != nil {
		t.Fatal(err)
	}
	if b, ok := db.FishActiveBoostFor(ctx, "boost-loc", "newfish"); !ok || b != 1 {
		t.Fatalf("new boost = %v found=%v", b, ok)
	}
	if _, ok := db.FishActiveBoostFor(ctx, "boost-loc", "nofish"); ok {
		t.Fatal("missing boost should report not found")
	}
}

func TestTrimGlobalHotspotsToWater(t *testing.T) {
	db, err := OpenWithStatic(filepath.Join(t.TempDir(), "hotspot-trim.db"), filepath.Join("..", "..", "server_data", "static.sqlite3"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if err := db.Migrate(); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	// 全域鱼两个热点：一个在水内 (1,2)，一个水外 (9,9)；区域鱼热点不参与裁剪。
	global := FishPaint{Loc: "trim-loc", FishKey: "globalfish", Mode: "global", Weight: 20, Color: "#fff", DeepMinM: 8,
		ZoneEnabled: true, ZoneCells: [][2]int{{1, 2}, {9, 9}}}
	if err := db.SaveFishPaint(ctx, &global, "test"); err != nil {
		t.Fatal(err)
	}
	area := FishPaint{Loc: "trim-loc", FishKey: "areafish", Mode: "area", Weight: 20, Color: "#fff", DeepMinM: 8,
		Cells: [][3]int{{1, 2, 10}, {2, 2, 10}, {3, 3, 10}}, ZoneEnabled: true, ZoneCells: [][2]int{{1, 2}, {3, 3}}}
	if err := db.SaveFishPaint(ctx, &area, "test"); err != nil {
		t.Fatal(err)
	}
	water := []WaterCell{{GX: 1, GZ: 2, Kind: "river", Depth: 20}}
	fishes, cells, err := db.TrimGlobalHotspotsToWater(ctx, "trim-loc", water, "test")
	if err != nil {
		t.Fatal(err)
	}
	if fishes != 1 || cells != 1 {
		t.Fatalf("trim result = fish %d cells %d", fishes, cells)
	}
	rows, err := db.ListFishPaint(ctx, "trim-loc")
	if err != nil {
		t.Fatal(err)
	}
	byKey := map[string]FishPaint{}
	for _, p := range rows {
		byKey[p.FishKey] = p
	}
	if len(byKey["globalfish"].ZoneCells) != 1 || byKey["globalfish"].ZoneCells[0] != [2]int{1, 2} {
		t.Fatalf("global hotspots not trimmed: %+v", byKey["globalfish"].ZoneCells)
	}
	if len(byKey["areafish"].ZoneCells) != 2 {
		t.Fatalf("area hotspots must be untouched: %+v", byKey["areafish"].ZoneCells)
	}
	// 水域为空 → 全图皆水域，不裁剪。
	if f, c, err := db.TrimGlobalHotspotsToWater(ctx, "trim-loc", nil, "test"); err != nil || f != 0 || c != 0 {
		t.Fatalf("empty water should skip trim: %d %d %v", f, c, err)
	}
}

func TestTrimDeepHotspotBelowThreshold(t *testing.T) {
	db, err := OpenWithStatic(filepath.Join(t.TempDir(), "hotspot-deep-trim.db"), filepath.Join("..", "..", "server_data", "static.sqlite3"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if err := db.Migrate(); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	p := FishPaint{Loc: "deep-loc", FishKey: "deepfish", Mode: "deep", Weight: 20, Color: "#fff",
		DeepMinM: 15, Enabled: true, ZoneEnabled: true, ZoneCells: [][2]int{{1, 1}}}
	if err := db.SaveFishPaint(ctx, &p, "test"); err != nil {
		t.Fatal(err)
	}
	if fishes, cells, err := db.TrimGlobalHotspotsToWater(ctx, "deep-loc", []WaterCell{{GX: 1, GZ: 1, Kind: "river", Depth: 10}}, "test"); err != nil || fishes != 1 || cells != 1 {
		t.Fatalf("deep trim = fish %d cells %d err=%v", fishes, cells, err)
	}
}
