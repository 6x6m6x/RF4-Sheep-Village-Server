package gameserver

import "rf4server/internal/ecology/baitfirst"

// 按鱼定档：把抽中的那条鱼对当前饵的适口档覆盖到本杆 pace。
// 沿用作者已有的 pace_* 参数，不新增 tunable。

// ecologyPaceTierParams 按作者三档取「延迟因子 / 底层杆概率 / 路亚轮概率」。
func (s *Server) ecologyPaceTierParams(tier int) (factor, prob, lureProb float64) {
	switch tier {
	case 2: // good
		return 1.0, s.tunableF("pace_prob_good", 1.0), s.paceLureProbForTier(2)
	case 1: // mid
		return s.tunableF("pace_factor_mid", 1.6), s.tunableF("pace_prob_mid", 0.5), s.paceLureProbForTier(1)
	default: // bad
		return s.tunableF("pace_factor_bad", 3.0), s.tunableF("pace_prob_bad", 0.12), s.paceLureProbForTier(0)
	}
}

// baitTierToPaceTier 把适口档映射为作者 pace 三档。
func baitTierToPaceTier(tier int) int {
	switch tier {
	case baitfirst.TierGood:
		return 2
	case baitfirst.TierMid:
		return 1
	default:
		return 0
	}
}

// applyFishPaceTier 调用方需持有 st.mu，且 pace 已开启。
func (s *Server) applyFishPaceTier(st *FishState, baitTier int) {
	if st == nil || !st.PaceKnown || !s.paceEnabled() {
		return
	}
	tier := baitTierToPaceTier(baitTier)
	factor, prob, lureProb := s.ecologyPaceTierParams(tier)
	st.PaceTier, st.PaceFactor = tier, factor
	st.PaceProb, st.PaceLureProb = prob, lureProb
}
