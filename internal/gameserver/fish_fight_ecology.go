package gameserver

import (
	"math"
	"time"
)

// 按鱼种自然习性（PR987）在原有逐鱼种动作池上调节发力节奏。这里的倍率是玩法调校，
// 原池的 f8、f9 张力标定仍参与后续统一缩放。
type escapeResponse struct {
	opening          int
	surge, fade, run float64
	pace, travel     float64
}

var escapeResponses = map[string]escapeResponse{
	"sprint":  {dashStart, 1.10, .49, 1.06, 1.17, 1.08},
	"cruise":  {dashStart, 1.04, .70, 1.04, 1.10, 1.30},
	"ambush":  {dashStart, 1.12, .46, 1.03, 1.12, .94},
	"dive":    {diveStart, 1.04, .62, 1.03, 1.05, 1.24},
	"roll":    {rollStart, 1.04, .54, 1.01, .99, 1.02},
	"pulse":   {dashStart, .98, .58, .95, .96, .84},
	"passive": {freeStart, .49, .29, .47, .48, .65},
}

// fishBiteLayerLocked 只使用当前抛竿的水层证据。0 表示未知。
func (s *Server) fightBiteLayerLocked(st *FishState, f *RolledFish, now time.Time) float64 {
	switch {
	case f.SurfaceBite:
		return lureSurfaceLayer
	case marineRigType(st.RigType):
		if z, ok := s.marineContextLayer(st); ok {
			return clampFloat(z, lureSurfaceLayer, 1)
		}
		return 0
	case floatRigTypes[st.RigType]:
		if !st.HasCastPos || f.DepthCM <= 0 {
			return 0
		}
		ctx, cancel := newDBContext()
		defer cancel()
		level := s.resolveRollLevelKey(ctx, st.Loc)
		if depth, ok := localCastWaterDepthM(level, st.CastPosX, st.CastPosZ); ok && depth > 0 {
			return clampFloat(float64(f.DepthCM)/100/depth, lureSurfaceLayer, 1)
		}
	case bottomRigTypes[st.RigType]:
		return .93
	case rigTypeLureFamily[st.RigType]:
		age := now.Sub(st.LureLayerAt)
		if !st.LureLayerAt.IsZero() && age >= 0 && age <= 2*time.Second && st.LureLayer > 0 {
			return normalizeWaterLayer(st.LureLayer)
		}
	}
	return 0
}

func ecologicalFightRows(f *RolledFish, relativeSize float64, plan fightPlan, base [][19]float64) [][19]float64 {
	h := speciesNaturalHistory[f.Species]
	if h.confidence == 0 || f.WeightG <= 0 {
		return plan.maneuvers(base)
	}

	r := escapeResponses[h.escape]
	mix := func(v float64) float64 { return 1 + h.confidence*(v-1) }
	// 相对体型影响持续时间，绝对拉力和耐力仍由原有鱼重字段承担。
	size := math.Sqrt(clampFloat(relativeSize, .03, 1))
	plan.seconds *= mix(r.travel * (.89 + .26*size))
	plan.speed *= mix(r.pace * (.94 + .12*size))
	if h.confidence == 1 {
		plan.opening = r.opening
	}
	if r.opening == diveStart && f.FightBiteLayer >= .82 {
		// 已贴底就先横逃，并把一部分持续下潜的权重让给横切。
		plan.opening = dashStart
		transfer := .4 * plan.hold
		plan.hold -= transfer
		plan.dash += transfer
	} else if h.layer == "bottom" && f.FightBiteLayer > 0 && f.FightBiteLayer < .45 && r.opening != rollStart && h.escape != "passive" {
		plan.opening = diveStart
	}
	if h.escape == "passive" {
		plan.opening = freeStart
	}
	// 开场由同类常规动作派生。给新引入的动作留一点常规权重。
	switch plan.opening {
	case diveStart:
		if plan.hold == 0 {
			plan.hold, plan.swim = 1, max(0, plan.swim-1)
		}
	case dashStart:
		if plan.dash == 0 {
			plan.dash, plan.swim = 1, max(0, plan.swim-1)
		}
	case rollStart:
		if plan.roll == 0 {
			plan.roll, plan.swim = 1, max(0, plan.swim-1)
		}
	}
	rows := plan.maneuvers(base)
	for i := range rows {
		a := &rows[i]
		id := int(a[0])
		switch {
		case (id == dashStart || id == rollStart || id == diveStart) && a[15] > 0:
			a[6] = mix(r.surge * (.94 + .10*size))
			a[7] = .8 + h.confidence*(r.fade-.8)
			switch h.escape {
			case "cruise", "dive":
				a[3] = min(1.5, a[3]*(1+.6*size*h.confidence))
			case "pulse":
				a[2] = min(a[2], .36)
				a[3] = min(a[3], .75)
			}
		case id == 300 || id == 301:
			// 回游和换向时逐步卸力，原池仍只保留一次短回游。
			a[6] *= mix(.87)
			a[7] *= mix(.74)
		case id == diveStart || id == dashStart || id == rollStart:
			a[6] *= mix(r.run)
			a[7] *= mix(.77 + .11*size)
		}
		if h.escape == "passive" && id >= 300 {
			a[4] *= mix(.52)
			a[5] *= mix(.52)
			a[6] *= mix(r.surge)
			a[7] *= mix(r.fade)
		}
	}
	return rows
}
