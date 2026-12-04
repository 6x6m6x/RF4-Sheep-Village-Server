package gameserver

// 生态编辑器与判鱼链共用的只读投影。管理后台的三个诊断接口复用这里的实现，
// 保证「看到的权重/档位」与实际发鱼完全一致。

import (
	"context"
	"encoding/json"
	"strings"

	"rf4server/internal/ecology/baitfirst"
)

// canonicalBaitID / baitDefinitionID 与既有 legacyBaitIDs 映射共用一张表，
// 只补上生态发鱼链需要的两个方向。
func canonicalBaitID(id string) string {
	if old, ok := legacyBaitIDs[id]; ok {
		return old
	}
	return id
}

func baitDefinitionID(id string) string {
	for old, real := range legacyBaitIDs {
		if old == id {
			return real
		}
	}
	return id
}

const carnivorePlantDietMax = 0.35

func plantBoilieBait(b ruleBait) bool {
	return b.category == 27 && (b.baitType == 8 || b.baitType == 10 || b.baitType == 11 || b.baitType == 13)
}

// carnivoreByDiet 按食性 JSON 判定「不吃植物饵与煮饵」的肉食鱼。
// 缺食性数据不猜，避免误伤。
func carnivoreByDiet(dietJSON string) bool {
	var diet map[string]float64
	if strings.TrimSpace(dietJSON) == "" || json.Unmarshal([]byte(dietJSON), &diet) != nil || len(diet) == 0 {
		return false
	}
	plant, ok := diet["plant"]
	if !ok || plant > carnivorePlantDietMax {
		return false
	}
	return diet["boilie"] <= carnivorePlantDietMax
}

func (s *Server) baitRejectedByCarnivoreDiet(ctx context.Context, c fishRollContext, fishKey string, b ruleBait) bool {
	if !plantBoilieBait(b) || s == nil || s.DB == nil {
		return false
	}
	return carnivoreByDiet(s.cachedFishEcology(ctx, c, fishKey).DietJSON)
}

// ExportedBaitDietKeys 把目录里的饵类别/子类映射到 diet_json 键。
func ExportedBaitDietKeys(category, sub int64) []string {
	if category == 17 {
		return []string{"lure"}
	}
	return biteGateDietKeys(ruleBait{baitType: sub})
}

// ExportedEvidenceTierToBaitTier 用 companion 证据等级直接分档。
func ExportedEvidenceTierToBaitTier(evTier int) int {
	switch {
	case evTier >= 3:
		return baitfirst.TierGood
	case evTier == 2:
		return baitfirst.TierMid
	default:
		return baitfirst.TierBad
	}
}

// ExportedCanonicalBaitID / ExportedCarnivoreByDiet 让后台与判鱼共用同一口径。
func ExportedCanonicalBaitID(id string) string     { return canonicalBaitID(id) }
func ExportedCarnivoreByDiet(dietJSON string) bool { return carnivoreByDiet(dietJSON) }

// ExportedFishDielWeight 返回指定游戏小时的昼夜生态权重。
func ExportedFishDielWeight(fishKey string, hour int64, dielCurve string, dielMask int64) float64 {
	return fishDielWeight(fishEcologyProfile{
		FishKey: fishKey, DielCurve: dielCurve, DielMask: dielMask,
	}, hour)
}

// ExportedWorldHour 返回 RF4 世界钟小时。
func ExportedWorldHour(unixSec int64) int64 {
	_, hour := worldDayAndHour(unixSec)
	return hour
}

// ecologyGameRealSecPerHour 是官方世界钟倍率下的固定换算：24 游戏小时 = 1 现实小时。
// 一昼夜鱼获预估用它把真实等待秒折算成游戏小时。
const ecologyGameRealSecPerHour = 150.0

// ExportedWorldUnixForHour 把游戏小时换算成用于昼夜权重采样的 Unix 秒。
func ExportedWorldUnixForHour(hour int) int64 {
	return worldDayEpochUnix + int64(float64(hour)*ecologyGameRealSecPerHour)
}

// ExportedWorldIsNight 与实钓昼夜快照同口径（19:00–06:00 算夜间）。
func ExportedWorldIsNight(unixSec int64) bool { return worldIsNight(unixSec) }

// ExportedGameRealSecPerHour 一个游戏小时对应的真实秒数。
func ExportedGameRealSecPerHour() float64 { return ecologyGameRealSecPerHour }

// biteProbabilityGate 原生发鱼沿用 bite_probability；生态发鱼真正预抽过鱼的
// 一杆，开口已由候选表抽中与开口率决定，不能再掷第二次骰子。
// 没有预抽记录时保持官方口径，避免编辑器未开启时也跳过 bite_probability。
func (s *Server) biteProbabilityGate(st *FishState) float64 {
	if s.baitFirstEnabled() && st != nil &&
		st.BaitFirstGeneration == st.castGeneration &&
		(st.BaitFirstSpecies != "" || st.BaitFirstEmpty) {
		return 1
	}
	return s.biteProbabilityForLoc(st.Loc)
}
