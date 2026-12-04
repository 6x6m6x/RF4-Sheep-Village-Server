package paint

import (
	"context"
	"strings"
	"testing"
)

func TestBundleFileNameSafe(t *testing.T) {
	for _, tc := range []struct{ in, want string }{
		{"map_level_001_lake", "map_level_001_lake.json"},
		{"../secret", "secret.json"},
		{"a/b\\c:d", "a_b_c_d.json"},
		{"", "unknown.json"},
	} {
		if got := bundleFileName(tc.in); got != tc.want {
			t.Fatalf("bundleFileName(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
	if strings.Contains(bundleFileName("../../etc/passwd"), "..") {
		t.Fatal("文件名仍含路径穿越片段")
	}
}

func TestImportBundleValidation(t *testing.T) {
	d := &zoneConfigDeps{}
	sv := NewService(d)
	ctx := context.Background()

	if _, err := sv.ImportFishBundle(ctx, &FishBundle{Format: "wrong", Version: BundleVersion}, "琥珀湖", "test"); err == nil {
		t.Fatal("错误 format 的鱼群文件应被拒绝")
	}
	if _, err := sv.ImportFishBundle(ctx, &FishBundle{Format: FishBundleFormat, Version: BundleVersion + 1}, "琥珀湖", "test"); err == nil {
		t.Fatal("未来版本的鱼群文件应被拒绝")
	}
	if _, err := sv.ImportWaterBundle(ctx, &WaterBundle{Format: "wrong", Version: BundleVersion}, "琥珀湖", "test"); err == nil {
		t.Fatal("错误 format 的水域文件应被拒绝")
	}

	fish := &FishBundle{
		Format: FishBundleFormat, Version: BundleVersion, Loc: "来源图",
		Rows: []FishPaint{{FishKey: "carp", Mode: "global", Weight: 10, Color: "#ff6b6b", DeepMinM: 8,
			ZoneCells: [][2]int{{3, 4}}, Points: [][2]int{{5, 6}}}},
		Boosts: map[string]FishBoost{"carp": {Boost: 9, Source: "admin"}},
		// v1 老格式字段：导入时应容忍但不写回。
		GlobalZone:  &GlobalZonePoints{ZoneMode: "fixed", Points: [][2]int{{9, 9}}},
		ActiveZones: []FishActiveZone{{FishKey: "carp", TempWeight: 4}},
	}
	out, err := sv.ImportFishBundle(ctx, fish, "琥珀湖", "test")
	if err != nil {
		t.Fatalf("正常鱼群导入失败: %v", err)
	}
	if out["rows"] != 1 || fish.Rows[0].Loc != "琥珀湖" {
		t.Fatalf("导入未覆盖到当前地图: %+v / %+v", out, fish.Rows[0])
	}
	if out["zone_cells"] != 1 || out["evidence_points"] != 1 {
		t.Fatalf("手涂热点/证据点位未随导入写回: %+v", out)
	}
	if d.replaceCalls != 1 || d.clearCalls != 0 || d.saveCalls != 0 || len(d.replacedRows) != 1 {
		t.Fatalf("import must use one atomic replace: replace=%d clear=%d save=%d rows=%d",
			d.replaceCalls, d.clearCalls, d.saveCalls, len(d.replacedRows))
	}
	if d.replacedBoosts["carp"].Boost != 9 {
		t.Fatalf("fish boost was not imported: %+v", d.replacedBoosts)
	}

	water := &WaterBundle{
		Format: WaterBundleFormat, Version: BundleVersion, Loc: "来源图",
		Cells: []WaterCell{{GX: 1, GZ: 2, Kind: "river", Depth: 20}},
	}
	if _, err := sv.ImportWaterBundle(ctx, water, "琥珀湖", "test"); err != nil {
		t.Fatalf("正常水域导入失败: %v", err)
	}
}

func TestImportFishBundleRejectsGlobalHotspotOutsideWater(t *testing.T) {
	d := &zoneConfigDeps{water: []WaterCell{{GX: 1, GZ: 1, Kind: "river", Depth: 20}}}
	sv := NewService(d)
	b := &FishBundle{
		Format: FishBundleFormat, Version: BundleVersion,
		Rows: []FishPaint{{
			FishKey: "carp", Mode: "global", Weight: 10, Color: "#fff",
			DeepMinM: 8, ZoneEnabled: true, ZoneCells: [][2]int{{9, 9}},
		}},
	}
	if _, err := sv.ImportFishBundle(context.Background(), b, "琥珀湖", "test"); err == nil {
		t.Fatal("global hotspot outside water must be rejected")
	}
	if d.replaceCalls != 0 {
		t.Fatalf("invalid import reached atomic replace: %d", d.replaceCalls)
	}
}
