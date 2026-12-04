package baitfirst

import (
	"math"
	"testing"
)

func TestNormalizeWeights(t *testing.T) {
	c := []Candidate{
		{FishKey: "a", Weight: 39, Chance: 1, Tier: TierGood},
		{FishKey: "b", Weight: 39, Chance: 0.1, Tier: TierBad},
		{FishKey: "c", Weight: 0, Chance: 1, Tier: TierGood},
	}
	s := NormalizeWeights(c)
	if math.Abs(s[0]-39) > 1e-9 || math.Abs(s[1]-3.9) > 1e-9 {
		t.Fatalf("shares=%v want 39 and 3.9", s)
	}
	if math.Abs(sumShares(s)-42.9) > 1e-9 {
		t.Fatalf("dynamic denominator=%v want 42.9", sumShares(s))
	}
	if math.Abs(s[0]/s[1]-10) > 1e-9 {
		t.Fatalf("chance not folded in: %v / %v", s[0], s[1])
	}
	if s[2] != 0 {
		t.Fatalf("zero weight candidate got share %v", s[2])
	}
}

func TestNormalizeWeightsAllZero(t *testing.T) {
	c := []Candidate{{FishKey: "a", Weight: 1, Chance: 0}, {FishKey: "b", Weight: -1}}
	s := NormalizeWeights(c)
	if s[0] != 0 || s[1] != 0 || sumShares(s) != 0 {
		t.Fatalf("zero-chance candidates must stay empty: shares=%v", s)
	}
	if p := SequentialPick(c, s, 0, 0, func() float64 { return 0 }); p.Good {
		t.Fatalf("zero-chance candidate was picked: %+v", p)
	}
}

func TestSequentialPickDynamicDenominatorUnbounded(t *testing.T) {
	c := []Candidate{
		{FishKey: "good", Weight: 100000, Chance: 1, Tier: TierGood},
		{FishKey: "bad", Weight: 900000, Chance: 1, Tier: TierBad},
	}
	shares := NormalizeWeights(c)
	if math.Abs(shares[0]/sumShares(shares)-0.1) > 1e-9 {
		t.Fatalf("share=%v want 0.1", shares[0]/sumShares(shares))
	}
	p := SequentialPick(c, shares, sumShares(shares), 0, func() float64 { return 0.05 })
	if !p.Good || p.FishKey != "good" {
		t.Fatalf("dynamic denominator pick failed: %+v", p)
	}
}

// 抽鱼循环已删除：整表只掷一轮，好档优先且命中即停。
func TestSequentialPickSinglePassPriority(t *testing.T) {
	c := []Candidate{
		{FishKey: "bad", Weight: 100, Chance: 1, Tier: TierBad},
		{FishKey: "good", Weight: 10, Chance: 1, Tier: TierGood},
	}
	shares := NormalizeWeights(c)
	calls := 0
	p := SequentialPick(c, shares, sumShares(shares), 0, func() float64 { calls++; return 0.99 })
	if p.Good || calls != 2 {
		t.Fatalf("单轮应只掷好/差两档：p=%+v calls=%d want=2", p, calls)
	}
	calls = 0
	p = SequentialPick(c, shares, sumShares(shares), 0, func() float64 { calls++; return 0 })
	if !p.Good || p.FishKey != "good" || calls != 1 {
		t.Fatalf("好档应优先命中且立即停：p=%+v calls=%d", p, calls)
	}
}

// 三档检查点：只抽指定档位的鱼，且分母仍是全表份额。
func TestPickFromTier(t *testing.T) {
	c := []Candidate{
		{FishKey: "good", Weight: 10, Chance: 1, Tier: TierGood},
		{FishKey: "mid", Weight: 20, Chance: 1, Tier: TierMid},
		{FishKey: "bad", Weight: 30, Chance: 1, Tier: TierBad},
	}
	shares := NormalizeWeights(c)
	sum := sumShares(shares)
	if p := PickFromTier(c, shares, sum, TierMid, 0, func() float64 { return 0 }); !p.Good || p.FishKey != "mid" {
		t.Fatalf("中档检查点应抽中 mid：%+v", p)
	}
	if p := PickFromTier(c, shares, sum, TierBad, 0, func() float64 { return 0.99 }); p.Good {
		t.Fatalf("差档轮空应为 Good=false：%+v", p)
	}
	two := []Candidate{
		{FishKey: "good", Weight: 25, Chance: 1, Tier: TierGood},
		{FishKey: "bad", Weight: 75, Chance: 1, Tier: TierBad},
	}
	ts := NormalizeWeights(two)
	twoSum := sumShares(ts)
	if PickFromTier(two, ts, twoSum, TierGood, 0, func() float64 { return 0.26 }).Good {
		t.Fatal("好档单档抽鱼不应使用档内分母")
	}
	if !PickFromTier(two, ts, twoSum, TierGood, 0, func() float64 { return 0.24 }).Good {
		t.Fatal("好档单档抽鱼应按全表分母命中")
	}
}

func TestSequentialPickEmptyRound(t *testing.T) {
	c := []Candidate{
		{FishKey: "good", Weight: 10, Chance: 1, Tier: TierGood},
		{FishKey: "mid", Weight: 20, Chance: 1, Tier: TierMid},
	}
	shares := NormalizeWeights(c)
	p := SequentialPick(c, shares, sumShares(shares), 0, func() float64 { return 0.99 })
	if p.Good {
		t.Fatalf("expected empty round, got %+v", p)
	}
}

// 分母必须是点位全部鱼的权重和：吃这款饵的候选只占一小份时，
// 即便掷骰值落在候选份额之内，只要超出「候选/全鱼」比例就该轮空。
func TestSequentialPickDenomIncludesAllPresentFish(t *testing.T) {
	c := []Candidate{{FishKey: "eater", Weight: 10, Chance: 1, Tier: TierGood}}
	shares := NormalizeWeights(c)
	// 候选份额和=10，但本点位还有 90 权重的鱼不吃这款饵 → 分母=100。
	if p := SequentialPick(c, shares, 100, 0, func() float64 { return 0.05 }); !p.Good {
		t.Fatalf("rng=0.05 应命中 10/100：%+v", p)
	}
	if p := SequentialPick(c, shares, 100, 0, func() float64 { return 0.15 }); p.Good {
		t.Fatalf("rng=0.15 已超 10/100 应轮空：%+v", p)
	}
	// 不传 presentSum（<=0）时回退到候选份额和，保持纯逻辑旧语义。
	if p := SequentialPick(c, shares, 0, 0, func() float64 { return 0.15 }); !p.Good {
		t.Fatalf("回退分母时应按 10/10 命中：%+v", p)
	}
}

func TestSequentialPickDenomFloor(t *testing.T) {
	c := []Candidate{{FishKey: "solo", Weight: 25, Chance: 1, Tier: TierGood}}
	shares := NormalizeWeights(c)
	if p := SequentialPick(c, shares, 25, 0, func() float64 { return 0.1 }); !p.Good {
		t.Fatalf("无分母下限时应命中：%+v", p)
	}
	for i := 0; i < 20; i++ {
		if p := SequentialPick(c, shares, 25, 255, func() float64 { return 0.1 }); p.Good {
			t.Fatalf("下限 255 时第 %d 次不该命中：%+v", i, p)
		}
	}
	rich := []Candidate{{FishKey: "rich", Weight: 300, Chance: 1, Tier: TierGood}}
	if p := SequentialPick(rich, NormalizeWeights(rich), 300, 255, func() float64 { return 0.1 }); !p.Good {
		t.Fatalf("权重超过下限不应被压低：%+v", p)
	}
	if p := SequentialPick(c, shares, 25, math.NaN(), func() float64 { return 0 }); !p.Good {
		t.Fatalf("非法下限应忽略：%+v", p)
	}
}
