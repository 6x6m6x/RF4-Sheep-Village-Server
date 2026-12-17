package gameserver

import (
	"maps"
	"testing"

	"rf4server/internal/logging"
)

// #827：独立校验每次领取的物品，避免把普通新手装备当作备用渔具。
func TestTackleAidGrantsSpareSets(t *testing.T) {
	srv, db := newEconomyTxTestServer(t)
	const uid = int64(2201)
	if _, err := db.EnsureProfile(t.Context(), uid); err != nil {
		t.Fatal(err)
	}
	sess := newProbeSess(srv)
	sess.Userid = uid

	seen := make(map[string]bool)
	slots := make(map[int64]bool)
	for _, tc := range []struct {
		sub  int
		want map[string]int64
	}{
		{14, map[string]int64{"surv_rod": 1, "surv_f_line": 1, "surv_bob": 1, "surv_hook": 1, "surv_sinkers": 50}},
		{15, map[string]int64{"old_spinrod": 1, "old_spinreel": 1, "surv_f_line": 1, "old_spinnerlure": 1}},
		// 同一天重复领取任一套都不应再发物品。
		{14, nil},
		{15, nil},
	} {
		body, ok := hTackleAid(&Ctx{Sess: sess, Main: 3, Sub: tc.sub, Log: logging.Discard()})
		if !ok || len(body) == 0 {
			t.Fatalf("3/%d 未处理", tc.sub)
		}
		items, err := db.ListItemsByContainer(t.Context(), uid, "backpack")
		if err != nil {
			t.Fatal(err)
		}
		got := make(map[string]int64)
		for _, it := range items {
			if seen[it.GUID] {
				continue
			}
			seen[it.GUID] = true
			if slots[it.Slot] {
				t.Errorf("背包槽位 %d 重复", it.Slot)
			}
			slots[it.Slot] = true
			got[it.ItemID] += it.Qty
			if it.ItemID == "surv_f_line" && lineLengthOfTestItem(t, srv, it.GUID) != 100 {
				t.Error("旧的钓鱼线应为 100 米")
			}
			if it.ItemID == "old_spinnerlure" && len(lureTestHooks(t, srv, it.GUID)) != 1 {
				t.Error("旧旋转亮片应自带一枚三钩")
			}
		}
		if !maps.Equal(got, tc.want) {
			t.Errorf("3/%d 新增物品=%v，期望 %v", tc.sub, got, tc.want)
		}
	}
}
