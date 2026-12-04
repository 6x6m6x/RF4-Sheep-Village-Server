package paint

import (
	"context"
	"io/fs"
	"math/rand"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestWeightAt(t *testing.T) {
	base := FishPaint{Enabled: true, Mode: "global", Weight: 40, DeepMinM: 8}
	if got := WeightAt(base, 0, 0, true, false, 0); got != 40 {
		t.Fatalf("global: %v", got)
	}
	base.Mode = "deep"
	if got := WeightAt(base, 0, 0, true, true, 4); got != 0 {
		t.Fatalf("deep shallow: %v", got)
	}
	if got := WeightAt(base, 0, 0, true, true, 12); got != 40 {
		t.Fatalf("deep enough: %v", got)
	}
	base.Mode = "area"
	base.Cells = [][3]int{{3, 4, 17}}
	if got := WeightAt(base, 3*CellM+1, 4*CellM+1, true, false, 0); got != 17 {
		t.Fatalf("area hit: %v", got)
	}
	if got := WeightAt(base, 5*CellM+1, 4*CellM+1, true, false, 0); got != 0 {
		t.Fatalf("area miss: %v", got)
	}
	base.Enabled = false
	if got := WeightAt(base, 0, 0, true, false, 0); got != -1 {
		t.Fatalf("disabled: %v", got)
	}
}

func TestNormalizeAndValidate(t *testing.T) {
	p := FishPaint{Loc: " lake ", FishKey: "bream", Mode: "area", Weight: 20, ZoneMode: "bogus",
		Cells:  [][3]int{{1, 1, 3}, {1, 1, 7}, {2, 2, 5}},
		Points: [][2]int{{1, 1}, {1, 1}, {2, 2}}}
	p.NormalizeCells()
	p.NormalizePoints()
	if len(p.Cells) != 2 || p.Cells[0][2] != 7 {
		t.Fatalf("cells: %+v", p.Cells)
	}
	if len(p.Points) != 2 {
		t.Fatalf("points: %+v", p.Points)
	}
	p.ZoneMode = "" // 空值由 Validate 归一为 random
	if err := p.Validate(); err != nil {
		t.Fatalf("validate: %v", err)
	}
	if p.ZoneMode != ZoneModeRandom || p.Loc != "lake" || p.DeepMinM != 8 {
		t.Fatalf("normalize: %+v", p)
	}
	// 生态化后热点区只按手涂格生效，zone_mode 是旧兼容字段，点位退化为
	// 每条鱼自身的视觉证据标记；fixed 模式不再校验点位数量。
	p.ZoneMode = ZoneModeFixed
	p.Points = [][2]int{{1, 1}}
	if err := p.Validate(); err != nil {
		t.Fatalf("fixed mode with 1 point should pass after ecology change: %v", err)
	}
}

func TestValidateHotspotAreaFish(t *testing.T) {
	// 区域鱼热点必须落在活动区内，且不得覆盖整块活动区。
	base := FishPaint{Loc: "lake", FishKey: "bream", Mode: "area", Weight: 20, DeepMinM: 8,
		Cells: [][3]int{{1, 1, 3}, {2, 2, 5}, {3, 3, 7}}}
	ok := base
	ok.ZoneCells = [][2]int{{1, 1}, {2, 2}}
	if err := ok.Validate(); err != nil {
		t.Fatalf("valid hotspot rejected: %v", err)
	}
	outside := base
	outside.ZoneCells = [][2]int{{9, 9}}
	if err := outside.Validate(); err == nil {
		t.Fatal("hotspot outside activity cells must fail")
	}
	full := base
	full.ZoneCells = [][2]int{{1, 1}, {2, 2}, {3, 3}}
	if err := full.Validate(); err == nil {
		t.Fatal("hotspot covering whole activity area must fail")
	}
}

func TestGenerateZoneModes(t *testing.T) {
	painted := make([][2]int, 0, 60)
	for gx := 0; gx < 10; gx++ {
		for gz := 0; gz < 6; gz++ {
			painted = append(painted, [2]int{gx, gz})
		}
	}
	points := [][2]int{{1, 1}, {2, 2}, {3, 3}, {4, 4}, {5, 5}, {6, 6}}
	epoch := Epoch(time.Now())
	fixed := GenerateZone("lake", "bream", "area", painted, epoch, 128, 4, 0, nil,
		ZoneOpts{Side: 3, ZoneMode: ZoneModeFixed, Points: points})
	if len(fixed.Centers) == 0 {
		t.Fatal("fixed zone has no centers")
	}
	for _, c := range fixed.Centers {
		hit := false
		for _, p := range points {
			if c == p {
				hit = true
			}
		}
		if !hit {
			t.Fatalf("fixed center not from points: %v", c)
		}
	}
	mixed := GenerateZone("lake", "bream", "area", painted, epoch, 128, 4, 0, nil,
		ZoneOpts{Side: 3, ZoneMode: ZoneModeMixed, Points: points})
	fixedHit := false
	for _, c := range mixed.Centers {
		for _, p := range points {
			if c == p {
				fixedHit = true
			}
		}
	}
	if !fixedHit {
		t.Fatal("mixed zone has no fixed point")
	}
	again := GenerateZone("lake", "bream", "area", painted, epoch, 128, 4, 0, nil,
		ZoneOpts{Side: 3, ZoneMode: ZoneModeFixed, Points: points})
	if len(again.Cells) != len(fixed.Cells) {
		t.Fatal("generation is not deterministic for same seed")
	}
	s7, e7 := Profile(7)
	s12, e12 := Profile(12)
	if s7 != 4 || e7 != 1 || s12 != 5 || e12 != 2 {
		t.Fatal("group profile drifted")
	}
	if BlockCount("area", rand.New(rand.NewSource(1))) < 1 {
		t.Fatal("block count must be positive")
	}
}

func TestBuildZonesGroupAndManual(t *testing.T) {
	in := BuildInput{
		Loc: "lake", Epoch: 100, Span: 128, Boost: 4,
		Roster: []RosterEntry{{FishKey: "bream", Catches: 40}, {FishKey: "bream2", Catches: 30}, {FishKey: "perch", Catches: 20}},
		Paints: map[string]FishPaint{
			"bream":  {Mode: "area", Group: "breams", ZoneEnabled: true, ZoneMode: ZoneModeFixed, Points: [][2]int{{3, 3}, {4, 4}, {5, 5}, {6, 6}, {7, 7}}, Cells: [][3]int{{3, 3, 2}, {4, 4, 2}, {5, 5, 2}}},
			"bream2": {Mode: "area", Group: "breams", ZoneEnabled: true, ZoneMode: ZoneModeFixed, Cells: [][3]int{{6, 6, 2}}},
		},
		Water: []WaterCell{{GX: 3, GZ: 3, Kind: "river", Depth: 20}, {GX: 4, GZ: 4, Kind: "river", Depth: 20},
			{GX: 5, GZ: 5, Kind: "river", Depth: 20}, {GX: 6, GZ: 6, Kind: "river", Depth: 20}, {GX: 7, GZ: 7, Kind: "river", Depth: 20}},
		Manual: map[string]FishActiveZone{"bream2": {Cells: [][2]int{{20, 20}}, Centers: [][2]int{{20, 20}}, TempWeight: 9, Side: 3}},
	}
	zones := BuildZones(in)
	if len(zones) != 3 {
		t.Fatalf("zones: %d", len(zones))
	}
	a, b := zones[0], zones[1]
	if len(a.Cells) != 1 || len(b.Cells) != 1 || a.Cells[0] != b.Cells[0] {
		t.Fatalf("same group must share cells: %+v %+v", a, b)
	}
	if !b.Manual || b.TempWeight != 9 || b.Cells[0] != [2]int{20, 20} {
		t.Fatalf("manual override lost: %+v", b)
	}
	if len(zones[2].Cells) != 0 || zones[2].Mode != "global" {
		t.Fatalf("global fish should have empty zone: %+v", zones[2])
	}
}

func TestBuildZonesGlobalUniversalPointsAndExclusive(t *testing.T) {
	globalPoints := [][2]int{{1, 1}, {12, 1}, {24, 1}, {36, 1}, {48, 1}}
	areaPoints := [][2]int{{1, 60}, {12, 60}, {24, 60}, {36, 60}, {48, 60}}
	makeWater := func(points [][2]int) []WaterCell {
		var out []WaterCell
		seen := map[[2]int]bool{}
		for _, p := range points {
			for dx := -1; dx <= 1; dx++ {
				for dz := -1; dz <= 1; dz++ {
					k := [2]int{p[0] + dx, p[1] + dz}
					if seen[k] {
						continue
					}
					seen[k] = true
					out = append(out, WaterCell{GX: k[0], GZ: k[1], Kind: "river", Depth: 20})
				}
			}
		}
		return out
	}
	water := append(makeWater(globalPoints), makeWater(areaPoints)...)
	var areaCells [][3]int
	for _, p := range areaPoints {
		areaCells = append(areaCells, [3]int{p[0], p[1], 30})
	}
	in := BuildInput{
		Loc: "lake", Epoch: 100, Span: 128, Boost: 4,
		Roster: []RosterEntry{{FishKey: "g1", Catches: 50}, {FishKey: "g2", Catches: 40}, {FishKey: "a1", Catches: 30}},
		Paints: map[string]FishPaint{
			"g1": {Mode: "global", ZoneEnabled: true},
			"g2": {Mode: "global", ZoneEnabled: false},
			"a1": {Mode: "area", ZoneEnabled: true, ZoneMode: ZoneModeFixed, Points: areaPoints, Cells: areaCells},
		},
		GlobalZone: GlobalZonePoints{ZoneMode: ZoneModeFixed, Points: globalPoints},
		Water:      water,
	}
	zones := BuildZones(in)
	if len(zones) != 3 {
		t.Fatalf("zones=%d want 3", len(zones))
	}
	byKey := map[string]FishActiveZone{}
	for _, z := range zones {
		byKey[z.FishKey] = z
	}
	if len(byKey["g1"].Cells) == 0 {
		t.Fatalf("enabled global fish got no zone: %+v", byKey["g1"])
	}
	if len(byKey["g2"].Cells) != 0 {
		t.Fatalf("disabled global fish still has zone: %+v", byKey["g2"])
	}
	if len(byKey["a1"].Cells) == 0 {
		t.Fatalf("area fish lost its own points: %+v", byKey["a1"])
	}
	occupied := map[[2]int]string{}
	for _, key := range []string{"g1", "a1"} {
		for _, c := range byKey[key].Cells {
			p := [2]int{c[0], c[1]}
			if prev, ok := occupied[p]; ok {
				t.Fatalf("cell %v occupied by both %s and %s", p, prev, key)
			}
			occupied[p] = key
		}
	}
	for _, c := range byKey["g1"].Cells {
		hit := false
		for _, p := range globalPoints {
			if c[0] >= p[0]-1 && c[0] <= p[0]+1 && c[1] >= p[1]-1 && c[1] <= p[1]+1 {
				hit = true
			}
		}
		if !hit {
			t.Fatalf("global zone left universal points: %v", c)
		}
	}
}

func TestWebFS(t *testing.T) {
	f, err := fs.ReadFile(WebFS(), "paint.js")
	if err != nil {
		t.Fatalf("embed paint.js: %v", err)
	}
	if len(f) < 1000 {
		t.Fatal("embedded paint.js looks empty")
	}
}

// zoneConfigDeps 只记录 SaveZoneConfig 会用到的调用，其余接口给空实现。
type zoneConfigDeps struct {
	configs        []ZoneConfigItem
	queues         []string
	audits         []string
	water          []WaterCell
	replacedRows   []FishPaint
	replacedBoosts map[string]FishBoost
	saveCalls      int
	clearCalls     int
	replaceCalls   int
}

func (d *zoneConfigDeps) ListFishPaint(context.Context, string) ([]FishPaint, error) { return nil, nil }
func (d *zoneConfigDeps) FishPaintWeightLimit(context.Context, string) int           { return 100 }
func (d *zoneConfigDeps) FishPaintPresets(context.Context, string) map[string]int    { return nil }
func (d *zoneConfigDeps) FishExists(context.Context, string) (bool, error)           { return true, nil }
func (d *zoneConfigDeps) SaveFishPaint(context.Context, *FishPaint, string) error {
	d.saveCalls++
	return nil
}
func (d *zoneConfigDeps) ReplaceFishPaintLoc(_ context.Context, _ string, rows []FishPaint, boosts map[string]FishBoost, _ string) error {
	d.replaceCalls++
	d.replacedRows = append([]FishPaint(nil), rows...)
	d.replacedBoosts = boosts
	return nil
}
func (d *zoneConfigDeps) DeleteFishPaint(context.Context, string, string) error { return nil }
func (d *zoneConfigDeps) ClearFishPaintLoc(context.Context, string) error {
	d.clearCalls++
	return nil
}
func (d *zoneConfigDeps) FishPaintGroupFor(context.Context, string, string) string { return "" }
func (d *zoneConfigDeps) FishPaintGroupKeys(context.Context, string, string, string) ([]string, error) {
	return nil, nil
}
func (d *zoneConfigDeps) SetFishPaintZoneConfigs(_ context.Context, _ string, items []ZoneConfigItem) error {
	d.configs = append(d.configs, items...)
	return nil
}
func (d *zoneConfigDeps) SetFishPaintZoneConfigForKeys(_ context.Context, _ string, keys []string, mode string, points [][2]int) error {
	for _, key := range keys {
		d.configs = append(d.configs, ZoneConfigItem{FishKey: key, ZoneMode: mode, ZonePoints: points})
	}
	return nil
}
func (d *zoneConfigDeps) SetFishPaintZoneEnabled(context.Context, string, string, bool) error {
	return nil
}
func (d *zoneConfigDeps) GetGlobalZonePoints(_ context.Context, loc string) (GlobalZonePoints, error) {
	return GlobalZonePoints{Loc: loc}, nil
}
func (d *zoneConfigDeps) SaveGlobalZonePoints(context.Context, *GlobalZonePoints, string) error {
	return nil
}
func (d *zoneConfigDeps) ClearGlobalZonePoints(context.Context, string) error { return nil }
func (d *zoneConfigDeps) ListFishWaterCells(context.Context, string) ([]WaterCell, error) {
	return append([]WaterCell(nil), d.water...), nil
}
func (d *zoneConfigDeps) ReplaceFishWaterCells(context.Context, string, []WaterCell) error {
	return nil
}
func (d *zoneConfigDeps) TrimGlobalHotspotsToWater(context.Context, string, []WaterCell, string) (int, int, error) {
	return 0, 0, nil
}
func (d *zoneConfigDeps) ListFishActiveZones(context.Context) ([]FishActiveZone, error) {
	return nil, nil
}
func (d *zoneConfigDeps) UpdateFishActiveZoneEdit(context.Context, string, string, *float64, *[][2]int, *[][2]int) error {
	return nil
}
func (d *zoneConfigDeps) ClearFishActiveZoneManual(context.Context, string) error { return nil }
func (d *zoneConfigDeps) UpdateFishBoost(context.Context, string, string, float64, string) error {
	return nil
}
func (d *zoneConfigDeps) FishBoostFor(context.Context, string, string) (float64, string, bool) {
	return 12, "fish_config_all_20261202_tier3_6_12", true
}
func (d *zoneConfigDeps) Hotspots(context.Context, string) ([]HotSpotRow, error) { return nil, nil }
func (d *zoneConfigDeps) TunableGet(context.Context, string) (string, bool, error) {
	return "", false, nil
}
func (d *zoneConfigDeps) TunableSet(context.Context, string, string, string) error { return nil }
func (d *zoneConfigDeps) QueuePush(_ context.Context, payload string) error {
	d.queues = append(d.queues, payload)
	return nil
}
func (d *zoneConfigDeps) Audit(_ context.Context, _, action, _, detail string) error {
	d.audits = append(d.audits, action+" "+detail)
	return nil
}
func (d *zoneConfigDeps) Warn(string, ...any)        {}
func (d *zoneConfigDeps) Actor(*http.Request) string { return "test" }

func TestSaveZoneConfigImmediate(t *testing.T) {
	d := &zoneConfigDeps{}
	sv := NewService(d)
	pts := [][2]int{{1, 1}, {2, 2}, {3, 3}, {4, 4}, {5, 5}, {5, 5}}
	err := sv.SaveZoneConfig(context.Background(), "琥珀湖", []ZoneConfigItem{
		{FishKey: "carp", ZoneMode: "fixed", ZonePoints: pts},
		{FishKey: "bream", ZoneMode: "bogus", ZonePoints: nil},
	}, "test")
	if err != nil {
		t.Fatalf("save: %v", err)
	}
	if len(d.configs) != 2 || d.configs[0].ZoneMode != ZoneModeFixed || d.configs[1].ZoneMode != ZoneModeRandom {
		t.Fatalf("configs: %+v", d.configs)
	}
	if len(d.configs[0].ZonePoints) != 5 {
		t.Fatalf("duplicate points not removed: %+v", d.configs[0].ZonePoints)
	}
	if len(d.queues) != 1 || !strings.Contains(d.queues[0], "rebuild_fish_active_zones") || !strings.Contains(d.queues[0], "琥珀湖") {
		t.Fatalf("queue: %+v", d.queues)
	}
	if len(d.audits) != 1 || !strings.Contains(d.audits[0], "fish_zone_config_save") {
		t.Fatalf("audit: %+v", d.audits)
	}

	d2 := &zoneConfigDeps{}
	if err := NewService(d2).SaveZoneConfig(context.Background(), "琥珀湖", []ZoneConfigItem{
		{FishKey: "carp", ZoneMode: "fixed", ZonePoints: [][2]int{{1, 1}}},
	}, "test"); err == nil || len(d2.configs) != 0 {
		t.Fatalf("fixed mode with 1 point must be rejected, configs=%+v err=%v", d2.configs, err)
	}
}

func TestSavePaintRejectsGlobalHotspotOutsideWater(t *testing.T) {
	d := &zoneConfigDeps{water: []WaterCell{{GX: 1, GZ: 1, Kind: "river", Depth: 20}}}
	sv := NewService(d)
	p := &FishPaint{
		Loc: "琥珀湖", FishKey: "carp", Mode: "global", Weight: 20, Color: "#fff",
		DeepMinM: 8, ZoneEnabled: true, ZoneCells: [][2]int{{9, 9}},
	}
	if err := sv.SavePaint(context.Background(), p, "test"); err == nil || !strings.Contains(err.Error(), "不在水域") {
		t.Fatalf("SavePaint error=%v, want water validation", err)
	}
	if d.saveCalls != 0 {
		t.Fatalf("invalid hotspot reached SaveFishPaint: calls=%d", d.saveCalls)
	}
}

func TestSavePaintRejectsDeepHotspotBelowThreshold(t *testing.T) {
	d := &zoneConfigDeps{water: []WaterCell{{GX: 1, GZ: 1, Kind: "river", Depth: 10}}}
	sv := NewService(d)
	p := &FishPaint{
		Loc: "琥珀湖", FishKey: "carp", Mode: "deep", Weight: 20, Color: "#fff",
		DeepMinM: 15, ZoneEnabled: true, ZoneCells: [][2]int{{1, 1}},
	}
	if err := sv.SavePaint(context.Background(), p, "test"); err == nil || !strings.Contains(err.Error(), "阈值范围") {
		t.Fatalf("SavePaint error=%v, want deep threshold validation", err)
	}
}
