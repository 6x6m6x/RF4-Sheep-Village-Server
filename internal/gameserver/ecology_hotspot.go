package gameserver

import (
	"context"
	"math"

	"rf4server/internal/ecology/baitfirst"
	"rf4server/internal/ecology/paint"
)

// 生态化热点区（原活跃区）折算。
//
// 口径（2026-12-02）：
//   - 热区唯一来源是编辑器手涂格 fish_paint.zone_cells；不再有 3 天自动重掷、
//     随机方块、固定点位选块。固定点位退化为每条鱼自身的视觉证据标记。
//   - 聚团是零和的：热区内该鱼权重 ×hotFactor，其余活动区格 ×coldFactor，
//     总权重（抽象鱼数）不变；强度取 fish_active_boost（3/6/12，2026-12-02 重设）。
//     2026-12-03 起实际倍率还要再夹一道下限：非热点格折算后权重不得低于 1，
//     宁可截低实际倍率也不让一条鱼在某格绝迹。
//   - suppress / inhibit 已废弃，不再压制其它鱼，也不做区外自重抑制。
//   - 区域鱼热点必须落在其活动区内且不得覆盖整块活动区；全域鱼热点落在
//     已涂水域格内，水域未涂时全图皆水域。
//   - 环境只改咬钩意愿（开口率），不改位置，不进这里的权重折算。
//   - 定时聚团接口预留（fishZoneActivated），本次不接入，热区恒生效。

// hotspotActivity 是一条鱼在某水域的活动区权重和 S、热点权重和 Sh，
// 以及非热点格里最低的基础权重 minCold（用来保证折算后不低于 1）。
type hotspotActivity struct {
	total   float64
	hot     float64
	minCold float64
}

// hotspotCellsOf 从画笔配置取一条鱼的手涂热点格集合。
func hotspotCellsOf(p paint.FishPaint) map[int64]struct{} {
	if !p.ZoneEnabled || len(p.ZoneCells) == 0 {
		return nil
	}
	out := make(map[int64]struct{}, len(p.ZoneCells))
	for _, hc := range p.ZoneCells {
		out[paint.CellKey(hc[0], hc[1])] = struct{}{}
	}
	return out
}

// paintCellKeyOf 把当前落点换算成画笔格 key。
func paintCellKeyOf(c *fishRollContext) int64 {
	if !c.hasPos || math.IsNaN(c.x) || math.IsNaN(c.z) {
		return -1
	}
	return paint.CellKey(int(math.Floor(c.x/paint.CellM)), int(math.Floor(c.z/paint.CellM)))
}

// cellWeightInPaint 返回一条鱼在给定格的底权重（画笔口径），不在活动区返回 0。
func cellWeightInPaint(p paint.FishPaint, ck int64) float64 {
	if p.Mode == "area" {
		for _, cell := range p.Cells {
			if paint.CellKey(cell[0], cell[1]) == ck {
				return float64(cell[2])
			}
		}
		return 0
	}
	return float64(p.Weight)
}

// activityTotalOf 计算一条鱼整块活动区的底权重和 S（不含聚团/环境）。
func (s *Server) activityTotalOf(ctx context.Context, loc string, p paint.FishPaint) float64 {
	if p.Mode == "area" && len(p.Cells) > 0 {
		var total float64
		for _, cell := range p.Cells {
			total += float64(cell[2])
		}
		return total
	}
	w := float64(p.Weight)
	if s.DB != nil {
		if cells, err := s.DB.ListFishWaterCells(ctx, loc); err == nil {
			n := 0
			for _, cell := range cells {
				if cell.Depth > 0 && (p.Mode != "deep" || float64(cell.Depth) >= p.DeepMinM) {
					n++
				}
			}
			if n > 0 {
				return w * float64(n)
			}
		}
	}
	span := int(s.tunableF("fish_active_zone_span", 128))
	if span < paint.ZoneSide {
		span = 128
	}
	return w * float64(span*span)
}

// hotspotActivityOf 计算活动区与热点的权重和。
// 区域鱼活动区 = 自己涂色格（逐格权重）；全域/深水鱼活动区 = 已涂水域格
// （每格同权 = 该鱼的画笔权重），水域未涂时按 span×span 名义全域格数兜底。
func (s *Server) hotspotActivityOf(ctx context.Context, loc string, p paint.FishPaint, hot map[int64]struct{}) hotspotActivity {
	var a hotspotActivity
	if p.Mode == "area" && len(p.Cells) > 0 {
		for _, cell := range p.Cells {
			w := float64(cell[2])
			a.total += w
			if _, hit := hot[paint.CellKey(cell[0], cell[1])]; hit {
				a.hot += w
			} else if a.minCold <= 0 || w < a.minCold {
				a.minCold = w
			}
		}
		return a
	}

	w := float64(p.Weight)
	a.minCold = w
	water := 0
	if s.DB != nil {
		if cells, err := s.DB.ListFishWaterCells(ctx, loc); err == nil {
			valid := make([]paint.WaterCell, 0, len(cells))
			for _, cell := range cells {
				if cell.Depth > 0 && (p.Mode != "deep" || float64(cell.Depth) >= p.DeepMinM) {
					valid = append(valid, cell)
				}
			}
			water = len(valid)
			for _, cell := range valid {
				if _, hit := hot[paint.CellKey(cell.GX, cell.GZ)]; hit {
					a.hot += w
				}
			}
		}
	}
	if water == 0 {
		// 没有涂水域 → 全图皆水域：名义全域格数取 span×span，
		// 让热区成为温和聚团而不是把其它格压到 0。
		span := int(s.tunableF("fish_active_zone_span", 128))
		if span < paint.ZoneSide {
			span = 128
		}
		water = span * span
		a.hot = w * float64(len(hot))
	}
	a.total = w * float64(water)
	return a
}

// applyFishHotspot 把落点格的手涂热点零和折算进本点位候选。
// wts 入参是聚团前的真实点位权重（尚未乘环境因子）。
func (s *Server) applyFishHotspot(ctx context.Context, statLoc string, keys []string, wts []float64, c fishRollContext) {
	if !c.hasPos || math.IsNaN(c.x) || math.IsNaN(c.z) || statLoc == "" {
		return
	}
	if s.tunableF("fish_active_zone_enabled", 0) != 1 {
		return
	}
	gx, gz := int(math.Floor(c.x/paint.CellM)), int(math.Floor(c.z/paint.CellM))
	ck := paint.CellKey(gx, gz)
	paints := s.fishPaintFor(ctx, statLoc)

	for i, key := range keys {
		if wts[i] <= 0 || math.IsNaN(wts[i]) || math.IsInf(wts[i], 0) {
			continue
		}
		p, ok := paints[key]
		if !ok {
			continue
		}
		hot := hotspotCellsOf(p)
		if len(hot) == 0 {
			continue
		}
		act := s.hotspotActivityOf(ctx, statLoc, p, hot)
		boost, _, hasBoost := s.fishActiveBoostFor(ctx, statLoc, key)
		if !hasBoost || boost <= 0 || math.IsNaN(boost) || math.IsInf(boost, 0) {
			boost = s.tunableF("fish_active_zone_boost", 12)
		}
		// 落点必须落在这条鱼的活动区内，聚团因子才生效；区域鱼落在自己活动区
		// 之外时这条鱼本就不该在此出（画笔权重已为 0），这里也绝不误叠冷因子。
		if p.Mode == "area" && cellWeightInPaint(p, ck) <= 0 {
			continue
		}
		hf, cf, active := baitfirst.ClusterRedistributeWithFloor(act.total, act.hot, act.minCold, boost)
		if !active {
			continue
		}
		if _, inHot := hot[ck]; inHot {
			wts[i] *= hf
		} else {
			wts[i] *= cf
		}
	}
}
