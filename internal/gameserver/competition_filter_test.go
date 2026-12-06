package gameserver

import (
	"testing"

	"rf4server/internal/store"
)

// 严格过滤（手册 §4.2）：比赛设定条件后，只有同时满足全部条件的渔获才计分。
// 覆盖鱼种/地图/钓法/竿型/竿强/钓组六个维度，且开关=0/值=0 表示不限制。
func TestCatchMatchesFilterAllDimensions(t *testing.T) {
	base := store.CatchRecord{
		FishKey: "perch", LocLevel: "level_002_kirzah_river",
		TackleCat: 3, RodType: 10, RodPower: 4, RigType: 12,
	}
	cases := []struct {
		name string
		cond competitionCond
		mapK string
		fish map[string]bool
		r    store.CatchRecord
		want bool
	}{
		{"无条件全收", competitionCond{}, "", nil, base, true},
		{"鱼种命中", competitionCond{}, "", map[string]bool{"perch": true}, base, true},
		{"鱼种不符", competitionCond{}, "", map[string]bool{"carp": true}, base, false},
		{"地图命中", competitionCond{}, "level_002_kirzah_river", nil, base, true},
		{"地图不符", competitionCond{}, "level_001_lake", nil, base, false},
		{"地图未知不排除", competitionCond{}, "level_001_lake", nil, store.CatchRecord{FishKey: "perch"}, true},
		{"钓法命中", competitionCond{GearOn: 1, Gear: 3}, "", nil, base, true},
		{"钓法不符", competitionCond{GearOn: 1, Gear: 1}, "", nil, base, false},
		{"钓法开关关不限", competitionCond{GearOn: 0, Gear: 1}, "", nil, base, true},
		{"竿型命中", competitionCond{RodOn: 1, Rod: 10}, "", nil, base, true},
		{"竿型不符", competitionCond{RodOn: 1, Rod: 4}, "", nil, base, false},
		{"竿强命中", competitionCond{RodPowerOn: 1, RodPower: 4}, "", nil, base, true},
		{"竿强不符", competitionCond{RodPowerOn: 1, RodPower: 6}, "", nil, base, false},
		{"钓组命中", competitionCond{RigOn: 1, Rig: 12}, "", nil, base, true},
		{"钓组不符", competitionCond{RigOn: 1, Rig: 8}, "", nil, base, false},
	}
	for _, tc := range cases {
		r := tc.r
		if got := catchMatchesFilter(&r, tc.cond, tc.mapK, tc.fish); got != tc.want {
			t.Errorf("%s: got %v want %v", tc.name, got, tc.want)
		}
	}
}

// 多条件同时设置：只有全部命中才计入（真官服严格过滤口径）。
func TestCatchMatchesFilterAllTogether(t *testing.T) {
	r := store.CatchRecord{
		FishKey: "perch", LocLevel: "level_002_kirzah_river",
		TackleCat: 3, RodType: 10, RodPower: 4, RigType: 12,
	}
	cond := competitionCond{GearOn: 1, Gear: 3, RodOn: 1, Rod: 10, RodPowerOn: 1, RodPower: 4, RigOn: 1, Rig: 12}
	fish := map[string]bool{"perch": true}
	if !catchMatchesFilter(&r, cond, "level_002_kirzah_river", fish) {
		t.Fatal("全部条件命中应计入")
	}
	// 只差一个维度：钓组不符 → 整条排除。
	r.RigType = 8
	if catchMatchesFilter(&r, cond, "level_002_kirzah_river", fish) {
		t.Fatal("任一条件不符都应排除（严格过滤）")
	}
}
