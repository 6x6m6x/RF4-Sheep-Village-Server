package gameserver

import (
	"context"
	"math"
	"time"
)

func (s *Server) weatherFishActivity(species string, c fishRollContext) float64 {
	if s.tunableF("fish_weather_enabled", 0) != 1 {
		return 1
	}
	ctx, cancel := newDBContext()
	p := s.cachedFishEcology(ctx, c, species)
	cancel()
	water := fishWaterConditionsFor(p, c)
	tolerance := math.Max(2.2, (p.TempMaxC-p.TempMinC)/2)
	z := (water.WaterTempC - p.TempPrefC) / tolerance
	thermal := .35 + .65*math.Exp(-.5*z*z)
	activity := fishSeasonWeight(p, water.Season) *
		fishWeatherKindWeight(p, c.weather.kind) * thermal *
		(1 - math.Abs(p.ClarityPref-water.Clarity)*.20)
	return clampFloat(activity*p.Activity, .15, 1.25)
}

// 等待节奏参考本水域鱼种；实际吃口仍逐鱼判定，不把低活跃归一化掉。
func (s *Server) weatherBiteDelayFactor(st *FishState, weather fishingWeather, now time.Time) float64 {
	if st == nil || !weather.known || s.tunableF("fish_weather_enabled", 0) != 1 {
		return 1
	}
	weights := map[string]float64{}
	baitLoc := st.Loc
	if s.DB != nil {
		ctx := s.dbCtx()
		loc := s.DB.ResolveStatLoc(ctx, st.Loc)
		if loc != "" {
			baitLoc = loc
			if roster, err := s.DB.LocRoster(ctx, loc); err == nil {
				for _, fish := range roster {
					weights[fish.FishKey] = fish.Catches
				}
			}
			if overrides, err := s.DB.FishWeightOverrides(ctx, loc); err == nil {
				for key, setting := range overrides {
					if setting.Enabled && setting.Weight > 0 {
						weights[key] = setting.Weight
					} else {
						weights[key] = 0
					}
				}
			}
		}
	}
	if len(weights) == 0 {
		pool := fishPools[st.Loc]
		if len(pool) == 0 {
			pool = defaultFishPool
		}
		for _, fish := range pool {
			weights[fish.species]++
		}
	}
	keys, values := make([]string, 0, len(weights)), make([]float64, 0, len(weights))
	for species, weight := range weights {
		keys, values = append(keys, species), append(values, weight)
	}
	if s.tunableF("fish_bait_rules_enabled", 0) == 1 {
		baits := []string{st.Bait}
		if s.DB != nil && st.GearGuid != "" {
			baits = s.currentBaits(s.dbCtx(), st.GearGuid)
		}
		keys, values = s.filterFishBaitSet(baitLoc, baits, keys, values, now, fishRollContext{rigType: st.RigType})
	}
	marineLayer, marineLayerKnown := s.marineContextLayer(st)
	rollCtx := fishRollContext{
		rigType: st.RigType, depthCM: st.DepthCM, lureLayer: st.LureLayer,
		lureAction: st.LureAction, now: now, weather: weather,
		marineLayer: marineLayer, marineLayerKnown: marineLayerKnown,
		loc: st.Loc, spot: st.Spot, cache: newFishingRollCache(),
	}
	rollCtx.skill = st.Bonus
	var total, active float64
	for i, species := range keys {
		weight := values[i]
		if weight > 0 {
			total += weight
			active += weight * s.weatherFishActivity(species, rollCtx)
		}
	}
	if total <= 0 || active <= 0 {
		return 1
	}
	return 1 / math.Sqrt(active/total)
}

func (s *Server) emptyWeatherBiteLocked(sess *Session, st *FishState, now time.Time) {
	st.PushSent = false
	st.Pending = nil
	st.Resolved = true
	// 路亚"一杆一口"：这一口没接上就整杆作废，不再原地重排——否则钓组留在
	// 水里会一直重掷骰，抛下去不动也持续出鱼。只有真的收线重抛（14/7
	// newCast）才会清掉 LureVoid 重新开始。
	if s.lureOneCastMode(st.RigType) {
		st.LureVoid = true
		return
	}
	// An empty roll consumes one bite opportunity, not the cast. A lure that
	// remains in the water must keep checking independently of the held rod.
	if st.Hooked || !st.CastActive || !st.InWater || !s.canFishWithBait(s.dbCtx(), sess.Userid, st.GearGuid) || s.weatherRigBroken(s.dbCtx(), sess.Userid, st.GearGuid) {
		return
	}
	st.Resolved = false
	// 生态发鱼空轮：路亚走独立重排间隔；其它钓法三档各自按周期重抽自己那档。
	if s.baitFirstEnabled() && st.BaitFirstGeneration == st.castGeneration && st.BaitFirstEmpty {
		if rigTypeLureFamily[st.RigType] {
			s.armBaitFirstLureRerollLocked(sess, st, now)
		} else {
			s.advanceBaitFirstCheckpointLocked(sess, st, now)
		}
		return
	}
	delay := s.scheduledBiteDelay(sess, st, now, st.Bonus)
	// 空轮快速重排（bite_empty_retry_scale，默认 1=与正常咬钩同节奏）：
	// 候选被门/名册/散布滤光时缩短下一轮等待，玩家不至于为一杆空轮等满全延迟。
	if scale := s.tunableF("bite_empty_retry_scale", 1); scale > 0 && scale < 1 {
		delay *= scale
	}
	s.armBiteTimerLocked(sess.Userid, st, now.Add(time.Duration(delay*float64(time.Second))))
}

// 共同部件损坏或已知钩（含拟饵内置活性钩）全部损坏时停口；缺少资料保持原行为。
func (s *Server) weatherRigBroken(ctx context.Context, uid int64, gear string) bool {
	if s.DB == nil || gear == "" {
		return false
	}
	type hookProbe struct {
		hook       string
		baits      []string
		hostBroken bool
	}
	guids := []string{gear}
	var probes []hookProbe
	seenHooks := map[string]bool{}
	if rows, err := s.DB.ListRigComponents(ctx, gear); err == nil {
		for _, row := range rows {
			switch row.Slot {
			case gearCatReel, gearCatLine, gearCatLeader, gearCatLeaderWire:
				guids = append(guids, row.GUID)
			case catHook:
				hookRow, err := s.DB.GetItemByGUID(ctx, row.GUID)
				if err == nil && hookRow != nil && hookRow.UID == uid && !seenHooks[row.GUID] {
					probes = append(probes, hookProbe{hook: row.GUID})
					seenHooks[row.GUID] = true
				}
			case catLure:
				lure, err := s.DB.GetItemByGUID(ctx, row.GUID)
				if err != nil || lure == nil || lure.UID != uid {
					continue
				}
				hook := s.lureActiveHookGUID(ctx, row.GUID)
				if hook != "" && !seenHooks[hook] {
					probes = append(probes, hookProbe{hook: hook, baits: []string{row.GUID}, hostBroken: lure.Durability <= 0})
					seenHooks[hook] = true
				}
			}
		}
	}
	for _, g := range guids {
		if row, err := s.DB.GetItemByGUID(ctx, g); err == nil && row != nil && row.UID == uid && row.Durability <= 0 {
			return true
		}
	}
	knownHooks, brokenHooks := 0, 0
	for _, probe := range probes {
		def, durability := s.baitedHookDef(ctx, baitedHookSet{hookGUID: probe.hook, baitGUIDs: probe.baits})
		if def == nil {
			continue
		}
		knownHooks++
		if durability <= 0 || probe.hostBroken {
			brokenHooks++
		}
	}
	return knownHooks > 0 && brokenHooks == knownHooks
}
