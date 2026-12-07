package gameserver

import (
	"context"
	"testing"
	"time"

	"rf4server/internal/store"
)

// forceStarTunables 设置两个 tunable 并让缓存失效（手册 §9）。
func forceStarTunables(t *testing.T, s *Server, db *store.DB, chance, growth string) {
	t.Helper()
	ctx := context.Background()
	if err := db.TunableSet(ctx, "star_resident_recatch_chance", chance, "test"); err != nil {
		t.Fatal(err)
	}
	if err := db.TunableSet(ctx, "star_resident_growth_per_catch", growth, "test"); err != nil {
		t.Fatal(err)
	}
	s.tunAt = time.Time{}
}

// TestStarResidentSpawnsAgain 二次捕捞：chance=1 必命中，替换字段来自明星鱼，
// FishGUID 保持新 roll 的值（不复用明星鱼 GUID）。
func TestStarResidentSpawnsAgain(t *testing.T) {
	s, db := newRigTestServer(t)
	ctx := context.Background()
	forceStarTunables(t, s, db, "1", "0.12")
	if err := db.StarResidentInsert(ctx, &store.StarResident{
		FishID: "star-spawn-1", Species: "perch", Name: "Old Soldier",
		Place: "level_019_american_pond", Grade: 4, WeightG: 8000, LengthM: 0.9,
	}, nil); err != nil {
		t.Fatal(err)
	}
	base := &RolledFish{
		FishGUID: "new-roll-guid-0001", Species: "perch", Grade: 2,
		WeightG: 3000, LengthM: 0.6, BaitItem: "worm",
	}
	got := s.maybeStarResidentBite("level_019_american_pond", "worm", base)
	if got == nil || !got.StarRecatch {
		t.Fatalf("chance=1 应命中二次捕捞: %+v", got)
	}
	if got.FishGUID != base.FishGUID {
		t.Fatalf("FishGUID 必须保留新 roll: got=%s want=%s", got.FishGUID, base.FishGUID)
	}
	if got.NamedID != "star-spawn-1" || got.Name != "Old Soldier" {
		t.Fatalf("字段未来自明星鱼: %+v", got)
	}
	if got.WeightG != 8000 || got.Grade != superTrophyGrade {
		t.Fatalf("体型/档位错误: %+v", got)
	}
	if !got.LuckProtected {
		t.Fatal("二次捕捞应带蓝冠天命保护")
	}
	// 基准鱼未被改动（返回的是副本）。
	if base.StarRecatch || base.NamedID != "" {
		t.Fatal("基准鱼被就地修改")
	}
}

// TestStarResidentRemovedNotSpawned 入护移除后不再被抽中。
func TestStarResidentRemovedNotSpawned(t *testing.T) {
	s, db := newRigTestServer(t)
	ctx := context.Background()
	forceStarTunables(t, s, db, "1", "0.12")
	if err := db.StarResidentInsert(ctx, &store.StarResident{
		FishID: "star-removed-1", Species: "perch", Name: "Gone",
		Place: "level_019_american_pond", Grade: 4, WeightG: 5000,
	}, nil); err != nil {
		t.Fatal(err)
	}
	if err := db.StarResidentNoteKeep(ctx, "star-removed-1", store.StarResidentCatch{
		ID: 100, CaughtAt: 1700000000, WeightG: 5000,
	}); err != nil {
		t.Fatal(err)
	}
	base := &RolledFish{FishGUID: "new-roll-guid-0002", Species: "perch", Grade: 2, WeightG: 1000}
	got := s.maybeStarResidentBite("level_019_american_pond", "worm", base)
	if got.NamedID != "" || got.StarRecatch {
		t.Fatalf("移除后不应命中: %+v", got)
	}
}

// TestCanNameFishRejectsStarRecatch 二次捕捞鱼禁止改名：canNameFish 只按 GUID 判
// 会被已命名 GUID 挡住；StarRecatch 标志由调用方（fishingRelease）额外守卫。
func TestCanNameFishRejectsStarRecatch(t *testing.T) {
	_, db := newRigTestServer(t)
	ctx := context.Background()
	if err := db.StarResidentInsert(ctx, &store.StarResident{
		FishID: "star-name-1", Species: "perch", Name: "Existing", Grade: 4,
	}, nil); err != nil {
		t.Fatal(err)
	}
	if ok, _ := canNameFish(ctx, db, superTrophyGrade, "star-name-1"); ok {
		t.Fatal("已命名 GUID 不能再次命名")
	}
	if ok, _ := canNameFish(ctx, db, 3, "fresh-guid"); ok {
		t.Fatal("非蓝冠不能命名")
	}
	if ok, _ := canNameFish(ctx, db, superTrophyGrade, "fresh-guid"); !ok {
		t.Fatal("新蓝冠鱼应可命名")
	}
}
