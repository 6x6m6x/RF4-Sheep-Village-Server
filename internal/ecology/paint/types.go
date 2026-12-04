// Package paint 是「鱼群画笔 / 水域画笔」编辑器的自包含实现。
//
// 本包不依赖 rf4server、不碰数据库、不读 tunables：只定义领域类型、纯算法、
// 编辑器服务与 HTTP handler。服务端原生代码只需实现 Deps 接口并注册路由，
// 以及把 store 的旧类型别名到本包类型即可。
package paint

import (
	"encoding/json"
	"fmt"
	"strings"
)

// FishPaint 是一条鱼在某水域的画笔配置。
// mode: global 全域 / deep 深水 / area 区域涂色。
// cells 为 8 米细格的 [][3] 元组：{gx, gz, weight}。
type FishPaint struct {
	Loc         string   `json:"loc"`
	FishKey     string   `json:"fish_key"`
	Mode        string   `json:"mode"`
	Weight      int      `json:"weight"`
	Color       string   `json:"color"`
	DeepMinM    float64  `json:"deep_min_m"`
	Cells       [][3]int `json:"cells,omitempty"`
	Enabled     bool     `json:"enabled"`
	UpdatedTs   float64  `json:"updated_ts,omitempty"`
	UpdatedBy   string   `json:"updated_by,omitempty"`
	Group       string   `json:"group"`                 // 同组鱼共用涂色格与热点区；空=独立
	ZoneEnabled bool     `json:"zone_enabled"`          // 每条鱼热点区总开关；关掉后不参与聚团
	ZoneMode    string   `json:"zone_mode,omitempty"`   // 旧字段，保留兼容，不再参与排布
	Points      [][2]int `json:"zone_points,omitempty"` // 每条鱼自身的证据点位（纯视觉）
	// ZoneCells 是手涂热点格 [gx,gz]。区域鱼必须落在自己的活动区内，
	// 全域鱼落在已涂水域格内；热点不得覆盖整块活动区（见 ValidateHotspot）。
	ZoneCells [][2]int `json:"zone_cells,omitempty"`
}

// GlobalZonePoints 是全域鱼共享的通用点位；与区域鱼专属点位分表存储。
type GlobalZonePoints struct {
	Loc       string   `json:"loc"`
	ZoneMode  string   `json:"zone_mode"`
	Points    [][2]int `json:"zone_points"`
	UpdatedTs float64  `json:"updated_ts,omitempty"`
	UpdatedBy string   `json:"updated_by,omitempty"`
}

// FishBoost 是随鱼群配置导出的单鱼热点倍率。
type FishBoost struct {
	Boost  float64 `json:"boost"`
	Source string  `json:"source,omitempty"`
}

// ZoneConfigItem 是活跃区模式/固定点位的即时写入项；只改 fish_paint 的
// zone_mode 与 zone_points_json 两列，不碰涂色、权重、分组等其它字段。
// Mode 为空按 area 处理，便于旧调用方继续校验固定点位数量。
type ZoneConfigItem struct {
	FishKey    string   `json:"fish_key"`
	Mode       string   `json:"mode,omitempty"`
	ZoneMode   string   `json:"zone_mode"`
	ZonePoints [][2]int `json:"zone_points"`
}

// FishPaintCell 判鱼侧使用的格子项。
type FishPaintCell struct {
	GX, GZ int
	Weight int
}

// WaterCell 是画笔页手动标出的一个 8m 水域细格。
// Kind: river / sea / pond / dead；Depth 0~255 与编辑器 alpha 对应。
type WaterCell struct {
	GX    int    `json:"gx"`
	GZ    int    `json:"gz"`
	Kind  string `json:"kind"`
	Depth int    `json:"depth"`
}

// FishActiveZone 是一条鱼在某水域的临时活跃区快照。
type FishActiveZone struct {
	Loc        string   `json:"loc"`
	FishKey    string   `json:"fish_key"`
	Mode       string   `json:"mode"`
	TempWeight float64  `json:"temp_weight"`
	Cells      [][2]int `json:"cells,omitempty"`
	Epoch      int64    `json:"epoch"`
	ResetTs    int64    `json:"reset_ts"`
	UpdatedTs  int64    `json:"updated_ts"`
	Manual     bool     `json:"manual"`
	Side       int      `json:"side"`
	Centers    [][2]int `json:"centers,omitempty"`
}

// 活跃区模式。
const (
	ZoneModeRandom = "random"
	ZoneModeFixed  = "fixed"
	ZoneModeMixed  = "mixed"
)

// 细格与护栏常量。前端 paint.js 的 CELL/CELL_ABS_MAX 与本值同源。
const (
	CellM          = 8.0
	FishCellAbsMax = 8192
	ZoneCellM      = 8.0
	ZoneSide       = 3
	ZoneDays       = int64(3)
)

const (
	MaxCells = 20000
	// PaintWeightCap 是画笔页基础权重输入框与格子权重的统一上限（2026-12-02 拍板）。
	// 仍保留 AbsMaxWeight 作为结构体反序列化的粗安全网，业务写入以本上限为准。
	PaintWeightCap = 199
	AbsMaxWeight   = 5000
	FixedMinPoints = 5
)

// NormalizeZoneMode 把任意输入收敛为三种合法模式之一。
func NormalizeZoneMode(v string) string {
	switch strings.TrimSpace(v) {
	case ZoneModeFixed, ZoneModeMixed:
		return strings.TrimSpace(v)
	default:
		return ZoneModeRandom
	}
}

// Validate 校验画笔配置结构，并就地归一化空白值与水深缺省值。
func (p *FishPaint) Validate() error {
	p.Loc = strings.TrimSpace(p.Loc)
	p.FishKey = strings.TrimSpace(p.FishKey)
	p.Group = strings.TrimSpace(p.Group)
	if len([]rune(p.Group)) > 32 {
		return fmt.Errorf("分组名不能超过 32 字")
	}
	// zone_mode 是旧字段：生态化后热点区只按手涂格生效，模式不再参与排布；
	// 保留取值兼容旧数据，但不再校验 random/fixed/mixed，也不再卡点位数。
	p.ZoneMode = strings.TrimSpace(p.ZoneMode)
	if p.ZoneMode == "" {
		p.ZoneMode = ZoneModeRandom
	}
	// 证据点位为纯视觉标记，只校验坐标范围，不校验数量。
	for _, pt := range p.Points {
		if pt[0] < -FishCellAbsMax || pt[0] > FishCellAbsMax || pt[1] < -FishCellAbsMax || pt[1] > FishCellAbsMax {
			return fmt.Errorf("证据点位坐标超出合理范围（±%d）", FishCellAbsMax)
		}
	}
	if p.Loc == "" || p.FishKey == "" {
		return fmt.Errorf("水域和鱼种不能为空")
	}
	switch p.Mode {
	case "global", "deep", "area":
	default:
		return fmt.Errorf("分布模式只能是 global、deep 或 area")
	}
	if p.Weight < 1 || p.Weight > AbsMaxWeight {
		return fmt.Errorf("权重需在 1–%d 之间", AbsMaxWeight)
	}
	if p.DeepMinM <= 0 || p.DeepMinM > 500 {
		p.DeepMinM = 8
	}
	if len(p.Color) > 32 {
		return fmt.Errorf("颜色值过长")
	}
	if p.Mode == "area" && len(p.Cells) == 0 {
		return fmt.Errorf("区域模式至少要涂一个格子")
	}
	if len(p.Cells) > MaxCells {
		return fmt.Errorf("格子数超过上限 %d", MaxCells)
	}
	for _, c := range p.Cells {
		if c[2] < 1 || c[2] > AbsMaxWeight {
			return fmt.Errorf("格子权重需在 1–%d 之间", AbsMaxWeight)
		}
	}
	return p.ValidateHotspot()
}

// NormalizeCells 把 cells 归一：相同 gx,gz 取最后一条（后涂覆盖），按首次出现顺序稳定输出。
func (p *FishPaint) NormalizeCells() {
	last := make(map[[2]int][3]int, len(p.Cells))
	order := make([][2]int, 0, len(p.Cells))
	for _, c := range p.Cells {
		k := [2]int{c[0], c[1]}
		if _, ok := last[k]; !ok {
			order = append(order, k)
		}
		last[k] = c
	}
	out := make([][3]int, 0, len(order))
	for _, k := range order {
		if c, ok := last[k]; ok {
			out = append(out, c)
		}
	}
	p.Cells = out
}

// NormalizePoints 去重固定点位，保持标注顺序。
func (p *FishPaint) NormalizePoints() {
	p.Points = DedupPoints(p.Points)
}

// NormalizeZoneCells 去重热点格，保持涂色顺序。
func (p *FishPaint) NormalizeZoneCells() {
	p.ZoneCells = DedupPoints(p.ZoneCells)
}

// ValidateHotspot 校验手涂热点：区域鱼的热点必须全部落在自己的活动区格内，
// 且不得覆盖整块活动区（至少留 1 格）；全域鱼/深水鱼的热点格数只受上限约束
// （水域归属由写入方结合水域标记校验）。空热点视为关闭，合法。
func (p FishPaint) ValidateHotspot() error {
	if len(p.ZoneCells) > MaxCells {
		return fmt.Errorf("热点格数超过上限 %d", MaxCells)
	}
	for _, c := range p.ZoneCells {
		if c[0] < -FishCellAbsMax || c[0] > FishCellAbsMax || c[1] < -FishCellAbsMax || c[1] > FishCellAbsMax {
			return fmt.Errorf("热点格坐标超出合理范围（±%d）", FishCellAbsMax)
		}
	}
	if p.Mode == "area" && len(p.ZoneCells) > 0 {
		activity := map[[2]int]struct{}{}
		for _, c := range p.Cells {
			activity[[2]int{c[0], c[1]}] = struct{}{}
		}
		for _, zc := range p.ZoneCells {
			if _, ok := activity[zc]; !ok {
				return fmt.Errorf("区域鱼热点必须落在自己的活动区内（%d,%d 不在活动区）", zc[0], zc[1])
			}
		}
		if len(p.ZoneCells) >= len(p.Cells) {
			return fmt.Errorf("热点不得覆盖整块活动区，至少要留 1 格活动区在热点之外")
		}
	}
	return nil
}

// CellsJSON / PointsJSON 供落库使用。
func (p FishPaint) CellsJSON() string {
	if len(p.Cells) == 0 {
		return ""
	}
	b, _ := json.Marshal(p.Cells)
	return string(b)
}

func (p FishPaint) PointsJSON() string {
	if len(p.Points) == 0 {
		return ""
	}
	b, _ := json.Marshal(p.Points)
	return string(b)
}

// ZoneCellsJSON 供落库使用。
func (p FishPaint) ZoneCellsJSON() string {
	if len(p.ZoneCells) == 0 {
		return ""
	}
	b, _ := json.Marshal(p.ZoneCells)
	return string(b)
}

// Normalize 归一化全域鱼通用点位：模式空白回退 random，点位去重保序。
func (g *GlobalZonePoints) Normalize() {
	g.Loc = strings.TrimSpace(g.Loc)
	g.ZoneMode = NormalizeZoneMode(g.ZoneMode)
	g.UpdatedBy = strings.TrimSpace(g.UpdatedBy)
	seen := map[[2]int]struct{}{}
	out := make([][2]int, 0, len(g.Points))
	for _, pt := range g.Points {
		k := [2]int{pt[0], pt[1]}
		if _, ok := seen[k]; ok {
			continue
		}
		seen[k] = struct{}{}
		out = append(out, k)
	}
	g.Points = out
}

// Validate 校验全域鱼通用点位；固定/混合的点位数量与区域鱼同一把尺。
func (g *GlobalZonePoints) Validate() error {
	g.Normalize()
	if g.Loc == "" {
		return fmt.Errorf("水域不能为空")
	}
	if g.ZoneMode == ZoneModeFixed && len(g.Points) < FixedMinPoints {
		return fmt.Errorf("固定模式至少标注 %d 个通用点位", FixedMinPoints)
	}
	if g.ZoneMode == ZoneModeMixed && len(g.Points) == 0 {
		return fmt.Errorf("固定+随机模式至少标注 1 个通用点位")
	}
	for _, pt := range g.Points {
		if pt[0] < -FishCellAbsMax || pt[0] > FishCellAbsMax || pt[1] < -FishCellAbsMax || pt[1] > FishCellAbsMax {
			return fmt.Errorf("通用点位坐标超出合理范围（±%d）", FishCellAbsMax)
		}
	}
	return nil
}

func (g GlobalZonePoints) PointsJSON() string {
	if len(g.Points) == 0 {
		return ""
	}
	b, _ := json.Marshal(g.Points)
	return string(b)
}
