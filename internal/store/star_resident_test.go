package store

import (
	"context"
	"path/filepath"
	"testing"
)

// replayMigration113 在已跑完全量迁移的库上重建 00113 前置状态，然后由调用方
// 灌老数据、再执行仓库里真实的 00113 迁移体——测的是实际迁移 SQL 而非副本。
func resetToBefore113(t *testing.T, db *DB) {
	t.Helper()
	ctx := context.Background()
	for _, q := range []string{
		`DROP TABLE IF EXISTS star_resident_catch`,
		`DROP TABLE IF EXISTS star_resident`,
		`DELETE FROM schema_migrations WHERE name='migrations/00113_star_resident.sql'`,
		`CREATE TABLE named_fish(fish_id TEXT PRIMARY KEY, species TEXT, name TEXT, owner TEXT, place TEXT,
			weight_g INTEGER, length_m REAL, grade INTEGER, ts REAL, catches INTEGER NOT NULL DEFAULT 0,
			uid INTEGER NOT NULL DEFAULT 0, catch_ts REAL NOT NULL DEFAULT 0)`,
	} {
		if _, err := db.SQL.ExecContext(ctx, q); err != nil {
			t.Fatalf("replay 前置 %q: %v", q, err)
		}
	}
}

func apply113(t *testing.T, db *DB) {
	t.Helper()
	body, err := migrationsFS.ReadFile("migrations/00113_star_resident.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.SQL.ExecContext(context.Background(), string(body)); err != nil {
		t.Fatalf("执行 00113: %v", err)
	}
}

// TestStarResidentSchemaReplacesNamedFish 锁定 00113：旧表必须消失，两张新表就位。
func TestStarResidentSchemaReplacesNamedFish(t *testing.T) {
	db, err := Open(filepath.Join(t.TempDir(), "r.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := db.Migrate(); err != nil {
		t.Fatal(err)
	}
	for _, table := range []string{"star_resident", "star_resident_catch"} {
		var n int
		if err := db.SQL.QueryRow(
			`SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name=?`, table).Scan(&n); err != nil || n != 1 {
			t.Fatalf("缺少表 %s: n=%d err=%v", table, n, err)
		}
	}
	var old int
	if err := db.SQL.QueryRow(
		`SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name='named_fish'`).Scan(&old); err != nil || old != 0 {
		t.Fatalf("旧表 named_fish 应被删除: n=%d err=%v", old, err)
	}
}

// TestStarResidentMigrationKeepsLegacyData 验证 00113 搬本体、还原 history、
// 排除 admin_record_restore 虚拟纪录、catches 取 MAX。
func TestStarResidentMigrationKeepsLegacyData(t *testing.T) {
	db, err := Open(filepath.Join(t.TempDir(), "r.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := db.Migrate(); err != nil {
		t.Fatal(err)
	}
	// 重建 00113 前置状态：先灌老数据，再跑真实 00113。
	resetToBefore113(t, db)
	ctx := context.Background()
	if _, err := db.SQL.ExecContext(ctx, `
		INSERT INTO named_fish(fish_id,species,name,owner,place,weight_g,length_m,grade,ts,catches,uid,catch_ts)
		VALUES('fish-a','perch','Old Soldier','Alice','level_019_american_pond',3235,0.655,4,1700000000,3,100,1700000100),
		      ('fish-b','perch','Runner','Bob','lvl9_20',5000,0.8,4,1700000200,2,101,1700000300)`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.SQL.ExecContext(ctx, `
		INSERT INTO catch_log(ts,loc,fish_key,weight_g,length_m,source,bait,loc_level,uid,catch_guid) VALUES
		(1700000100,'x','perch',3200,0.65,'catch','bait_a','level_019_american_pond',100,'g1'),
		(1700000150,'x','perch',3235,0.655,'catch','bait_b','level_019_american_pond',100,'g2'),
		(1700000200,'x','perch',3300,0.66,'catch','bait_c','lvl9_20',999,'g3'),
		(1700000250,'x','perch',3400,0.67,'admin_record_restore','fake','lvl9_20',888,'g4')`); err != nil {
		t.Fatal(err)
	}
	apply113(t, db)
	var n int
	if err := db.SQL.QueryRow(`SELECT COUNT(*) FROM star_resident`).Scan(&n); err != nil || n != 2 {
		t.Fatalf("本体搬移数=%d err=%v", n, err)
	}
	h, err := db.StarResidentHistoryList(ctx, "fish-a")
	if err != nil || len(h) != 2 {
		t.Fatalf("fish-a history=%d err=%v", len(h), err)
	}
	if h[1].ID != 100 || h[0].Bait != "bait_a" {
		t.Fatalf("history 内容错误: %+v", h)
	}
	sr, err := db.StarResidentGet(ctx, "fish-a")
	if err != nil || sr.Catches != 3 {
		t.Fatalf("catches 应保持 MAX(3,2)=3: %v %+v", err, sr)
	}
	// fish-a 的 history 有 2 条，旧计数 3 → 保持 3；fish-b history 1 条，旧计数 2 → 保持 2。
	srB, _ := db.StarResidentGet(ctx, "fish-b")
	if srB.Catches != 2 {
		t.Fatalf("fish-b catches=%d want 2", srB.Catches)
	}
}

// TestStarResidentLifecycle 锁定完整生命周期：命名首条 history → 放生增重回池
// → 入护移除出榜 → 重放幂等，并验证历史快照不回写。
func TestStarResidentLifecycle(t *testing.T) {
	db, err := Open(filepath.Join(t.TempDir(), "r.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := db.Migrate(); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	sr := &StarResident{
		FishID: "star-1", Species: "perch", Name: "Old Soldier", Owner: "Alice", UID: 100,
		Place: "level_019_american_pond", Grade: 4, WeightG: 10000, LengthM: 1.0, TS: 1700000000,
	}
	first := &StarResidentCatch{ID: 100, CaughtAt: 1700000000, WeightG: 10000, LengthM: 1.0, Bait: "bait_a"}
	if err := db.StarResidentInsert(ctx, sr, first); err != nil {
		t.Fatal(err)
	}
	if err := db.StarResidentInsert(ctx, sr, first); err == nil {
		t.Fatal("重复命名必须报错")
	}
	// 放生回池：growth=0.12 → delta=1200，当前体重 11200，history 保持 10000。
	if err := db.StarResidentNoteCatch(ctx, "star-1", "", StarResidentCatch{
		ID: 101, CaughtAt: 1700000100, WeightG: 10000, LengthM: 1.0, Bait: "bait_b",
	}, 0.12); err != nil {
		t.Fatal(err)
	}
	got, _ := db.StarResidentGet(ctx, "star-1")
	if got.WeightG != 11200 || got.State != StarResidentInPool || got.Catches != 2 {
		t.Fatalf("放生后状态错: %+v", got)
	}
	h, _ := db.StarResidentHistoryList(ctx, "star-1")
	if len(h) != 2 || h[0].WeightG != 10000 {
		t.Fatalf("历史快照被改写: %+v", h)
	}
	// 入护：写最后一条 history + state=0，出榜。
	if err := db.StarResidentNoteKeep(ctx, "star-1", StarResidentCatch{
		ID: 102, CaughtAt: 1700000200, WeightG: 11200, LengthM: 1.04, Bait: "bait_c",
	}); err != nil {
		t.Fatal(err)
	}
	// 重放入护：空操作。
	if err := db.StarResidentNoteKeep(ctx, "star-1", StarResidentCatch{
		ID: 102, CaughtAt: 1700000200, WeightG: 11200, LengthM: 1.04, Bait: "bait_c",
	}); err != nil {
		t.Fatal(err)
	}
	got, _ = db.StarResidentGet(ctx, "star-1")
	if got.State != StarResidentRemoved {
		t.Fatalf("入护后 state=%d want 0", got.State)
	}
	list, _ := db.StarResidentList(ctx, "level_019_american_pond")
	if len(list) != 0 {
		t.Fatalf("入护后应出榜: %d", len(list))
	}
	h, _ = db.StarResidentHistoryList(ctx, "star-1")
	if len(h) != 3 {
		t.Fatalf("重放不应重复写 history: %d", len(h))
	}
	// 已移除的鱼不能再放生回池。
	if err := db.StarResidentNoteCatch(ctx, "star-1", "", StarResidentCatch{
		ID: 103, CaughtAt: 1700000300, WeightG: 11200, LengthM: 1.04,
	}, 0.12); err == nil {
		t.Fatal("已移除的鱼放生必须报错")
	}
}

// TestStarResidentLegacyPlacePrefix 锁定 place 归一：lvl/loc 旧前缀仍按同水域命中。
func TestStarResidentLegacyPlacePrefix(t *testing.T) {
	db, err := Open(filepath.Join(t.TempDir(), "r.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := db.Migrate(); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	for _, p := range []string{"lvl9_20", "lvl2_03", "loc16_25", "level_019_american_pond"} {
		if err := db.StarResidentInsert(ctx, &StarResident{
			FishID: "fish_" + p, Species: "perch", Name: "t", Place: p, WeightG: 100,
		}, nil); err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range []struct {
		place string
		want  int
	}{
		{"level_009_ahtuba", 1}, {"level_002_kirzah_river", 1},
		{"level_016_yama", 1}, {"level_019_american_pond", 1},
	} {
		rows, err := db.StarResidentList(ctx, tc.place)
		if err != nil || len(rows) != tc.want {
			t.Errorf("%s: 得到 %d 条，期望 %d (err=%v)", tc.place, len(rows), tc.want, err)
		}
	}
}
