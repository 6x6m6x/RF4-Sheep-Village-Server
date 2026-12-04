package paint

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"strconv"
	"strings"

	"rf4server/internal/ecology/baitfirst"
)

// APIError 让 mod 只负责业务语义，HTTP 状态码由 handlers 统一翻译。
type APIError struct {
	Code int
	Msg  string
}

func (e *APIError) Error() string { return e.Msg }

func bad(msg string) error   { return &APIError{Code: 400, Msg: msg} }
func failed(err error) error { return &APIError{Code: 500, Msg: err.Error()} }

// Deps 是服务端原生代码与画笔 mod 的唯一接口面。
// 原生侧只需把这些方法委托给现有 store/队列即可，不需要感知任何画笔算法。
type Deps interface {
	// 鱼群画笔
	ListFishPaint(ctx context.Context, loc string) ([]FishPaint, error)
	FishPaintWeightLimit(ctx context.Context, loc string) int
	FishPaintPresets(ctx context.Context, loc string) map[string]int
	FishExists(ctx context.Context, fishKey string) (bool, error)
	SaveFishPaint(ctx context.Context, p *FishPaint, by string) error
	ReplaceFishPaintLoc(ctx context.Context, loc string, rows []FishPaint, boosts map[string]FishBoost, by string) error
	DeleteFishPaint(ctx context.Context, loc, fishKey string) error
	ClearFishPaintLoc(ctx context.Context, loc string) error
	FishPaintGroupFor(ctx context.Context, loc, fishKey string) string
	FishPaintGroupKeys(ctx context.Context, loc, group, exclude string) ([]string, error)
	SetFishPaintZoneConfigs(ctx context.Context, loc string, items []ZoneConfigItem) error
	SetFishPaintZoneConfigForKeys(ctx context.Context, loc string, keys []string, mode string, points [][2]int) error
	SetFishPaintZoneEnabled(ctx context.Context, loc, fishKey string, enabled bool) error
	GetGlobalZonePoints(ctx context.Context, loc string) (GlobalZonePoints, error)
	SaveGlobalZonePoints(ctx context.Context, g *GlobalZonePoints, by string) error
	ClearGlobalZonePoints(ctx context.Context, loc string) error

	// 水域画笔
	ListFishWaterCells(ctx context.Context, loc string) ([]WaterCell, error)
	ReplaceFishWaterCells(ctx context.Context, loc string, cells []WaterCell) error
	// 水域更新后裁剪全域鱼落在水外的热点格
	TrimGlobalHotspotsToWater(ctx context.Context, loc string, cells []WaterCell, by string) (int, int, error)

	// 活跃区
	ListFishActiveZones(ctx context.Context) ([]FishActiveZone, error)
	UpdateFishActiveZoneEdit(ctx context.Context, loc, fishKey string, tempWeight *float64, cells, centers *[][2]int) error
	ClearFishActiveZoneManual(ctx context.Context, loc string) error
	// 生态化热点区聚团强度（fish_active_boost 真源，保留稀有度分档）
	UpdateFishBoost(ctx context.Context, loc, fishKey string, boost float64, source string) error
	FishBoostFor(ctx context.Context, loc, fishKey string) (boost float64, source string, found bool)

	// 渔获热点预标
	Hotspots(ctx context.Context, loc string) ([]HotSpotRow, error)

	// 共享设施
	TunableGet(ctx context.Context, key string) (string, bool, error)
	TunableSet(ctx context.Context, key, value, by string) error
	QueuePush(ctx context.Context, payload string) error
	Audit(ctx context.Context, by, action, loc, detail string) error
	Warn(msg string, kv ...any)
	Actor(r *http.Request) string
}

// HotSpot / HotSpotRow 是热点预标返回结构。
type HotSpot struct {
	Spot    string `json:"spot"`
	Catches int64  `json:"catches"`
}

type HotSpotRow struct {
	FishKey string    `json:"fish_key"`
	Spots   []HotSpot `json:"spots"`
}

// Service 承载编辑器全部业务规则；无 DB、无 tunables、无 server 类型依赖。
type Service struct{ Deps Deps }

func NewService(d Deps) *Service { return &Service{Deps: d} }

// ActiveZoneSpan 给前端限位用；与判鱼侧同一 tunable，默认 128。
func (sv *Service) ActiveZoneSpan(ctx context.Context) int {
	raw, ok, err := sv.Deps.TunableGet(ctx, "fish_active_zone_span")
	if err == nil && ok {
		if n, e := strconv.Atoi(raw); e == nil && n >= 4 {
			return n
		}
	}
	return 128
}

// ListPaint 返回该水域全部画笔配置与权重上限/预设。
func (sv *Service) ListPaint(ctx context.Context, loc string) (map[string]any, error) {
	rows, err := sv.Deps.ListFishPaint(ctx, loc)
	if err != nil {
		return nil, failed(err)
	}
	return map[string]any{
		"rows":         rows,
		"weight_limit": PaintWeightCap,
		"presets":      sv.Deps.FishPaintPresets(ctx, loc),
	}, nil
}

// ListBoosts 一次性返回本水域每条已配置鱼的热点倍率与来源。
// 画笔页在加载时取回，用来在涂热点/改倍率前即时校验「非热点格不低于 1」。
func (sv *Service) ListBoosts(ctx context.Context, loc string) map[string]any {
	out := map[string]any{}
	rows, err := sv.Deps.ListFishPaint(ctx, loc)
	if err != nil {
		return out
	}
	for _, p := range rows {
		b, source, ok := sv.Deps.FishBoostFor(ctx, loc, p.FishKey)
		if !ok || b <= 0 || math.IsNaN(b) || math.IsInf(b, 0) {
			continue
		}
		out[p.FishKey] = map[string]any{
			"boost":  math.Round(b*100) / 100,
			"source": source,
		}
	}
	return out
}

// fallbackBoost 取该鱼倍率真源；缺失时用全局兜底 tunable（默认 12）。
func (sv *Service) fallbackBoost(ctx context.Context, loc, fishKey string) float64 {
	b, _, ok := sv.Deps.FishBoostFor(ctx, loc, fishKey)
	if ok && b > 0 && !math.IsNaN(b) && !math.IsInf(b, 0) {
		return b
	}
	raw, ok, err := sv.Deps.TunableGet(ctx, "fish_active_zone_boost")
	if err == nil && ok {
		if v, e := strconv.ParseFloat(strings.TrimSpace(raw), 64); e == nil && v > 0 && !math.IsNaN(v) && !math.IsInf(v, 0) {
			return v
		}
	}
	return 12
}

// hotspotFloorMaxBoost 在一条鱼当前画笔配置下，算出保证非热点格折算后权重
// 不低于 1 的最大倍率。没有有效热点或没有冷格时返回 0（无约束）。
func (sv *Service) hotspotFloorMaxBoost(ctx context.Context, loc string, p *FishPaint) float64 {
	if p == nil || !p.ZoneEnabled || len(p.ZoneCells) == 0 {
		return 0
	}
	hot := make(map[int64]struct{}, len(p.ZoneCells))
	for _, hc := range p.ZoneCells {
		hot[CellKey(hc[0], hc[1])] = struct{}{}
	}
	var total, hotSum, minCold float64
	if p.Mode == "area" && len(p.Cells) > 0 {
		for _, c := range p.Cells {
			w := float64(c[2])
			total += w
			if _, hit := hot[CellKey(c[0], c[1])]; hit {
				hotSum += w
			} else if minCold <= 0 || w < minCold {
				minCold = w
			}
		}
	} else {
		w := float64(p.Weight)
		waterCount, hotCount := 0, 0
		if cells, err := sv.Deps.ListFishWaterCells(ctx, loc); err == nil {
			for _, cell := range cells {
				if cell.Depth <= 0 || (p.Mode == "deep" && float64(cell.Depth) < p.DeepMinM) {
					continue
				}
				waterCount++
				if _, hit := hot[CellKey(cell.GX, cell.GZ)]; hit {
					hotCount++
				}
			}
		}
		if waterCount == 0 {
			span := sv.ActiveZoneSpan(ctx)
			waterCount = span * span
			hotCount = len(hot)
		}
		minCold, total, hotSum = w, w*float64(waterCount), w*float64(hotCount)
	}
	if minCold <= 0 || hotSum <= 0 || total <= hotSum {
		return 0
	}
	return baitfirst.ClusterMaxBoost(total, hotSum, minCold)
}

// findPaint 取该鱼已落库的配置（用于判断热点格是否有新增）。
func (sv *Service) findPaint(ctx context.Context, loc, fishKey string) *FishPaint {
	rows, err := sv.Deps.ListFishPaint(ctx, loc)
	if err != nil {
		return nil
	}
	for i := range rows {
		if rows[i].FishKey == fishKey {
			return &rows[i]
		}
	}
	return nil
}

func sameZoneCells(a, b [][2]int) bool {
	if len(a) != len(b) {
		return false
	}
	set := make(map[[2]int]struct{}, len(a))
	for _, c := range a {
		set[c] = struct{}{}
	}
	for _, c := range b {
		if _, ok := set[c]; !ok {
			return false
		}
	}
	return true
}

// validateHotspotWater 保证全域/深水热点位于已涂水域；区域鱼的热点已经
// 在 ValidateHotspot 中按自己的活动区格校验。
func (sv *Service) validateHotspotWater(ctx context.Context, p *FishPaint) error {
	if p == nil || p.Mode == "area" || len(p.ZoneCells) == 0 {
		return nil
	}
	cells, err := sv.Deps.ListFishWaterCells(ctx, p.Loc)
	if err != nil {
		return failed(err)
	}
	valid := make(map[[2]int]struct{}, len(cells))
	paintedWater := false
	for _, cell := range cells {
		if cell.Depth > 0 {
			paintedWater = true
		}
		if cell.Depth > 0 && (p.Mode != "deep" || float64(cell.Depth) >= p.DeepMinM) {
			valid[[2]int{cell.GX, cell.GZ}] = struct{}{}
		}
	}
	if !paintedWater {
		return nil // No painted water means the whole map is treated as water.
	}
	if len(valid) == 0 {
		return bad("深水鱼热点阈值范围内没有已涂水域")
	}
	for _, cell := range p.ZoneCells {
		if _, ok := valid[cell]; !ok {
			return bad(fmt.Sprintf("全域/深水鱼热点必须在已涂水域内（%d,%d 不在水域）", cell[0], cell[1]))
		}
	}
	return nil
}

// SavePaint 保存一条鱼的画笔配置，并按分组规则同步同科鱼的活跃区模式与固定点位。
func (sv *Service) SavePaint(ctx context.Context, p *FishPaint, actor string) error {
	exists, err := sv.Deps.FishExists(ctx, p.FishKey)
	if err != nil {
		return failed(err)
	}
	if !exists {
		return bad("未知鱼种: " + p.FishKey)
	}
	limit := PaintWeightCap
	if p.Weight < 1 || p.Weight > limit {
		return bad("基础权重需在 1–" + strconv.Itoa(limit) + " 之间")
	}
	for _, c := range p.Cells {
		if c[2] < 1 || c[2] > limit {
			return bad("格子权重需在 1–" + strconv.Itoa(limit) + " 之间")
		}
	}
	p.NormalizeZoneCells()
	if err := sv.validateHotspotWater(ctx, p); err != nil {
		return err
	}
	// 涂热点格（或从关闭状态启用）时校验最低权重：非热点格不得低于 1。
	// 之前已经落库的违规配置不因此卡死，用户擦格或降倍率仍可保存。
	if p.ZoneEnabled && len(p.ZoneCells) > 0 {
		old := sv.findPaint(ctx, p.Loc, p.FishKey)
		if old == nil || !old.ZoneEnabled || !sameZoneCells(old.ZoneCells, p.ZoneCells) {
			if capBoost := sv.hotspotFloorMaxBoost(ctx, p.Loc, p); capBoost > 0 {
				if b := sv.fallbackBoost(ctx, p.Loc, p.FishKey); b > capBoost+0.005 {
					return bad("热点区已达下限：当前倍率 " + strconv.FormatFloat(b, 'f', 2, 64) +
						" 会让非热点格权重低于 1（最多 " + strconv.FormatFloat(capBoost, 'f', 2, 64) +
						" 倍），请减少热点格或降低倍率")
				}
			}
		}
	}
	if err := sv.Deps.SaveFishPaint(ctx, p, actor); err != nil {
		return bad(err.Error())
	}
	if strings.TrimSpace(p.Group) != "" {
		peers, e := sv.Deps.FishPaintGroupKeys(ctx, p.Loc, p.Group, p.FishKey)
		if e != nil {
			sv.Deps.Warn("同步同科活跃区配置失败", "loc", p.Loc, "group", p.Group, "err", e)
		} else if e := sv.Deps.SetFishPaintZoneConfigForKeys(ctx, p.Loc, peers, p.ZoneMode, p.Points); e != nil {
			sv.Deps.Warn("同步同科固定点位失败", "loc", p.Loc, "group", p.Group, "err", e)
		} else {
			for _, peer := range peers {
				if e := sv.Deps.SetFishPaintZoneEnabled(ctx, p.Loc, peer, p.ZoneEnabled); e != nil {
					sv.Deps.Warn("同步同科活跃区开关失败", "loc", p.Loc, "fish", peer, "err", e)
				}
			}
		}
	}
	_ = sv.Deps.Audit(ctx, actor, "fish_paint_save", p.Loc,
		"fish="+p.FishKey+" mode="+p.Mode+" weight="+strconv.Itoa(p.Weight)+" cells="+strconv.Itoa(len(p.Cells))+
			" zone_enabled="+strconv.FormatBool(p.ZoneEnabled)+" zone_mode="+p.ZoneMode+" zone_points="+strconv.Itoa(len(p.Points)))
	_ = sv.Deps.QueuePush(ctx, `{"op":"reload_fish_paint"}`)
	return nil
}

// normalizeZonePoints 校验并去重固定点位；与 types.FishPaint.Validate 同一套护栏。
func normalizeZonePoints(points [][2]int) ([][2]int, error) {
	seen := make(map[[2]int]struct{}, len(points))
	out := make([][2]int, 0, len(points))
	for _, pt := range points {
		if pt[0] < -FishCellAbsMax || pt[0] > FishCellAbsMax || pt[1] < -FishCellAbsMax || pt[1] > FishCellAbsMax {
			return nil, fmt.Errorf("固定点位坐标超出合理范围（±%d）", FishCellAbsMax)
		}
		if _, dup := seen[pt]; dup {
			continue
		}
		seen[pt] = struct{}{}
		out = append(out, pt)
	}
	if len(out) > 256 {
		return nil, fmt.Errorf("单条鱼的固定点位最多 256 个")
	}
	return out, nil
}

// SaveZoneConfig 只写活跃区模式与固定点位，供编辑器切换模式/重掷时即时生效，
// 不要求用户先点整页「保存」。写完后立即推 rebuild，判鱼侧按新配置重掷整图。
func (sv *Service) SaveZoneConfig(ctx context.Context, loc string, items []ZoneConfigItem, actor string) error {
	loc = strings.TrimSpace(loc)
	if loc == "" || len(items) == 0 {
		return bad("参数错误：缺少水域或鱼种配置")
	}
	if len(items) > 512 {
		return bad("一次最多同步 512 条鱼的活跃区配置")
	}
	seen := make(map[string]struct{}, len(items))
	for i := range items {
		it := &items[i]
		it.FishKey = strings.TrimSpace(it.FishKey)
		if it.FishKey == "" {
			return bad("鱼种不能为空")
		}
		if _, dup := seen[it.FishKey]; dup {
			return bad("鱼种重复: " + it.FishKey)
		}
		seen[it.FishKey] = struct{}{}
		it.ZoneMode = NormalizeZoneMode(it.ZoneMode)
		it.Mode = strings.TrimSpace(it.Mode)
		points, err := normalizeZonePoints(it.ZonePoints)
		if err != nil {
			return bad(err.Error())
		}
		// Mode 为空按 area 兼容旧调用；全域鱼的固定点位走通用点位表，不在这里校验。
		isArea := it.Mode == "" || it.Mode == "area"
		if isArea && it.ZoneMode == ZoneModeFixed && len(points) < FixedMinPoints {
			return bad("固定模式至少标注 " + strconv.Itoa(FixedMinPoints) + " 个固定点位: " + it.FishKey)
		}
		if isArea && it.ZoneMode == ZoneModeMixed && len(points) == 0 {
			return bad("固定+随机模式至少标注 1 个固定点位: " + it.FishKey)
		}
		it.ZonePoints = points
	}
	if err := sv.Deps.SetFishPaintZoneConfigs(ctx, loc, items); err != nil {
		return failed(err)
	}
	fixed, mixed, random := 0, 0, 0
	points := 0
	for _, it := range items {
		points += len(it.ZonePoints)
		switch it.ZoneMode {
		case ZoneModeFixed:
			fixed++
		case ZoneModeMixed:
			mixed++
		default:
			random++
		}
	}
	_ = sv.Deps.Audit(ctx, actor, "fish_zone_config_save", loc,
		"keys="+strconv.Itoa(len(items))+" fixed="+strconv.Itoa(fixed)+" mixed="+strconv.Itoa(mixed)+
			" random="+strconv.Itoa(random)+" points="+strconv.Itoa(points))
	payload, _ := json.Marshal(map[string]any{"op": "rebuild_fish_active_zones", "loc": loc})
	_ = sv.Deps.QueuePush(ctx, string(payload))
	return nil
}

// SetZoneEnabled 即时打开/关闭一条鱼的活跃区，推 rebuild 后立即生效。
func (sv *Service) SetZoneEnabled(ctx context.Context, loc, fishKey string, enabled bool, actor string) error {
	loc = strings.TrimSpace(loc)
	fishKey = strings.TrimSpace(fishKey)
	if loc == "" || fishKey == "" {
		return bad("参数错误：缺少水域或鱼种")
	}
	if err := sv.Deps.SetFishPaintZoneEnabled(ctx, loc, fishKey, enabled); err != nil {
		return failed(err)
	}
	_ = sv.Deps.Audit(ctx, actor, "fish_zone_enabled", loc,
		"fish="+fishKey+" enabled="+strconv.FormatBool(enabled))
	payload, _ := json.Marshal(map[string]any{"op": "rebuild_fish_active_zones", "loc": loc})
	_ = sv.Deps.QueuePush(ctx, string(payload))
	return nil
}

// SetBoost 即时写一条鱼的热点区聚团强度（fish_active_boost 真源）。
// 只有基础权重/格权重受 PaintWeightCap=199 限制；倍率本身不设固定上限，
// 但已有热点区时按「非热点格折算后权重不得低于 1」动态封顶。
func (sv *Service) SetBoost(ctx context.Context, loc, fishKey string, boost float64, actor string) error {
	loc = strings.TrimSpace(loc)
	fishKey = strings.TrimSpace(fishKey)
	if loc == "" || fishKey == "" {
		return bad("参数错误：缺少水域或鱼种")
	}
	if math.IsNaN(boost) || math.IsInf(boost, 0) || boost <= 0 {
		return bad("热点倍率需为大于 0 的有限数值")
	}
	// 已有生效热点区时拦住会把非热点格拉到 1 以下的倍率；
	// 历史上已超限的配置仍允许往下调（不把用户卡死）。
	if p := sv.findPaint(ctx, loc, fishKey); p != nil {
		if capBoost := sv.hotspotFloorMaxBoost(ctx, loc, p); capBoost > 0 {
			cur := sv.fallbackBoost(ctx, loc, fishKey)
			if boost > capBoost+0.005 && boost > cur+0.005 {
				return bad("热点倍率上限 " + strconv.FormatFloat(capBoost, 'f', 2, 64) +
					"：再高会让非热点格权重低于 1，请减少热点格或扩大活动区")
			}
		}
	}
	if err := sv.Deps.UpdateFishBoost(ctx, loc, fishKey, boost, actor); err != nil {
		return failed(err)
	}
	_ = sv.Deps.Audit(ctx, actor, "fish_hotspot_boost", loc,
		"fish="+fishKey+" boost="+strconv.FormatFloat(boost, 'f', 2, 64))
	// 只丢倍率缓存，不触发重掷：热点区恒按手涂格生效。
	_ = sv.Deps.QueuePush(ctx, `{"op":"invalidate_fish_active_zones"}`)
	return nil
}

// GetBoost 读一条鱼当前聚团强度真源。
func (sv *Service) GetBoost(ctx context.Context, loc, fishKey string) (float64, bool) {
	b, _, ok := sv.GetBoostInfo(ctx, loc, fishKey)
	return b, ok
}

// GetBoostInfo 连同来源一起返回，供画笔页区分默认分档与手改值：
// 没有热点区时对默认分档显示倍率 1，手改过的值照常显示、照常参与计算。
func (sv *Service) GetBoostInfo(ctx context.Context, loc, fishKey string) (float64, string, bool) {
	return sv.Deps.FishBoostFor(ctx, strings.TrimSpace(loc), strings.TrimSpace(fishKey))
}

// GetGlobalZoneConfig 返回全域鱼共享的通用点位配置；没有记录时给默认 random/空点。
func (sv *Service) GetGlobalZoneConfig(ctx context.Context, loc string) (GlobalZonePoints, error) {
	loc = strings.TrimSpace(loc)
	if loc == "" {
		return GlobalZonePoints{}, bad("参数错误：缺少水域")
	}
	g, err := sv.Deps.GetGlobalZonePoints(ctx, loc)
	if err != nil {
		return GlobalZonePoints{}, failed(err)
	}
	g.Loc = loc
	g.Normalize()
	return g, nil
}

// SaveGlobalZoneConfig 只写全域鱼通用点位；写完后推 rebuild，绿色点位立即参与排布。
func (sv *Service) SaveGlobalZoneConfig(ctx context.Context, g *GlobalZonePoints, actor string) error {
	if g == nil {
		return bad("参数错误")
	}
	g.Loc = strings.TrimSpace(g.Loc)
	if g.Loc == "" {
		return bad("参数错误：缺少水域")
	}
	if err := g.Validate(); err != nil {
		return bad(err.Error())
	}
	if err := sv.Deps.SaveGlobalZonePoints(ctx, g, actor); err != nil {
		return failed(err)
	}
	_ = sv.Deps.Audit(ctx, actor, "fish_global_zone_config_save", g.Loc,
		"zone_mode="+g.ZoneMode+" points="+strconv.Itoa(len(g.Points)))
	payload, _ := json.Marshal(map[string]any{"op": "rebuild_fish_active_zones", "loc": g.Loc})
	_ = sv.Deps.QueuePush(ctx, string(payload))
	return nil
}

// DeletePaint / ClearPaint 删除配置后推 reload_fish_paint。
func (sv *Service) DeletePaint(ctx context.Context, loc, fishKey, actor string) error {
	if err := sv.Deps.DeleteFishPaint(ctx, loc, fishKey); err != nil {
		return failed(err)
	}
	_ = sv.Deps.Audit(ctx, actor, "fish_paint_delete", loc, "fish="+fishKey)
	_ = sv.Deps.QueuePush(ctx, `{"op":"reload_fish_paint"}`)
	return nil
}

func (sv *Service) ClearPaint(ctx context.Context, loc, actor string) error {
	if err := sv.Deps.ClearFishPaintLoc(ctx, loc); err != nil {
		return failed(err)
	}
	if err := sv.Deps.ClearGlobalZonePoints(ctx, loc); err != nil {
		sv.Deps.Warn("清空全域通用点位失败", "loc", loc, "err", err)
	}
	_ = sv.Deps.Audit(ctx, actor, "fish_paint_clear", loc, "")
	_ = sv.Deps.QueuePush(ctx, `{"op":"reload_fish_paint"}`)
	return nil
}

// ListWater 返回该水域标记与 span。
func (sv *Service) ListWater(ctx context.Context, loc string) (map[string]any, error) {
	rows, err := sv.Deps.ListFishWaterCells(ctx, loc)
	if err != nil {
		return nil, failed(err)
	}
	return map[string]any{"rows": rows, "span": sv.ActiveZoneSpan(ctx)}, nil
}

// validWaterKinds 是四种合法水域类型。
var validWaterKinds = map[string]bool{"river": true, "sea": true, "pond": true, "dead": true}

// SaveWater 校验并整图替换水域标记；depth<=0 视为擦除。
// 返回 (有效水域格数, 被裁剪的水外热点格数, error)。
func (sv *Service) SaveWater(ctx context.Context, loc string, cells []WaterCell, actor string) (int, int, error) {
	clean := make([]WaterCell, 0, len(cells))
	seen := make(map[[2]int]bool, len(cells))
	for _, c := range cells {
		if c.GX < -FishCellAbsMax || c.GX > FishCellAbsMax || c.GZ < -FishCellAbsMax || c.GZ > FishCellAbsMax {
			return 0, 0, bad("水域格子坐标超出合理范围（±" + strconv.Itoa(FishCellAbsMax) + "）")
		}
		if c.Depth < 0 || c.Depth > 255 {
			return 0, 0, bad("水深需在 0–255 米之间（对应 alpha 0–255）")
		}
		if !validWaterKinds[c.Kind] {
			return 0, 0, bad("未知水域类型: " + c.Kind)
		}
		k := [2]int{c.GX, c.GZ}
		if seen[k] {
			return 0, 0, bad("水域格子重复")
		}
		seen[k] = true
		if c.Depth > 0 {
			clean = append(clean, c)
		}
	}
	if err := sv.Deps.ReplaceFishWaterCells(ctx, loc, clean); err != nil {
		return 0, 0, failed(err)
	}
	// 水域更新后同步裁剪全域/深水鱼落在水外的热点格，保证热点不留在水外。
	trimFish, trimCells, trimErr := sv.Deps.TrimGlobalHotspotsToWater(ctx, loc, clean, actor)
	if trimErr != nil {
		sv.Deps.Warn("裁剪全域鱼水外热点失败", "loc", loc, "err", trimErr)
	}
	_ = sv.Deps.Audit(ctx, actor, "fish_water_save", loc,
		"cells="+strconv.Itoa(len(clean))+" trim_fish="+strconv.Itoa(trimFish)+" trim_cells="+strconv.Itoa(trimCells))
	payloadBytes, _ := json.Marshal(map[string]any{"op": "rebuild_fish_active_zones", "loc": loc})
	_ = sv.Deps.QueuePush(ctx, string(payloadBytes))
	return len(clean), trimCells, nil
}

// ListActiveZones 返回当前已落库的活跃区快照（可按 loc 过滤）。
func (sv *Service) ListActiveZones(ctx context.Context, loc string) (map[string]any, error) {
	rows, err := sv.Deps.ListFishActiveZones(ctx)
	if err != nil {
		return nil, failed(err)
	}
	out := make([]FishActiveZone, 0, len(rows))
	for _, z := range rows {
		if loc == "" || z.Loc == loc {
			out = append(out, z)
		}
	}
	return map[string]any{"rows": out, "span": sv.ActiveZoneSpan(ctx)}, nil
}

// ZoneEditRequest 是手动移动单块活跃区/调整倍率的请求体。
type ZoneEditRequest struct {
	Loc        string    `json:"loc"`
	FishKey    string    `json:"fish_key"`
	TempWeight *float64  `json:"temp_weight"`
	Cells      *[][2]int `json:"cells"`
	Centers    *[][2]int `json:"centers"`
}

func validPointList(points [][2]int, label string, max int, out func(string)) bool {
	if len(points) == 0 || len(points) > max {
		out(label + "数量需在 1–" + strconv.Itoa(max) + " 之间")
		return false
	}
	seen := make(map[[2]int]struct{}, len(points))
	for _, c := range points {
		if c[0] < -FishCellAbsMax || c[0] > FishCellAbsMax || c[1] < -FishCellAbsMax || c[1] > FishCellAbsMax {
			out(label + "坐标超出合理范围（±" + strconv.Itoa(FishCellAbsMax) + "）")
			return false
		}
		if _, dup := seen[c]; dup {
			out(label + "重复")
			return false
		}
		seen[c] = struct{}{}
	}
	return true
}

// UpdateActiveZone 只更新 temp_weight/cells_json/centers_json；epoch 与 salt 由 3 天周期独占。
func (sv *Service) UpdateActiveZone(ctx context.Context, req ZoneEditRequest, actor string) error {
	if req.Loc == "" || req.FishKey == "" {
		return bad("参数错误")
	}
	if req.TempWeight == nil && req.Cells == nil && req.Centers == nil {
		return bad("没有需要更新的活跃区字段")
	}
	var problem string
	if req.TempWeight != nil {
		v := *req.TempWeight
		if math.IsNaN(v) || math.IsInf(v, 0) || v < 0.1 || v > 100 {
			return bad("活跃区倍率需在 0.1–100 之间")
		}
	}
	if req.Cells != nil && !validPointList(*req.Cells, "活跃区格子", 256, func(s string) { problem = s }) {
		return bad(problem)
	}
	if req.Centers != nil && !validPointList(*req.Centers, "活跃区中心", 256, func(s string) { problem = s }) {
		return bad(problem)
	}
	if err := sv.Deps.UpdateFishActiveZoneEdit(ctx, req.Loc, req.FishKey, req.TempWeight, req.Cells, req.Centers); err != nil {
		return bad(err.Error())
	}
	// 同科鱼整科同步：不依赖前端逐条提交。
	group := sv.Deps.FishPaintGroupFor(ctx, req.Loc, req.FishKey)
	if group != "" {
		peers, e := sv.Deps.FishPaintGroupKeys(ctx, req.Loc, group, req.FishKey)
		if e != nil {
			sv.Deps.Warn("读取同科鱼失败", "loc", req.Loc, "group", group, "err", e)
		} else if len(peers) > 0 {
			all, e := sv.Deps.ListFishActiveZones(ctx)
			if e != nil {
				sv.Deps.Warn("同步同科活跃区失败", "loc", req.Loc, "err", e)
			} else {
				has := map[string]bool{}
				for _, z := range all {
					if z.Loc == req.Loc {
						has[z.FishKey] = true
					}
				}
				for _, peer := range peers {
					if !has[peer] {
						continue
					}
					if e := sv.Deps.UpdateFishActiveZoneEdit(ctx, req.Loc, peer, req.TempWeight, req.Cells, req.Centers); e != nil {
						sv.Deps.Warn("同步同科活跃区失败", "loc", req.Loc, "fish", peer, "err", e)
					}
				}
			}
		}
	}
	detail := ""
	if req.TempWeight != nil {
		detail += "倍率=" + strconv.FormatFloat(*req.TempWeight, 'f', 2, 64)
	}
	if req.Cells != nil {
		detail += " 手动移动格数=" + strconv.Itoa(len(*req.Cells))
	}
	if req.Centers != nil {
		detail += " 活跃块数=" + strconv.Itoa(len(*req.Centers))
	}
	_ = sv.Deps.Audit(ctx, actor, "fish_active_zone_edit", req.Loc, "fish="+req.FishKey+detail)
	_ = sv.Deps.QueuePush(ctx, `{"op":"invalidate_fish_active_zones"}`)
	return nil
}

// ResetActiveZones 递增 salt、清手动标记，下一轮判鱼按新 salt 原子替换整图。
func (sv *Service) ResetActiveZones(ctx context.Context, loc, actor string) error {
	var raw string
	raw, _, _ = sv.Deps.TunableGet(ctx, "fish_active_zone_salt")
	n, _ := strconv.ParseInt(raw, 10, 64)
	if err := sv.Deps.TunableSet(ctx, "fish_active_zone_salt", strconv.FormatInt(n+1, 10), actor); err != nil {
		return failed(err)
	}
	_ = sv.Deps.Audit(ctx, actor, "fish_active_zone_reset", loc, strconv.FormatInt(n+1, 10))
	if err := sv.Deps.ClearFishActiveZoneManual(ctx, loc); err != nil {
		sv.Deps.Warn("清除活跃区手动标记失败", "loc", loc, "err", err)
	}
	payloadBytes, _ := json.Marshal(map[string]any{"op": "rebuild_fish_active_zones", "loc": loc})
	payload := string(payloadBytes)
	_ = sv.Deps.QueuePush(ctx, `{"op":"reload_tunables"}`)
	_ = sv.Deps.QueuePush(ctx, payload)
	return nil
}

// ListHotspots 返回渔获热点预标数据。
func (sv *Service) ListHotspots(ctx context.Context, loc string, actor string) (map[string]any, error) {
	if loc == "" {
		return nil, bad("参数错误：缺少 loc")
	}
	rows, err := sv.Deps.Hotspots(ctx, loc)
	if err != nil {
		return nil, failed(err)
	}
	return map[string]any{"rows": rows}, nil
}
