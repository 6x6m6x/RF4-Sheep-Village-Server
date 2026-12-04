package gameserver

import (
	"context"
	"time"

	"rf4server/internal/ecology/paint"

	"rf4server/internal/store"
)

// 鱼群画笔分布（以鱼为中心）：后台给每条鱼在水域里配一种分布模式，
// 判鱼时作为逐鱼权重覆盖层，作用在图区名册之后。没配画笔的鱼完全不受影响。
//
// 落点水深 c.spotEnv.DepthM 是服务端按 (loc,spot,x,z) 哈希生成的模拟值
// （无客户端水深栅格图），deep 模式据此与 deep_min_m 阈值比较。
// area 模式落点按 8m 细格取该鱼涂色权重；同一格没涂 → 该鱼在此不出。
// 一鱼多格可各带不同权重（同格后涂覆盖先涂由 store 归一化保证）。

const (
	fishPaintCellM    = paint.CellM // 8 米细格（原区域 40m 的 1/5）
	fishPaintCacheTTL = 30 * time.Second
)

// fishPaintFor 取当前水域的画笔配置（按鱼 key 索引），带 TTL 缓存。
func (s *Server) fishPaintFor(ctx context.Context, loc string) map[string]store.FishPaint {
	if s.DB == nil || loc == "" {
		return nil
	}
	s.fishPaintMu.RLock()
	if s.fishPaintCache != nil && time.Since(s.fishPaintAt) < fishPaintCacheTTL {
		m := s.fishPaintCache[loc]
		s.fishPaintMu.RUnlock()
		return m
	}
	s.fishPaintMu.RUnlock()

	s.fishPaintMu.Lock()
	defer s.fishPaintMu.Unlock()
	if s.fishPaintCache != nil && time.Since(s.fishPaintAt) < fishPaintCacheTTL {
		return s.fishPaintCache[loc]
	}
	all, err := s.DB.ListAllFishPaint(ctx)
	if err != nil {
		s.log.Warn("读取鱼群画笔分布失败", "err", err)
		all = nil
	}
	m := map[string]map[string]store.FishPaint{}
	for _, p := range all {
		if m[p.Loc] == nil {
			m[p.Loc] = make(map[string]store.FishPaint, len(all))
		}
		m[p.Loc][p.FishKey] = p
	}
	s.fishPaintCache = m
	s.fishPaintAt = time.Now()
	return m[loc]
}

func (s *Server) invalidateFishPaint() {
	s.fishPaintMu.Lock()
	s.fishPaintCache = nil
	s.fishPaintMu.Unlock()
}

// fishPaintWeightFor 返回画笔层对指定鱼在当前落点的权重系数：
// 返回值 = 0 表示这条鱼在此不出；-1 表示没有配置（调用方保持原权重）。
// weight 是 1..该图预设上限（loc_fish.catches 最大值，后台 FishPaintWeightLimit 给出），
// 直接作为相对权重乘子（同一水域各鱼之间按值竞争，越高越多）。上限只取预设的最大值，
// 不照搬预设权重的分布。
func fishPaintWeightFor(p store.FishPaint, c fishRollContext) float64 {
	return paint.WeightAt(p, c.x, c.z, c.hasPos, c.spotEnv.Known, c.spotEnv.DepthM)
}

// applyFishPaint 把画笔分布作为逐鱼权重覆盖层作用到候选上：
// 配置了画笔的鱼，权重 = 画笔值（global 全图 / deep 达水深阈值 / area 落点格权重）；
// 没配置的鱼保持原权重不变。权重 0 的鱼剔除。
// 返回 (keys, wts, changed)；changed=false 表示没有任何鱼配了画笔，调用方什么都不用做。
func (s *Server) applyFishPaint(ctx context.Context, statLoc string, keys []string, wts []float64, c fishRollContext) ([]string, []float64, bool) {
	paints := s.fishPaintFor(ctx, statLoc)
	if len(paints) == 0 {
		return keys, wts, false
	}
	changed := false
	outKeys := make([]string, 0, len(keys))
	outWts := make([]float64, 0, len(wts))
	for i, key := range keys {
		w := wts[i]
		if p, ok := paints[key]; ok {
			if pw := fishPaintWeightFor(p, c); pw >= 0 {
				w = pw
				changed = true
			}
		}
		if w > 0 {
			outKeys = append(outKeys, key)
			outWts = append(outWts, w)
		}
	}
	return outKeys, outWts, changed
}
