package store

import (
	"context"
	"io/fs"
	"path/filepath"
	"testing"
)

func TestReplaceFishPaintLocRollsBackOnFailure(t *testing.T) {
	db, err := Open(filepath.Join(t.TempDir(), "paint-replace.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if err := db.Migrate(); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	old := FishPaint{Loc: "lake", FishKey: "old", Mode: "global", Weight: 10, Color: "#fff", DeepMinM: 8, Enabled: true}
	if err := db.SaveFishPaint(ctx, &old, "test"); err != nil {
		t.Fatal(err)
	}
	if _, err := db.SQL.Exec(`
		CREATE TRIGGER reject_fish_paint_import
		BEFORE INSERT ON fish_paint
		WHEN NEW.fish_key='bad'
		BEGIN SELECT RAISE(ABORT,'bad row'); END`); err != nil {
		t.Fatal(err)
	}
	rows := []FishPaint{
		{Loc: "lake", FishKey: "new", Mode: "global", Weight: 20, Color: "#fff", DeepMinM: 8, Enabled: true},
		{Loc: "lake", FishKey: "bad", Mode: "global", Weight: 30, Color: "#fff", DeepMinM: 8, Enabled: true},
	}
	if err := db.ReplaceFishPaintLoc(ctx, "lake", rows, nil, "test"); err == nil {
		t.Fatal("replace should fail")
	}
	got, err := db.ListFishPaint(ctx, "lake")
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].FishKey != "old" {
		t.Fatalf("failed replace did not preserve old rows: %+v", got)
	}
}

func TestReplaceFishPaintLocImportsBoosts(t *testing.T) {
	db, err := Open(filepath.Join(t.TempDir(), "paint-boosts.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if err := db.Migrate(); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	rows := []FishPaint{{
		Loc: "lake", FishKey: "carp", Mode: "global", Weight: 4, Color: "#fff",
		DeepMinM: 8, Enabled: true,
	}}
	if err := db.ReplaceFishPaintLoc(ctx, "lake", rows, map[string]FishBoost{
		"carp": {Boost: 9, Source: "admin"},
	}, "test"); err != nil {
		t.Fatal(err)
	}
	boost, rarity, source, found := db.FishActiveBoostInfoFor(ctx, "lake", "carp")
	if !found || boost != 9 || rarity != 1 || source != "admin" {
		t.Fatalf("imported boost=%v rarity=%d source=%q found=%v", boost, rarity, source, found)
	}
}

func TestDeleteFishPaintRemovesBoost(t *testing.T) {
	db, err := Open(filepath.Join(t.TempDir(), "paint-delete-boost.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if err := db.Migrate(); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	rows := []FishPaint{{Loc: "lake", FishKey: "carp", Mode: "global", Weight: 4, Color: "#fff", DeepMinM: 8, Enabled: true}}
	if err := db.ReplaceFishPaintLoc(ctx, "lake", rows, map[string]FishBoost{"carp": {Boost: 9, Source: "admin"}}, "test"); err != nil {
		t.Fatal(err)
	}
	if err := db.DeleteFishPaint(ctx, "lake", "carp"); err != nil {
		t.Fatal(err)
	}
	if _, found := db.FishActiveBoostFor(ctx, "lake", "carp"); found {
		t.Fatal("deleted fish kept a stale boost row")
	}
}

func TestUpdateFishActiveZoneEditRollsBackOnBoostFailure(t *testing.T) {
	db, err := Open(filepath.Join(t.TempDir(), "active-zone-edit.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if err := db.Migrate(); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if _, err := db.SQL.Exec(`
		INSERT INTO fish_active_zone(loc,fish_key,mode,temp_weight,cells_json,epoch,reset_ts,updated_ts,manual,side,centers_json)
		VALUES('lake','carp','area',4,'[[0,0]]',1,0,0,0,3,'[[0,0]]');
		CREATE TRIGGER reject_boost_write
		BEFORE INSERT ON fish_active_boost
		BEGIN SELECT RAISE(ABORT,'boost failure'); END`); err != nil {
		t.Fatal(err)
	}
	weight := 9.0
	if err := db.UpdateFishActiveZoneEdit(ctx, "lake", "carp", &weight, nil, nil); err == nil {
		t.Fatal("edit should fail")
	}
	var tempWeight float64
	var manual int
	if err := db.SQL.QueryRowContext(ctx,
		`SELECT temp_weight,manual FROM fish_active_zone WHERE loc='lake' AND fish_key='carp'`,
	).Scan(&tempWeight, &manual); err != nil {
		t.Fatal(err)
	}
	if tempWeight != 4 || manual != 0 {
		t.Fatalf("failed edit leaked partial update: temp_weight=%v manual=%d", tempWeight, manual)
	}
}

func TestSetFishPaintZoneConfigForKeysIsAtomic(t *testing.T) {
	db, err := Open(filepath.Join(t.TempDir(), "zone-config-atomic.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if err := db.Migrate(); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	for _, key := range []string{"good", "bad"} {
		p := FishPaint{Loc: "lake", FishKey: key, Mode: "area", Weight: 10, Color: "#fff",
			DeepMinM: 8, Enabled: true, Cells: [][3]int{{0, 0, 10}}, ZoneMode: "random"}
		if err := db.SaveFishPaint(ctx, &p, "test"); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := db.SQL.Exec(`
		CREATE TRIGGER reject_zone_config
		BEFORE UPDATE ON fish_paint
		WHEN NEW.fish_key='bad'
		BEGIN SELECT RAISE(ABORT,'zone config failure'); END`); err != nil {
		t.Fatal(err)
	}
	if err := db.SetFishPaintZoneConfigForKeys(ctx, "lake", []string{"good", "bad"}, "fixed", [][2]int{{1, 1}}); err == nil {
		t.Fatal("group config update should fail")
	}
	var mode string
	if err := db.SQL.QueryRowContext(ctx,
		`SELECT zone_mode FROM fish_paint WHERE loc='lake' AND fish_key='good'`,
	).Scan(&mode); err != nil {
		t.Fatal(err)
	}
	if mode != "random" {
		t.Fatalf("failed group update leaked partial mode: %q", mode)
	}
}

func TestSetFishPaintZoneConfigForKeysRejectsMissingFish(t *testing.T) {
	db, err := Open(filepath.Join(t.TempDir(), "zone-config-missing.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if err := db.Migrate(); err != nil {
		t.Fatal(err)
	}
	if err := db.SetFishPaintZoneConfigForKeys(context.Background(), "lake", []string{"missing"}, "random", nil); err == nil {
		t.Fatal("missing fish must fail instead of reporting success")
	}
}

func TestSetFishPaintZoneConfigsIsAtomicAcrossItems(t *testing.T) {
	db, err := Open(filepath.Join(t.TempDir(), "zone-config-items.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if err := db.Migrate(); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	p := FishPaint{Loc: "lake", FishKey: "good", Mode: "area", Weight: 10, Color: "#fff",
		DeepMinM: 8, Enabled: true, Cells: [][3]int{{0, 0, 10}}, ZoneMode: "random"}
	if err := db.SaveFishPaint(ctx, &p, "test"); err != nil {
		t.Fatal(err)
	}
	err = db.SetFishPaintZoneConfigs(ctx, "lake", []FishZoneConfigItem{
		{FishKey: "good", ZoneMode: "fixed", ZonePoints: [][2]int{{1, 1}}},
		{FishKey: "missing", ZoneMode: "fixed", ZonePoints: [][2]int{{2, 2}}},
	})
	if err == nil {
		t.Fatal("batch zone config should fail on missing item")
	}
	var mode string
	if err := db.SQL.QueryRowContext(ctx,
		`SELECT zone_mode FROM fish_paint WHERE loc='lake' AND fish_key='good'`,
	).Scan(&mode); err != nil {
		t.Fatal(err)
	}
	if mode != "random" {
		t.Fatalf("batch leaked partial zone mode: %q", mode)
	}
}

func TestEcologyColumnMigrationsHandlePartialColumns(t *testing.T) {
	db := openCatchHistoryDBAtVersion(t, 90)
	if _, err := db.SQL.Exec(`ALTER TABLE fish_paint ADD COLUMN group_name TEXT NOT NULL DEFAULT ''`); err != nil {
		t.Fatal(err)
	}
	if err := db.Migrate(); err != nil {
		t.Fatal(err)
	}
	assertCount(t, db, `SELECT COUNT(*) FROM pragma_table_info('fish_paint') WHERE name='group_name'`, 1)
	assertCount(t, db, `SELECT COUNT(*) FROM pragma_table_info('fish_active_zone') WHERE name='side'`, 1)
}

func TestEcologyZoneEnabledBackfillSurvivesExistingColumn(t *testing.T) {
	db := openCatchHistoryDBAtVersion(t, 93)
	if _, err := db.SQL.Exec(`
		ALTER TABLE fish_paint ADD COLUMN zone_enabled INTEGER NOT NULL DEFAULT 1;
		INSERT INTO fish_paint(loc,fish_key,mode,weight,color,deep_min_m,cells_json,enabled,updated_ts,updated_by,group_name,zone_mode,zone_points_json)
		VALUES('lake','global','global',10,'#fff',8,'',1,0,'','','random','');`); err != nil {
		t.Fatal(err)
	}
	if err := db.Migrate(); err != nil {
		t.Fatal(err)
	}
	assertCount(t, db, `SELECT COUNT(*) FROM fish_paint WHERE fish_key='global' AND zone_enabled=0`, 1)
}

func TestFishActiveBoostDefaultsSeeded(t *testing.T) {
	db, err := Open(filepath.Join(t.TempDir(), "boost-defaults.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if err := db.Migrate(); err != nil {
		t.Fatal(err)
	}
	var presetCount int
	if err := db.SQL.QueryRow(`SELECT COUNT(*) FROM brush_weight_preset WHERE weight>0`).Scan(&presetCount); err != nil {
		t.Fatal(err)
	}
	if presetCount == 0 {
		t.Fatal("brush weight presets are empty")
	}
	assertCount(t, db, `
		SELECT COUNT(*)
		  FROM brush_weight_preset p
		  LEFT JOIN fish_active_boost b ON b.loc=p.loc AND b.fish_key=p.fish_key
		 WHERE p.weight>0 AND b.loc IS NULL`, 0)
	assertCount(t, db, `
		SELECT COUNT(*)
		  FROM brush_weight_preset p
		  JOIN fish_active_boost b ON b.loc=p.loc AND b.fish_key=p.fish_key
		 WHERE (p.weight<=5 AND (b.boost<>3 OR b.rarity_class<>1))
		    OR (p.weight>5 AND p.weight<=12 AND (b.boost<>6 OR b.rarity_class<>2))
		    OR (p.weight>12 AND (b.boost<>12 OR b.rarity_class<>4))`, 0)
}

func TestBaitFirstRollDefaultsOff(t *testing.T) {
	db, err := Open(filepath.Join(t.TempDir(), "bait-first-default.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if err := db.Migrate(); err != nil {
		t.Fatal(err)
	}
	var value string
	if err := db.SQL.QueryRow(`SELECT value FROM tunables WHERE key='bait_first_roll_enabled'`).Scan(&value); err != nil {
		t.Fatal(err)
	}
	if value != "0" {
		t.Fatalf("bait_first_roll_enabled=%q, want 0", value)
	}
}

func TestFishActiveBoostFallsBackToCurrentPaintWeight(t *testing.T) {
	db, err := Open(filepath.Join(t.TempDir(), "boost-fallback.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if err := db.Migrate(); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	p := FishPaint{Loc: "custom-lake", FishKey: "rare", Mode: "global", Weight: 4, Color: "#fff", DeepMinM: 8, Enabled: true}
	if err := db.SaveFishPaint(ctx, &p, "test"); err != nil {
		t.Fatal(err)
	}
	boost, rarity, source, found := db.FishActiveBoostInfoFor(ctx, p.Loc, p.FishKey)
	if !found || boost != 3 || rarity != 1 || source != "fish_config_all_20261202_tier3_6_12" {
		t.Fatalf("fallback boost=%v rarity=%d source=%q found=%v", boost, rarity, source, found)
	}
}

func TestFishActiveBoostDefaultTierTracksChangedPaintWeight(t *testing.T) {
	db, err := Open(filepath.Join(t.TempDir(), "boost-weight-change.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if err := db.Migrate(); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	p := FishPaint{Loc: "克马羚诺也湖", FishKey: "midori_g", Mode: "global", Weight: 50, Color: "#fff", DeepMinM: 8, Enabled: true}
	if err := db.SaveFishPaint(ctx, &p, "test"); err != nil {
		t.Fatal(err)
	}
	boost, rarity, source, found := db.FishActiveBoostInfoFor(ctx, p.Loc, p.FishKey)
	if !found || boost != 12 || rarity != 4 || source == "" {
		t.Fatalf("default tier stayed stale: boost=%v rarity=%d source=%q found=%v", boost, rarity, source, found)
	}
	if err := db.UpdateFishActiveBoostValue(ctx, p.Loc, p.FishKey, 9, "admin"); err != nil {
		t.Fatal(err)
	}
	if _, rarity, _, _ := db.FishActiveBoostInfoFor(ctx, p.Loc, p.FishKey); rarity != 4 {
		t.Fatalf("admin boost rarity=%d, want current tier 4", rarity)
	}
}

func TestEcologyMigrationsRemapLegacyBranch(t *testing.T) {
	db := openCatchHistoryDBAtVersion(t, 74)
	type branchMigration struct {
		version int64
		oldName string
		file    string
	}
	migrations := []branchMigration{
		{75, "migrations/00075_fish_paint.sql", "migrations/00087_fish_paint.sql"},
		{76, "migrations/00076_brush_weight_preset.sql", "migrations/00088_brush_weight_preset.sql"},
		{77, "migrations/00077_fish_active_zone.sql", "migrations/00089_fish_active_zone.sql"},
		{78, "migrations/00078_fish_water_mask.sql", "migrations/00090_fish_water_mask.sql"},
		{79, "migrations/00079_fish_active_zone_manual.sql", "migrations/00091_fish_active_zone_manual.sql"},
		{80, "migrations/00080_fish_paint_group.sql", "migrations/00092_fish_paint_group.sql"},
		{81, "migrations/00081_fish_zone_pins.sql", "migrations/00093_fish_zone_pins.sql"},
		{82, "migrations/00082_fish_zone_enabled.sql", "migrations/00094_fish_zone_enabled.sql"},
		{83, "migrations/00083_fish_global_zone_points.sql", "migrations/00095_fish_global_zone_points.sql"},
		{84, "migrations/00084_bait_first_tunables.sql", "migrations/00096_bait_first_tunables.sql"},
		{85, "migrations/00085_fish_hotspot_cells.sql", "migrations/00097_fish_hotspot_cells.sql"},
		{86, "migrations/00086_fish_active_boost.sql", "migrations/00098_fish_active_boost.sql"},
	}
	for _, m := range migrations {
		body, err := fs.ReadFile(migrationsFS, m.file)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := db.SQL.Exec(string(body)); err != nil {
			t.Fatalf("seed legacy migration %s: %v", m.oldName, err)
		}
		if _, err := db.SQL.Exec(`INSERT INTO schema_migrations VALUES(?,?,0)`, m.version, m.oldName); err != nil {
			t.Fatal(err)
		}
	}
	if err := db.Migrate(); err != nil {
		t.Fatal(err)
	}
	assertCount(t, db, `SELECT COUNT(*) FROM schema_migrations WHERE version=75 AND name='migrations/00075_runtime_uid_indexes.sql'`, 1)
	assertCount(t, db, `SELECT COUNT(*) FROM schema_migrations WHERE name IN (
		'migrations/00075_fish_paint.sql','migrations/00076_brush_weight_preset.sql',
		'migrations/00077_fish_active_zone.sql','migrations/00078_fish_water_mask.sql',
		'migrations/00079_fish_active_zone_manual.sql','migrations/00080_fish_paint_group.sql',
		'migrations/00081_fish_zone_pins.sql','migrations/00082_fish_zone_enabled.sql',
		'migrations/00083_fish_global_zone_points.sql','migrations/00084_bait_first_tunables.sql',
		'migrations/00085_fish_hotspot_cells.sql','migrations/00086_fish_active_boost.sql')`, 0)
	assertCount(t, db, `SELECT COUNT(*) FROM schema_migrations WHERE version BETWEEN 87 AND 99`, 13)
}
