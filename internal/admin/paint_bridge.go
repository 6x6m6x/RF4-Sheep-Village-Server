package admin

import (
	"context"
	"net/http"

	"rf4server/internal/ecology/paint"
)

// paintBridge 是原生服务端与 rf4server/internal/ecology/paint 的唯一接口实现。
// 全部方法只做委托：DB 读写、队列推送、审计与日志仍走原有基础设施；
// 文件里不含任何画笔/水域/活跃区业务规则。
type paintBridge struct {
	s *Server
}

func (b *paintBridge) ListFishPaint(ctx context.Context, loc string) ([]paint.FishPaint, error) {
	return b.s.db.ListFishPaint(ctx, loc)
}

func (b *paintBridge) FishPaintWeightLimit(ctx context.Context, loc string) int {
	return b.s.db.FishPaintWeightLimit(ctx, loc)
}

func (b *paintBridge) FishPaintPresets(ctx context.Context, loc string) map[string]int {
	return b.s.db.FishPaintPresets(ctx, loc)
}

func (b *paintBridge) FishExists(ctx context.Context, fishKey string) (bool, error) {
	var n int
	if err := b.s.db.SQL.QueryRowContext(ctx, `SELECT COUNT(*) FROM species_weight WHERE fish_key=?`, fishKey).Scan(&n); err != nil {
		return false, err
	}
	return n > 0, nil
}

func (b *paintBridge) SaveFishPaint(ctx context.Context, p *paint.FishPaint, by string) error {
	return b.s.db.SaveFishPaint(ctx, p, by)
}

func (b *paintBridge) ReplaceFishPaintLoc(ctx context.Context, loc string, rows []paint.FishPaint, boosts map[string]paint.FishBoost, by string) error {
	return b.s.db.ReplaceFishPaintLoc(ctx, loc, rows, boosts, by)
}

func (b *paintBridge) DeleteFishPaint(ctx context.Context, loc, fishKey string) error {
	return b.s.db.DeleteFishPaint(ctx, loc, fishKey)
}

func (b *paintBridge) ClearFishPaintLoc(ctx context.Context, loc string) error {
	return b.s.db.ClearFishPaintLoc(ctx, loc)
}

func (b *paintBridge) FishPaintGroupFor(ctx context.Context, loc, fishKey string) string {
	return b.s.db.FishPaintGroupFor(ctx, loc, fishKey)
}

func (b *paintBridge) FishPaintGroupKeys(ctx context.Context, loc, group, exclude string) ([]string, error) {
	return b.s.db.FishPaintGroupKeys(ctx, loc, group, exclude)
}

func (b *paintBridge) SetFishPaintZoneConfigs(ctx context.Context, loc string, items []paint.ZoneConfigItem) error {
	return b.s.db.SetFishPaintZoneConfigs(ctx, loc, items)
}

func (b *paintBridge) SetFishPaintZoneConfigForKeys(ctx context.Context, loc string, keys []string, mode string, points [][2]int) error {
	return b.s.db.SetFishPaintZoneConfigForKeys(ctx, loc, keys, mode, points)
}

func (b *paintBridge) SetFishPaintZoneEnabled(ctx context.Context, loc, fishKey string, enabled bool) error {
	return b.s.db.SetFishPaintZoneEnabled(ctx, loc, fishKey, enabled)
}

func (b *paintBridge) GetGlobalZonePoints(ctx context.Context, loc string) (paint.GlobalZonePoints, error) {
	return b.s.db.GetGlobalZonePoints(ctx, loc)
}

func (b *paintBridge) SaveGlobalZonePoints(ctx context.Context, g *paint.GlobalZonePoints, by string) error {
	return b.s.db.SaveGlobalZonePoints(ctx, g, by)
}

func (b *paintBridge) ClearGlobalZonePoints(ctx context.Context, loc string) error {
	return b.s.db.ClearGlobalZonePoints(ctx, loc)
}

func (b *paintBridge) ListFishWaterCells(ctx context.Context, loc string) ([]paint.WaterCell, error) {
	return b.s.db.ListFishWaterCells(ctx, loc)
}

func (b *paintBridge) ReplaceFishWaterCells(ctx context.Context, loc string, cells []paint.WaterCell) error {
	return b.s.db.ReplaceFishWaterCells(ctx, loc, cells)
}

func (b *paintBridge) TrimGlobalHotspotsToWater(ctx context.Context, loc string, cells []paint.WaterCell, by string) (int, int, error) {
	return b.s.db.TrimGlobalHotspotsToWater(ctx, loc, cells, by)
}

func (b *paintBridge) ListFishActiveZones(ctx context.Context) ([]paint.FishActiveZone, error) {
	return b.s.db.ListFishActiveZones(ctx)
}

func (b *paintBridge) UpdateFishActiveZoneEdit(ctx context.Context, loc, fishKey string, tempWeight *float64, cells, centers *[][2]int) error {
	return b.s.db.UpdateFishActiveZoneEdit(ctx, loc, fishKey, tempWeight, cells, centers)
}

func (b *paintBridge) ClearFishActiveZoneManual(ctx context.Context, loc string) error {
	return b.s.db.ClearFishActiveZoneManual(ctx, loc)
}

func (b *paintBridge) UpdateFishBoost(ctx context.Context, loc, fishKey string, boost float64, source string) error {
	return b.s.db.UpdateFishActiveBoostValue(ctx, loc, fishKey, boost, source)
}

func (b *paintBridge) FishBoostFor(ctx context.Context, loc, fishKey string) (float64, string, bool) {
	boost, _, source, found := b.s.db.FishActiveBoostInfoFor(ctx, loc, fishKey)
	return boost, source, found
}

func (b *paintBridge) Hotspots(ctx context.Context, loc string) ([]paint.HotSpotRow, error) {
	rows, err := b.s.db.SQL.QueryContext(ctx,
		`SELECT fish_key, spot, SUM(catches) FROM spot_fish WHERE loc=? GROUP BY fish_key, spot ORDER BY fish_key, SUM(catches) DESC, spot`, loc)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	byFish := make(map[string][]paint.HotSpot)
	order := make([]string, 0)
	for rows.Next() {
		var key, spot string
		var n int64
		if err := rows.Scan(&key, &spot, &n); err != nil {
			return nil, err
		}
		if _, ok := byFish[key]; !ok {
			order = append(order, key)
		}
		byFish[key] = append(byFish[key], paint.HotSpot{Spot: spot, Catches: n})
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	out := make([]paint.HotSpotRow, 0, len(order))
	for _, key := range order {
		out = append(out, paint.HotSpotRow{FishKey: key, Spots: byFish[key]})
	}
	return out, nil
}

func (b *paintBridge) TunableGet(ctx context.Context, key string) (string, bool, error) {
	return b.s.db.TunableGet(ctx, key)
}

func (b *paintBridge) TunableSet(ctx context.Context, key, value, by string) error {
	return b.s.db.TunableSet(ctx, key, value, by)
}

func (b *paintBridge) QueuePush(ctx context.Context, payload string) error {
	return b.s.db.QueuePush(ctx, payload)
}

func (b *paintBridge) Audit(ctx context.Context, by, action, loc, detail string) error {
	return b.s.db.AuditLogWrite(ctx, by, action, loc, detail)
}

func (b *paintBridge) Warn(msg string, kv ...any) {
	b.s.log.l.Warn(msg, kv...)
}

func (b *paintBridge) Actor(r *http.Request) string {
	return adminOf(r)
}

var _ paint.Deps = (*paintBridge)(nil)
