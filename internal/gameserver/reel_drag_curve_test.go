package gameserver

import (
	"math"
	"testing"

	"rf4server/internal/store"
)

// 4.0.25034 的四个普通档实测点见 docs/analysis-client-fight-equipment-evidence-2026-12-05.md §2。
// 将记录里的满档值 300 按同一比例折回 30 kg。
func TestReelDragCurve(t *testing.T) {
	for _, quality := range []float64{0, 50, 100} {
		p := &store.ReelPerformance{BaseDragKg: 30, LockedDragKg: 83, BearingQuality: quality, BearingFactor: reelBearingFactor(quality, 1)}
		for _, tc := range []struct {
			setting int64
			kg      float64
		}{
			{-1, 0}, {0, .291458}, {14, 11.222721}, {27, 28.466858}, {28, 30}, {29, 83},
		} {
			if got := reelDragAtSetting(p, tc.setting); math.Abs(got-tc.kg) > 1e-6 {
				t.Errorf("轴承品质 %v，界面 %d 档 = %.7f kg，期望 %.7f", quality, tc.setting+1, got, tc.kg)
			}
		}
		for _, base := range []float64{0, .05, .1, 1.2, 31.7, 55} {
			p.BaseDragKg = base
			last := 0.0
			for setting := int64(0); setting < maxReelDragStop; setting++ {
				got := reelDragAtSetting(p, setting)
				if got < last || got > base+1e-9 {
					t.Fatalf("基础制动力 %v，界面 %d 档 = %v，上档 %v", base, setting+1, got, last)
				}
				last = got
			}
			if math.Abs(last-base) > 1e-9 {
				t.Errorf("新轴承满档 = %v，期望 %v", last, base)
			}
		}
	}
}

func TestReelDragCurveInstalledFriction(t *testing.T) {
	srv, db := newRigTestServer(t)
	ctx := t.Context()
	for _, id := range []string{"elcon_5999", "spin_5820"} {
		reel, err := srv.CreateItem(ctx, reviewWearUID, id, "backpack", 1)
		if err != nil {
			t.Fatal(err)
		}
		p := reelPerfForTest(t, srv, db, ctx, reel.GUID)
		t.Logf("%s 摩擦片 %.4f kg，15/29/30 档 %.4f/%.4f/%.4f kg", id, p.BaseDragKg, reelDragAtSetting(p, 14), reelDragAtSetting(p, 28), reelDragAtSetting(p, 29))
		if p.BaseDragKg <= 0 || math.Abs(reelDragAtSetting(p, 28)-p.BaseDragKg) > 1e-8 || reelDragAtSetting(p, 29) != p.LockedDragKg {
			t.Errorf("%s 普通档或锁轮承力与实装件不符", id)
		}
	}
}
