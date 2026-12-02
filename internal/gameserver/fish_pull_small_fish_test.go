package gameserver

import (
	"math"
	"testing"
)

// TestSmallFishPullStaysPhysical 防回归：几十克小鱼的 f8 必须落在「体重×官方量级」内，
// 不得被任何下限/覆盖/上界逻辑推到大鱼力度（客户端行为 400 兜底行的上界是
// 刚体质量×30×g，服务端取 40×g 作宽松上界）。
func TestSmallFishPullStaysPhysical(t *testing.T) {
	srv := &Server{}
	species := []string{
		"crucian", "c.roach", "perch", "tiulka", "c_bleak", // 实测小鱼种
		"merlang", "menek", // 海图（未实测组兜底）
		"not_in_calib", // 完全兜底
	}
	for _, sp := range species {
		for _, g := range []int64{5, 10, 24, 30, 50, 90} {
			f := &RolledFish{Species: sp, WeightG: g}
			pull := srv.fishFightPullFor(f)
			wKg := math.Max(0.01, float64(g)/1000)
			if pull < fishPullFloorN-1e-9 {
				t.Fatalf("%s %dg f8=%.4fN 低于保护下限 %.2fN", sp, g, pull, fishPullFloorN)
			}
			if ceiling := wKg * fishPullCeilingNPerKg; pull > ceiling+1e-6 {
				t.Fatalf("%s %dg f8=%.4fN 超出物理上界 %.4fN", sp, g, pull, ceiling)
			}
			if g <= 30 && pull >= 1.5 {
				t.Fatalf("%s %dg f8=%.4fN 量级异常（应 <1.5N）", sp, g, pull)
			}
		}
	}
}

// TestSmallFishPullClampsAbsurdForce 覆盖 f.Force 被写入离谱值（多钩预算残留、
// 外部注入）时，小鱼的 f8 仍被物理上界压回体重量级。
func TestSmallFishPullClampsAbsurdForce(t *testing.T) {
	srv := &Server{}
	f := &RolledFish{Species: "c.roach", WeightG: 30, Force: 5000}
	got := srv.fishFightPullFor(f)
	want := 0.03 * fishPullCeilingNPerKg
	// 实现里上界后统一按 1e-4 取整，比较容差放到 1e-3。
	if math.Abs(got-want) > 1e-3 {
		t.Fatalf("异常 Force 应被压到物理上界 %.4fN，实得 %.4fN", want, got)
	}
}

// TestMultiHookPullBudgetNeverInflates 多钩总拉力预算只能压缩不能放大：
// 旧实现的 0.5N 下限会把 10g 小鱼（≈0.19N）反抬到 0.5N，并破坏预算承诺。
func TestMultiHookPullBudgetNeverInflates(t *testing.T) {
	srv := &Server{}
	fish := make([]*RolledFish, 0, 5)
	for i := 0; i < 5; i++ {
		fish = append(fish, &RolledFish{Species: "c.roach", WeightG: 10})
	}
	before := make([]float64, len(fish))
	totalBefore := 0.0
	for i, f := range fish {
		before[i] = srv.fishFightPullFor(f)
		totalBefore += before[i]
	}
	// 最弱环压到 0.08kg + 保守 κ，使预算 < 压缩前总拉力，确保真正进入压缩分支：
	// 预算不够小时 applyMultiHookPullBudget 会在 multi_hook.go 早退，math.Min
	// 一行都不会执行（PR #645 复审 P2-2）。
	srv.applyMultiHookPullBudget(fish, 0.08, 0.8)
	budget := 0.8 * 0.08 * newtonPerKgf
	if totalBefore <= budget {
		t.Fatalf("前置条件失效：压缩前总拉力 %.4fN 未超过预算 %.4fN，测试没有进入压缩分支", totalBefore, budget)
	}
	total := 0.0
	shrunk := 0
	for i, f := range fish {
		if f.Force > before[i]+1e-9 {
			t.Fatalf("第 %d 尾被抬高：压缩前 %.4fN，压缩后 %.4fN", i, before[i], f.Force)
		}
		if f.Force < before[i]-1e-9 {
			shrunk++
		}
		total += f.Force
	}
	if shrunk != len(fish) {
		t.Fatalf("只压缩了 %d/%d 尾，防抬分支未全部生效", shrunk, len(fish))
	}
	if total > budget+1e-3 {
		t.Fatalf("压缩后总拉力 %.4fN 超出预算 %.4fN", total, budget)
	}
}

// TestLegacyModelClampsAbsurdForce legacy 分支同样要过物理上界：fight_legacy_model=1
// 时 Force 残留 / fight_power_scale 误配产生的异常 f8 不能无上界下发（PR #645 复审 P2-1）。
func TestLegacyModelClampsAbsurdForce(t *testing.T) {
	srv := &Server{}
	setMultiHookTunableForTest(t, srv, "fight_legacy_model", 1)
	f := &RolledFish{Species: "c.roach", WeightG: 30, Force: 5000}
	got := srv.fishFightPullFor(f)
	want := 0.03 * fishPullCeilingNPerKg
	if math.Abs(got-want) > 1e-3 {
		t.Fatalf("legacy 分支异常 Force 应被压到物理上界 %.4fN，实得 %.4fN", want, got)
	}
}

// TestLegacyModelSmallFishFloor legacy 分支的下限口径必须与官方分支一致（0.05N），
// 不能再把 10g 小鱼抬到 0.5N。
func TestLegacyModelSmallFishFloor(t *testing.T) {
	srv := &Server{}
	setMultiHookTunableForTest(t, srv, "fight_legacy_model", 1)
	got := srv.fishFightPullFor(&RolledFish{Species: "c.roach", WeightG: 10})
	if got >= 0.5 {
		t.Fatalf("legacy 分支 10g 鱼 f8=%.4fN 不应被 0.5N 下限抬回", got)
	}
	if got < fishPullFloorN-1e-9 {
		t.Fatalf("legacy 分支 10g 鱼 f8=%.4fN 低于保护下限", got)
	}
}
