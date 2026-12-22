package gameserver

import (
	"context"
	"testing"
	"time"
)

// 锁定 tunable 缓存，避免 ensureTunablesLocked 从 DB 刷新覆盖测试值。
func pinXPRatio(srv *Server, ratio float64) {
	srv.tunCache = map[string]float64{"release_xp_ratio": ratio}
	srv.tunAt = time.Now()
}

// 977：结算弹窗「放生」按钮旁的 +xx XP 来自 813.f7(iageilabecd)，不是银币分。
// 旧实现把 f7 填成 silverCents，实测 193358 经验只显示 +90（银币分）。
func TestReleaseXPPreviewCardF7(t *testing.T) {
	srv, _ := newDetachTestServer(t)
	pinXPRatio(srv, 1)
	ctx := context.Background()
	f := &RolledFish{FishGUID: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", Species: "wa_bream", Grade: 4, WeightG: 901, LengthM: 0.42, XP: 193358}
	r := &settleXpResult{totalXP: 193358, baseXP: 193358, skillID: 3, skillGain: 0.2}
	obj := srv.buildSettle813(ctx, 1000001, f, r)
	if got := u64Of(obj.Field(7).Num); got != 193358 {
		t.Fatalf("813.f7 应=193358(release_xp_ratio=1)，实得 %d", got)
	}
	// f14（鱼卡 XP）是 U16，超 65535 钳制防回绕。
	keep25 := obj.Field(9).Val
	if keep25 == nil {
		t.Fatal("813.f9 keep25 缺失")
	}
	if got := u32Of(keep25.Fields[14].Num); got != 0xffff {
		t.Fatalf("f14 超 U16 应钳到 65535，实得 %d", got)
	}
	// U16 范围内 f7 == f14，两条路径口径一致。
	f2 := &RolledFish{FishGUID: "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb", Species: "c.roach", Grade: 3, WeightG: 1404, XP: 12630}
	r2 := &settleXpResult{totalXP: 12630, baseXP: 12630, skillID: 3}
	obj2 := srv.buildSettle813(ctx, 1000001, f2, r2)
	f7 := u64Of(obj2.Field(7).Num)
	f14 := u32Of(obj2.Field(9).Val.Fields[14].Num)
	if f7 != 12630 || f14 != 12630 {
		t.Fatalf("ratio=1 且未超 U16 时 f7/f14 应=12630，实得 f7=%d f14=%d", f7, f14)
	}
}

// ratio=0.5 的比例语义。
func TestReleaseXPPreviewRatioHalf(t *testing.T) {
	srv, _ := newDetachTestServer(t)
	pinXPRatio(srv, 0.5)
	if got := releaseXPForCard(srv, 193358); got != 96679 {
		t.Fatalf("release_xp_ratio=0.5 时预览应=96679，实得 %d", got)
	}
}

// 901g 鲷鱼银币分=90，绝不能出现在 f7。
func TestReleaseXPPreviewNeverSilverCents(t *testing.T) {
	srv, _ := newDetachTestServer(t)
	pinXPRatio(srv, 1)
	f := &RolledFish{FishGUID: "cccccccccccccccccccccccccccccccc", Species: "wa_bream", Grade: 4, WeightG: 901, XP: 193358}
	r := &settleXpResult{totalXP: 193358, baseXP: 193358, skillID: 3}
	obj := srv.buildSettle813(context.Background(), 1000001, f, r)
	if got := u64Of(obj.Field(7).Num); got == 90 {
		t.Fatal("f7 又填回了银币分 90，这是原 bug")
	}
}
