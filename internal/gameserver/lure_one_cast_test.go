package gameserver

import (
	"math"
	"testing"
	"time"
)

// 路亚"一杆一口"口径（lure_cast_hit_percent）的单元测试。
// 口径来源见 docs/analysis-inwater-evidence-packet-verification-2026-11-13.md:57：
// 官方同一杆是抛投后静置下沉六秒不派鱼，等 0x400 收线位出现后 14/14 才到。

func lureCastTestServer(tunables map[string]float64) *Server {
	if tunables == nil {
		tunables = map[string]float64{}
	}
	return &Server{tunCache: tunables, tunAt: time.Now()}
}

const (
	rigTypeLureTest     = int64(5)  // 淡水路亚纺车
	rigTypeFloatTest    = int64(1)  // 手竿浮钓
	rigTypeMarineTest   = int64(51) // 海钓铁板
	rigTypeMethodTest   = int64(12) // 底钓
	lureWorkingBitTest  = uint32(0x400)
	lureMotionNotMoving = uint32(0x0)
)

func TestLureCastRateDefaultsOff(t *testing.T) {
	srv := lureCastTestServer(nil)
	for _, rigType := range []int64{rigTypeLureTest, rigTypeFloatTest, rigTypeMarineTest, rigTypeMethodTest} {
		if got := srv.lureCastRate(rigType); got != 0 {
			t.Fatalf("未配置时 rig_type=%d 出鱼率应为 0（关闭），得到 %v", rigType, got)
		}
		if srv.lureOneCastMode(rigType) {
			t.Fatalf("未配置时 rig_type=%d 不应打开一杆一口", rigType)
		}
	}
}

func TestLureCastRateReadsPercent(t *testing.T) {
	srv := lureCastTestServer(map[string]float64{tunableLureCastHitPercent: 70})
	if got := srv.lureCastRate(rigTypeLureTest); math.Abs(got-0.7) > 1e-9 {
		t.Fatalf("70%% 应折算成 0.7，得到 %v", got)
	}
	if !srv.lureOneCastMode(rigTypeLureTest) {
		t.Fatal("配置 70 后淡水路亚应打开一杆一口")
	}
	// 100 与超过 100 都按满值处理；负数、NaN 按关闭处理。
	if got := srv.lureCastRate(rigTypeLureTest); got <= 0 || got > 1 {
		t.Fatalf("折算后必须落在 (0,1]，得到 %v", got)
	}
	for _, bad := range []float64{-1, math.NaN(), math.Inf(1), math.Inf(-1)} {
		srv := lureCastTestServer(map[string]float64{tunableLureCastHitPercent: bad})
		if got := srv.lureCastRate(rigTypeLureTest); got != 0 {
			t.Fatalf("非法值 %v 应关闭一杆一口，得到 %v", bad, got)
		}
	}
	srv = lureCastTestServer(map[string]float64{tunableLureCastHitPercent: 250})
	if got := srv.lureCastRate(rigTypeLureTest); math.Abs(got-1) > 1e-9 {
		t.Fatalf("超过 100 应截到 1.0，得到 %v", got)
	}
}

// 手竿、底钓、海钓都不吃这个旋钮：它们的开口率有自己的模型，套"一杆一口"
// 会把整条手竿和铁板流的手感一起改掉。
func TestLureCastRateScopeExcludesOtherRigs(t *testing.T) {
	srv := lureCastTestServer(map[string]float64{tunableLureCastHitPercent: 70})
	for _, rigType := range []int64{0, 1, 2, 3, 4, 12, 21, 26, 30, 31, 50, 51, 52, 53, 54, 60} {
		if got := srv.lureCastRate(rigType); got != 0 {
			t.Fatalf("rig_type=%d 不属于淡水索饵族，出鱼率必须为 0，得到 %v", rigType, got)
		}
	}
	// 带毛汲钩（35）属汲钩族，与 SimpleJig 等同族同口径，整杆出鱼率一并生效。
	for _, rigType := range []int64{5, 6, 7, 8, 9, 10, 11, 19, 20, 22, 35} {
		if got := srv.lureCastRate(rigType); math.Abs(got-0.7) > 1e-9 {
			t.Fatalf("rig_type=%d 属于淡水索饵族，出鱼率应为 0.7，得到 %v", rigType, got)
		}
	}
}

func TestRollLureCastLockedHonorsRate(t *testing.T) {
	closed := lureCastTestServer(nil)
	st := &FishState{RigType: rigTypeLureTest}
	for i := 0; i < 200; i++ {
		if !closed.rollLureCastLocked(st) {
			t.Fatal("关闭时每一杆都必须放行，保持旧口径")
		}
	}
	all := lureCastTestServer(map[string]float64{tunableLureCastHitPercent: 100})
	for i := 0; i < 50; i++ {
		if !all.rollLureCastLocked(st) {
			t.Fatal("100% 不应出现掷空")
		}
	}
}

// 0x400 是客户端"钓组正在移动"位：只有它出现才算玩家真的在操竿。
// 抛投入水瞬间的 0x20(splash)/0x420 与触底 0x8 不算：线上实测这两族水层
// 停在 40cm，是饵落水的回摆动画，玩家没碰摇杆。
func TestLureWorkingOnlyWhenMoving(t *testing.T) {
	cases := []struct {
		mask uint32
		want bool
	}{
		{lureMotionNotMoving, false},
		{0x200, false},                     // 水层静止（浮标位）
		{0x800, false},                     // 底层静止
		{0x80000, false},                   // 下沉
		{0x20, false},                      // splash：抛投入水
		{0x420, false},                     // splash + 收线位：入水回摆，不是操竿
		{0x8, false},                       // 触底
		{0x408, true},                      // 触底 + 收线位：贴底跳底，是真实操竿
		{lureWorkingBitTest, true},         // 收线
		{0x140400, true},                   // 官方抓包的收线组合位
		{0x400 | 0x40, true},               // 收线 + 顺流
		{lureWorkingBitTest | 0x200, true}, // 收线叠静止位仍算在动
	}
	for _, c := range cases {
		st := &FishState{RigType: rigTypeLureTest, LureMotionMask: c.mask, LureTickAt: time.Now()}
		if got := lureWorking(st); got != c.want {
			t.Errorf("mask=0x%X: lureWorking=%t，期望 %t", c.mask, got, c.want)
		}
		if got := lureWorkingMask(c.mask); got != c.want {
			t.Errorf("mask=0x%X: lureWorkingMask=%t，期望 %t", c.mask, got, c.want)
		}
	}
}
