package gameserver

import (
	"testing"
	"time"

	"rf4server/internal/store"
)

// 端到端：喝配置 TrophyBonus 的消耗品后，buff 立即写入，判鱼按概率提奖杯档。
// 这是用户反馈"加奖杯概率不立即生效且生效错误"的回归测试。
func TestConsumableTrophyBoostImmediateAndCorrect(t *testing.T) {
	s := newDrinkUseTestServer(t)
	// attachDB 会从空库 Load 覆盖缓存，必须在 server 构造后设置配置。
	SetConsumableEffectSettings(store.ConsumableEffectSettings{XPStackable: true, CustomStackable: true})
	SetConsumableEffects([]store.ConsumableEffectConfig{
		{ItemID: "tungus_vodka", Category: "wine", XPPeak: .1, DurationSec: 600,
			TrophyBonus: 1, Enabled: true},
	})
	defer SetConsumableEffects(nil)

	row := drinkUseTestItem(t, s, "tungus_vodka", 2, 0)
	if body, handled := hItemUse(drinkUseTestCtx(t, s, 1, row.GUID, 0)); !handled || len(body) == 0 {
		t.Fatalf("喝消耗品未成功 body=%x", body)
	}
	// 立即生效：喝完这一刻就能读到 buff。
	if bonus := s.activeConsumableBonus(1000001, "trophy"); bonus < 1 {
		t.Fatalf("喝后 trophy buff 应立即为 1，实际 %v", bonus)
	}

	// 生效正确：未达奖杯线的鱼提到 grade 3，体重抬到奖杯线并按鱼种重算长度。
	f := &RolledFish{Species: "perch", Grade: 1, WeightG: 500, LengthM: 0.2}
	s.applyConsumableGradeBoost(t.Context(), 1000001, f, fishRollContext{})
	if f.Grade != 3 {
		t.Fatalf("100%% 奖杯概率应提到 grade 3，实际 %d", f.Grade)
	}
	if f.WeightG < 1600 {
		t.Fatalf("提档后体重应抬到奖杯线 1600，实际 %d", f.WeightG)
	}
	if f.LengthM <= 0.2 {
		t.Fatalf("提档后长度应随体重重算，实际 %v", f.LengthM)
	}
}

// buff 过期后不再提档（时长边界正确）。
func TestConsumableTrophyBoostExpires(t *testing.T) {
	path := t.TempDir() + "/expire.db"
	s := newDrinkUseTestServer(t, path)
	// 写一个已过期的 trophy buff
	if err := s.DB.ConsumableEffectBuffSet(t.Context(), 1000001, "trophy", 1,
		time.Now().Add(-time.Second).Unix()); err != nil {
		t.Fatal(err)
	}
	if bonus := s.activeConsumableBonus(1000001, "trophy"); bonus != 0 {
		t.Fatalf("过期 buff 不应生效，实际 %v", bonus)
	}
	f := &RolledFish{Species: "perch", Grade: 1, WeightG: 500, LengthM: 0.2}
	s.applyConsumableGradeBoost(t.Context(), 1000001, f, fishRollContext{})
	if f.Grade != 1 {
		t.Fatalf("无 buff 时不应提档，实际 %d", f.Grade)
	}
}

// 清理过期行的 DELETE 失败时，buff 读取仍应正确（不因锁冲突把 buff 读成 0）。
func TestConsumableBuffReadIgnoresCleanupFailure(t *testing.T) {
	s := newDrinkUseTestServer(t)
	if err := s.DB.ConsumableEffectBuffSet(t.Context(), 1000001, "trophy", .5,
		time.Now().Add(time.Hour).Unix()); err != nil {
		t.Fatal(err)
	}
	// 让 DELETE consumable_effect_buff 失败（模拟判鱼时连接被占用）。
	_, err := s.DB.SQL.Exec(`CREATE TRIGGER fail_buff_cleanup BEFORE DELETE ON consumable_effect_buff
		BEGIN SELECT RAISE(ABORT,'cleanup blocked'); END`)
	if err != nil {
		t.Fatal(err)
	}
	if bonus := s.activeConsumableBonus(1000001, "trophy"); bonus < .5 {
		t.Fatalf("清理失败不应把有效 buff 读成 0，实际 %v", bonus)
	}
}
