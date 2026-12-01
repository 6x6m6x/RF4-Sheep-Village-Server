package gameserver

import (
	"context"
	"testing"

	"rf4server/internal/store"
)

// TestTripLimitShownInProfile 限购锁死后，档案 f23 仍须下发条目，
// 客户端购买界面才能显示「已购买 3 次」。remaining=0 不应让条目消失。
func TestTripLimitShownInProfile(t *testing.T) {
	srv, _ := newEconomyTxTestServer(t)
	ctx := context.Background()
	uid := int64(3905)
	place := "level_018_moskitnoe"
	if _, err := srv.DB.EnsureProfile(ctx, uid); err != nil {
		t.Fatal(err)
	}
	// 模拟禁购脚本执行后的状态：时长清零、购买次数锁为 3。
	if err := srv.DB.UpsertTripState(ctx, store.TripState{
		UID: uid, Place: place, RemainingSec: 0, LastConsumeTS: 0, Purchases: 3,
	}); err != nil {
		t.Fatal(err)
	}
	vouchers := profileVouchers(t, srv, uid)
	if len(vouchers) != 1 {
		t.Fatalf("限购锁死后 f23 应仍下发 1 条（界面显示已买3次），实际 %d 条", len(vouchers))
	}
	v := vouchers[0]
	if u64Of(v.Fields[1].Num) != 3 {
		t.Fatalf("f23.f1 购买次数应为 3，实际 %v", v.Fields[1].Num)
	}
	if u64Of(v.Fields[2].Num) != 0 {
		t.Fatalf("remaining=0 时 f23.f2 时长应为 0，实际 %v", v.Fields[2].Num)
	}
}
