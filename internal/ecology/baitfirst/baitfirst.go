// Package baitfirst 实现「饵优先发鱼」的纯计算：动态权重分母、三档饵效、单轮抽鱼。
//
// 纯逻辑包：不含 tunables、数据库或服务器类型。调用方负责提供鱼种权重、
// 开口率、饵效档位与随机源，并把结果接回现有发鱼链。
//
// 2026-12-02 生态化口径：真实权重本身即抽象鱼数， pollution 污染池与
// bait_effect_* 额外倍率已删除——抽鱼只按壳体内给出的真实份额，保证零和。
// 概率分母是「点位上所有会出现的鱼的权重和」（presentSum）：鱼都在那里，
// 不吃这款饵的鱼虽不进候选，仍要撑大分母——吃饵鱼得从其它鱼的缝隙里挤过去。
// 分母下限保留为可选参数，由调用方用开关决定是否启用（传入 0 即不设下限）。
package baitfirst

import (
	"math"
	"sort"
)

const (
	TierGood = 0
	TierMid  = 1
	TierBad  = 2
)

// Candidate 是一条参与抽表的候选鱼（会吃这款饵的鱼）。Weight 是聚团/环境
// 折算后的真实点位权重；Chance 是开口率（0~1）。最终份额 = Weight × Chance。
// 注意概率分母不是候选份额之和，而是本点位全部会出现的鱼的权重和
// （presentSum，含不吃这款饵的鱼），由调用方在食性过滤前累加给出。
type Candidate struct {
	FishKey string
	Weight  float64
	Chance  float64
	Tier    int
}

// NormalizeWeights 计算每条候选鱼在本点位的有效份额 = Weight × Chance。
// 非正数与非法值丢弃；全部无有效份额时保持空轮，不把零开口率候选重新放回。
// 返回切片与传入候选一一对应；它只用于掷骰顺序与单鱼概率分子，概率分母
// 由调用方传入本点位全部鱼的权重和（presentSum），不在这里求和。
func NormalizeWeights(cands []Candidate) []float64 {
	out := make([]float64, len(cands))
	if len(cands) == 0 {
		return out
	}
	for i, c := range cands {
		if c.Weight <= 0 || math.IsNaN(c.Weight) || math.IsInf(c.Weight, 0) {
			continue
		}
		ch := c.Chance
		if ch <= 0 || math.IsNaN(ch) || math.IsInf(ch, 0) {
			continue
		}
		if ch > 1 {
			ch = 1
		}
		out[i] = c.Weight * ch
	}
	if sumShares(out) <= 0 {
		for i, c := range cands {
			if c.Weight > 0 && !math.IsNaN(c.Weight) && !math.IsInf(c.Weight, 0) &&
				c.Chance > 0 && !math.IsNaN(c.Chance) && !math.IsInf(c.Chance, 0) {
				out[i] = 1
			}
		}
	}
	return out
}

// sumShares 把全部候选的份额求和，在 presentSum 无效时作为回退分母。
func sumShares(shares []float64) float64 {
	total := 0.0
	for _, s := range shares {
		if s > 0 && !math.IsNaN(s) && !math.IsInf(s, 0) {
			total += s
		}
	}
	return total
}

// Pick 是一次抽鱼结果。Good=false 表示本轮没抽中，本轮不发鱼。
type Pick struct {
	FishKey string
	Good    bool
}

// pickOnce 是单轮抽表的公共实现：按「好→中→差、档内权重从高到低」逐条以
// 自身份额/概率分母独立掷骰，命中即停。
//
// 分母口径（2026-12-02 锁定）：presentSum = 本点位所有会出现的鱼的权重和，
// 含不吃这款饵的鱼——鱼都在那里，吃饵的鱼要从其它鱼的缝隙里挤过去。
// presentSum<=0（或非法）时回退为候选份额和 sumShares。分母再受可选
// denomFloor 下限约束；
// tierFilter>=0 时只尝试该档，但分母仍是点位全鱼，保证单档检查点与整表
// 抽鱼的每条鱼概率完全同口径。
func pickOnce(cands []Candidate, shares []float64, presentSum float64, denomFloor float64, tierFilter int, rng func() float64) Pick {
	if rng == nil {
		rng = func() float64 { return 0.5 }
	}
	if math.IsNaN(denomFloor) || math.IsInf(denomFloor, 0) || denomFloor < 0 {
		denomFloor = 0
	}
	if math.IsNaN(presentSum) || math.IsInf(presentSum, 0) || presentSum <= 0 {
		presentSum = sumShares(shares)
	}
	denom := presentSum
	if denom < denomFloor {
		denom = denomFloor
	}
	if denom <= 0 {
		return Pick{}
	}
	order := make([]int, 0, len(cands))
	for i := range cands {
		if shares[i] <= 0 {
			continue
		}
		if tierFilter >= 0 && cands[i].Tier != tierFilter {
			continue
		}
		order = append(order, i)
	}
	sort.SliceStable(order, func(a, b int) bool {
		i, j := order[a], order[b]
		if cands[i].Tier != cands[j].Tier {
			return cands[i].Tier < cands[j].Tier
		}
		return shares[i] > shares[j]
	})
	for _, i := range order {
		if rng() < shares[i]/denom {
			return Pick{FishKey: cands[i].FishKey, Good: true}
		}
	}
	return Pick{}
}

// SequentialPick 落饵时的整表单轮抽鱼（好→中→差顺序）。presentSum 是点位
// 全部鱼的权重和（含不吃饵的鱼），denomFloor 是可选分母下限。
func SequentialPick(cands []Candidate, shares []float64, presentSum float64, denomFloor float64, rng func() float64) Pick {
	return pickOnce(cands, shares, presentSum, denomFloor, -1, rng)
}

// PickFromTier 只从指定档位抽一次（好/中/差三档检查点用）。分母仍是点位
// 全部鱼的权重和；Good=false 表示该档本检查点轮空。
func PickFromTier(cands []Candidate, shares []float64, presentSum float64, tier int, denomFloor float64, rng func() float64) Pick {
	return pickOnce(cands, shares, presentSum, denomFloor, tier, rng)
}
