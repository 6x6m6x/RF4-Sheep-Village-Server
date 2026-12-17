package gameserver

import (
	"testing"

	"rf4server/internal/logging"
)

func TestQualificationKnownRodPowerOverridesTestLimit(t *testing.T) {
	if qUltralight()(qualificationEvent{RodPower: "L", RodTestMax: 5}) {
		t.Fatal("已明确为轻型的竿不可因测试上限而同时计为超轻")
	}
}

func TestQualificationRodPowerFromItemDef(t *testing.T) {
	for _, tc := range []struct {
		rod          string
		rig          int64
		want, reject int64
	}{
		{"tele_10173_T400", 1, 4502, 3302},       // 超轻手竿，测试上限 6 克
		{"spin_10121_SM70L_ny26", 5, 3302, 3501}, // 轻型竿带活动后缀
		{"cast_10167_CF70L_1", 5, 3302, 3501},    // 轻型枪柄竿带配色后缀
		{"spin_10066_SPM78UL", 5, 3302, 3501},    // 名称以 UL 结尾，定义为轻
		{"cast_10057_CSSL78L", 5, 0, 3302},       // 名称以 L 结尾，定义为中
		{"spin_10224_SPM70UL", 5, 3501, 3302},    // 未登记硬度，仍兼容后缀
	} {
		t.Run(tc.rod, func(t *testing.T) {
			s, db := newRigTestServer(t)
			if err := db.Migrate(); err != nil {
				t.Fatal(err)
			}
			sess := newProbeSess(s)
			c := t.Context()
			rod, err := s.CreateItem(c, sess.Userid, tc.rod, "backpack", 1)
			if err != nil {
				t.Fatal(err)
			}
			fish := &RolledFish{GearGUID: rod.GUID, FishGUID: newFishGUID(), WeightG: 10000, Grade: 3, Species: "n.pike"}
			if tc.rig == 1 {
				line, err := s.CreateItem(c, sess.Userid, "mono_15256", "backpack", 1)
				if err != nil {
					t.Fatal(err)
				}
				runRodSet(t, s, sess, rod.GUID, line.GUID, 0)
				fish.WeightG = 500
				fish.Species = "dace"
			}
			ev := s.qualificationEventForCatch(c, fish, tc.rig)
			ctx := &Ctx{Sess: sess, Log: logging.Discard()}
			changed := s.evaluateQualifications(ctx, ev)
			if tc.want != 0 && len(changed[tc.want].Counted) != 1 {
				t.Errorf("竿型 %d，硬度 %q，测试上限 %g 克，应推进 %d", ev.RodType, ev.RodPower, ev.RodTestMax, tc.want)
			}
			if _, ok := changed[tc.reject]; ok {
				t.Errorf("硬度 %q 不应推进 %d", ev.RodPower, tc.reject)
			}
			if _, ok := s.evaluateQualifications(ctx, ev)[tc.want]; ok {
				t.Errorf("同尾鱼重放重复推进 %d", tc.want)
			}
			if tc.rig == 1 {
				fish.FishGUID, fish.Species, fish.WeightG = newFishGUID(), "riv_brown_trout", 4500
				next := s.evaluateQualifications(ctx, s.qualificationEventForCatch(c, fish, tc.rig))
				if next[3603].CompletedTS == 0 {
					t.Error("超轻手竿钓获奖杯褐鳟应完成 3603")
				}
			}
		})
	}
}
