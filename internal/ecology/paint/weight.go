package paint

import "math"

// WeightAt 返回画笔层对指定鱼在当前落点的权重系数。
// 0 表示这条鱼在此不出；-1 表示没有配置（调用方保持原权重）。
// depthKnown/depthM 只用于 deep 模式；x/z 为世界坐标（米）。
func WeightAt(p FishPaint, x, z float64, hasPos, depthKnown bool, depthM float64) float64 {
	if !p.Enabled {
		return -1
	}
	switch p.Mode {
	case "global":
		return float64(p.Weight)
	case "deep":
		if !depthKnown || depthM < p.DeepMinM {
			return 0
		}
		return float64(p.Weight)
	case "area":
		if !hasPos || math.IsNaN(x) || math.IsNaN(z) || len(p.Cells) == 0 {
			return 0
		}
		gx, gz := int(math.Floor(x/CellM)), int(math.Floor(z/CellM))
		for _, cell := range p.Cells {
			if cell[0] == gx && cell[1] == gz {
				if cell[2] <= 0 {
					return 0
				}
				return float64(cell[2])
			}
		}
		return 0 // 该格没涂 → 此鱼在此不出
	}
	return -1
}
