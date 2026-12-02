package gameserver

import (
	"context"
	"testing"

	"rf4server/internal/store"
)

func TestProfile307SuppressesEmailBindingPrompt(t *testing.T) {
	db := connectTestDB(t)
	srv := NewServerForGearTest(t, db)
	ctx := context.Background()
	const uid = int64(1000001)
	if _, err := db.EnsureProfile(ctx, uid); err != nil {
		t.Fatal(err)
	}
	p, err := srv.BuildProfile307(ctx, uid)
	if err != nil {
		t.Fatal(err)
	}
	if flags := u32Of(p.Fields[15].Num); flags&0x100 == 0 {
		t.Fatalf("307.f15 未跳过邮箱绑定提示: 0x%x", flags)
	}
}

// 307.f19 必须是比赛报名预算而非 profile.bank。官服实包初始 5000（50 银币），
// 本地提高到 300 银币；银行余额不应影响该字段，否则测试服 bank=0 会让
// 创建/编辑比赛面板显示"支出限额 0"，无法用银币/金币报名。
func TestProfile307F19IsCompetitionBudgetNotBank(t *testing.T) {
	db := connectTestDB(t)
	srv := NewServerForGearTest(t, db)
	ctx := context.Background()
	const uid = int64(1000019)
	if _, err := db.EnsureProfile(ctx, uid); err != nil {
		t.Fatal(err)
	}
	// bank 保持 0，确认 f19 不受它影响。
	if err := db.UpdateBalance(ctx, uid, 1000, 0, 0); err != nil {
		t.Fatal(err)
	}
	p, err := srv.BuildProfile307(ctx, uid)
	if err != nil {
		t.Fatal(err)
	}
	want := uint64(store.CompetitionBudgetDefault)
	if p.Fields[19].Num == nil || *p.Fields[19].Num != want {
		t.Fatalf("307.f19 应为 %d(300银币预算), 实得 %v", want, p.Fields[19].Num)
	}

	// 扣一次 1 银币门票后，f19 应递减 100（与官服实包同口径）。
	if _, err := db.SQL.ExecContext(ctx, `UPDATE competition_budget SET remaining=29900 WHERE uid=?`, uid); err != nil {
		t.Fatal(err)
	}
	p2, err := srv.BuildProfile307(ctx, uid)
	if err != nil {
		t.Fatal(err)
	}
	if p2.Fields[19].Num == nil || *p2.Fields[19].Num != 29900 {
		t.Fatalf("扣 1 银币后 f19 应为 29900, 实得 %v", p2.Fields[19].Num)
	}
}
