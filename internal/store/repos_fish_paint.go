package store

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"rf4server/internal/ecology/paint"
)

// 鱼群画笔的领域类型、校验与活跃区算法全部封装在 rf4server/internal/ecology/paint。
// 这里只保留 SQLite 读写，类型用别名保持旧调用方源码兼容。
type FishPaint = paint.FishPaint

type FishPaintCell = paint.FishPaintCell

type FishBoost = paint.FishBoost

type FishZoneConfigItem = paint.ZoneConfigItem

const (
	FishZoneModeRandom = paint.ZoneModeRandom
	FishZoneModeFixed  = paint.ZoneModeFixed
	FishZoneModeMixed  = paint.ZoneModeMixed
)

func normalizeFishZoneMode(v string) string { return paint.NormalizeZoneMode(v) }

// FishPaintWeightLimit 返回该水域修复权重表中的最大预设值，仅作数据参考：
// 2026-12-02 起画笔写入上限统一为 paint.PaintWeightCap（199），预设只决定新配置初值。
func (d *DB) FishPaintWeightLimit(ctx context.Context, loc string) int {
	var w int
	if err := d.SQL.QueryRowContext(ctx, `SELECT MAX(weight) FROM brush_weight_preset WHERE loc=?`, loc).Scan(&w); err == nil && w > 0 {
		return w
	}
	if err := d.SQL.QueryRowContext(ctx, `SELECT MAX(weight) FROM brush_weight_preset`).Scan(&w); err == nil && w > 0 {
		return w
	}
	return 100
}

// FishPaintPresetWeight 返回修复过的权重表里该鱼在该水域的预设权重（新配置初值）。
// 找不到返回 ok=false，调用方按上限中位兜底。
func (d *DB) FishPaintPresetWeight(ctx context.Context, loc, fishKey string) (int, bool) {
	var w int
	if err := d.SQL.QueryRowContext(ctx,
		`SELECT CAST(ROUND(weight) AS INTEGER) FROM brush_weight_preset WHERE loc=? AND fish_key=?`, loc, fishKey).Scan(&w); err == nil && w > 0 {
		return w, true
	}
	return 0, false
}

// FishPaintPresets 返回该水域全部预设权重，供后台前端给新配置取初值。
func (d *DB) FishPaintPresets(ctx context.Context, loc string) map[string]int {
	out := map[string]int{}
	rows, err := d.SQL.QueryContext(ctx,
		`SELECT fish_key, CAST(ROUND(weight) AS INTEGER) FROM brush_weight_preset WHERE loc=?`, loc)
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var k string
		var w int
		if rows.Scan(&k, &w) == nil {
			out[k] = w
		}
	}
	return out
}

// ListFishPaint 按水域取全部画笔配置。
func (d *DB) ListFishPaint(ctx context.Context, loc string) ([]FishPaint, error) {
	rows, err := d.SQL.QueryContext(ctx,
		`SELECT loc,fish_key,mode,weight,color,deep_min_m,cells_json,enabled,updated_ts,updated_by,group_name,zone_enabled,zone_mode,zone_points_json,zone_cells_json
		   FROM fish_paint WHERE loc=? ORDER BY fish_key`, loc)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []FishPaint
	for rows.Next() {
		var p FishPaint
		var cells, points, zoneMode, zoneCells string
		var enabled, zoneEnabled int
		if err := rows.Scan(&p.Loc, &p.FishKey, &p.Mode, &p.Weight, &p.Color, &p.DeepMinM,
			&cells, &enabled, &p.UpdatedTs, &p.UpdatedBy, &p.Group, &zoneEnabled, &zoneMode, &points, &zoneCells); err != nil {
			return nil, err
		}
		p.Enabled = enabled != 0
		p.ZoneEnabled = zoneEnabled != 0
		if cells != "" {
			_ = json.Unmarshal([]byte(cells), &p.Cells)
		}
		p.ZoneMode = normalizeFishZoneMode(zoneMode)
		if points != "" {
			_ = json.Unmarshal([]byte(points), &p.Points)
		}
		if zoneCells != "" {
			_ = json.Unmarshal([]byte(zoneCells), &p.ZoneCells)
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// ListAllFishPaint 判鱼侧一次性加载所有水域（带缓存）。
func (d *DB) ListAllFishPaint(ctx context.Context) ([]FishPaint, error) {
	rows, err := d.SQL.QueryContext(ctx,
		`SELECT loc,fish_key,mode,weight,color,deep_min_m,cells_json,enabled,updated_ts,updated_by,group_name,zone_enabled,zone_mode,zone_points_json,zone_cells_json
		   FROM fish_paint WHERE enabled=1 ORDER BY loc,fish_key`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []FishPaint
	for rows.Next() {
		var p FishPaint
		var cells, points, zoneMode, zoneCells string
		var enabled, zoneEnabled int
		if err := rows.Scan(&p.Loc, &p.FishKey, &p.Mode, &p.Weight, &p.Color, &p.DeepMinM,
			&cells, &enabled, &p.UpdatedTs, &p.UpdatedBy, &p.Group, &zoneEnabled, &zoneMode, &points, &zoneCells); err != nil {
			return nil, err
		}
		p.Enabled = true
		p.ZoneEnabled = zoneEnabled != 0
		if cells != "" {
			_ = json.Unmarshal([]byte(cells), &p.Cells)
		}
		p.ZoneMode = normalizeFishZoneMode(zoneMode)
		if points != "" {
			_ = json.Unmarshal([]byte(points), &p.Points)
		}
		if zoneCells != "" {
			_ = json.Unmarshal([]byte(zoneCells), &p.ZoneCells)
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// SaveFishPaint 整行 upsert。
func (d *DB) SaveFishPaint(ctx context.Context, p *FishPaint, who string) error {
	p.NormalizeCells()
	p.NormalizePoints()
	p.NormalizeZoneCells()
	if err := p.Validate(); err != nil {
		return err
	}
	_, err := d.SQL.ExecContext(ctx,
		`INSERT INTO fish_paint(loc,fish_key,mode,weight,color,deep_min_m,cells_json,enabled,updated_ts,updated_by,group_name,zone_enabled,zone_mode,zone_points_json,zone_cells_json)
		 VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)
		 ON CONFLICT(loc,fish_key) DO UPDATE SET
		   mode=excluded.mode, weight=excluded.weight, color=excluded.color,
		   deep_min_m=excluded.deep_min_m, cells_json=excluded.cells_json,
		   enabled=excluded.enabled, updated_ts=excluded.updated_ts, updated_by=excluded.updated_by,
		   group_name=excluded.group_name, zone_enabled=excluded.zone_enabled,
		   zone_mode=excluded.zone_mode, zone_points_json=excluded.zone_points_json,
		   zone_cells_json=excluded.zone_cells_json`,
		p.Loc, p.FishKey, p.Mode, p.Weight, p.Color, p.DeepMinM, p.CellsJSON(),
		boolInt(p.Enabled), float64(time.Now().UnixNano())/1e9, who, p.Group, boolInt(p.ZoneEnabled),
		normalizeFishZoneMode(p.ZoneMode), p.PointsJSON(), p.ZoneCellsJSON())
	return err
}

// ReplaceFishPaintLoc 在一个事务里整图替换画笔配置，供 JSON 导入使用。
func (d *DB) ReplaceFishPaintLoc(ctx context.Context, loc string, rows []FishPaint, boosts map[string]FishBoost, who string) error {
	now := float64(time.Now().UnixNano()) / 1e9
	weights := make(map[string]float64, len(rows))
	for i := range rows {
		p := &rows[i]
		p.Loc = loc
		p.NormalizeCells()
		p.NormalizePoints()
		p.NormalizeZoneCells()
		if err := p.Validate(); err != nil {
			return err
		}
		weights[p.FishKey] = float64(p.Weight)
	}

	tx, err := d.SQL.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `DELETE FROM fish_paint WHERE loc=?`, loc); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM fish_active_boost WHERE loc=?`, loc); err != nil {
		return err
	}
	stmt, err := tx.PrepareContext(ctx,
		`INSERT INTO fish_paint(loc,fish_key,mode,weight,color,deep_min_m,cells_json,enabled,updated_ts,updated_by,group_name,zone_enabled,zone_mode,zone_points_json,zone_cells_json)
		 VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`)
	if err != nil {
		return err
	}
	defer stmt.Close()
	for i := range rows {
		p := &rows[i]
		if _, err := stmt.ExecContext(ctx,
			loc, p.FishKey, p.Mode, p.Weight, p.Color, p.DeepMinM, p.CellsJSON(),
			boolInt(p.Enabled), now, who, p.Group, boolInt(p.ZoneEnabled),
			normalizeFishZoneMode(p.ZoneMode), p.PointsJSON(), p.ZoneCellsJSON()); err != nil {
			return err
		}
	}
	for fishKey, boost := range boosts {
		if boost.Boost <= 0 {
			return fmt.Errorf("%s 热点倍率必须大于 0", fishKey)
		}
		_, rarityClass := defaultFishActiveBoost(weights[fishKey])
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO fish_active_boost(loc,fish_key,boost,rarity_class,source,updated_ts)
			 VALUES(?,?,?,?,?,?)`,
			loc, fishKey, boost.Boost, rarityClass, boost.Source, now); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// TrimGlobalHotspotsToWater 水域更新后裁剪全域/深水鱼的热点格：落在水外的
// zone_cells 一律移除。区域鱼热点受活动区约束，由 ValidateHotspot 单独校验，
// 这里不碰。返回被裁剪的鱼数与格子数。水域为空表示全图皆水域，不做裁剪。
func (d *DB) TrimGlobalHotspotsToWater(ctx context.Context, loc string, water []WaterCell, who string) (int, int, error) {
	if len(water) == 0 {
		return 0, 0, nil // 未涂水域 → 全图皆水域，热点全部保留
	}
	paints, err := d.ListFishPaint(ctx, loc)
	if err != nil {
		return 0, 0, err
	}
	fishes, cells := 0, 0
	for i := range paints {
		p := &paints[i]
		if p.Mode == "area" || len(p.ZoneCells) == 0 {
			continue
		}
		valid := make(map[[2]int]bool, len(water))
		for _, c := range water {
			if c.Depth > 0 && (p.Mode != "deep" || float64(c.Depth) >= p.DeepMinM) {
				valid[[2]int{c.GX, c.GZ}] = true
			}
		}
		kept := make([][2]int, 0, len(p.ZoneCells))
		for _, zc := range p.ZoneCells {
			if valid[zc] {
				kept = append(kept, zc)
			} else {
				cells++
			}
		}
		if len(kept) == len(p.ZoneCells) {
			continue
		}
		p.ZoneCells = kept
		if err := d.SaveFishPaint(ctx, p, who); err != nil {
			return fishes, cells, err
		}
		fishes++
	}
	return fishes, cells, nil
}

// DeleteFishPaint 删除一条鱼的配置。
func (d *DB) DeleteFishPaint(ctx context.Context, loc, fishKey string) error {
	tx, err := d.SQL.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `DELETE FROM fish_paint WHERE loc=? AND fish_key=?`, loc, fishKey); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM fish_active_boost WHERE loc=? AND fish_key=?`, loc, fishKey); err != nil {
		return err
	}
	return tx.Commit()
}

// ClearFishPaintLoc 清空整张地图的画笔配置（后台「清空此图」用）。
func (d *DB) ClearFishPaintLoc(ctx context.Context, loc string) error {
	tx, err := d.SQL.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `DELETE FROM fish_paint WHERE loc=?`, loc); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM fish_active_boost WHERE loc=?`, loc); err != nil {
		return err
	}
	return tx.Commit()
}

// FishPaintGroupFor 返回一条鱼当前所属分组；未配置或空组返回空串。
func (d *DB) FishPaintGroupFor(ctx context.Context, loc, fishKey string) string {
	var group string
	if err := d.SQL.QueryRowContext(ctx,
		`SELECT COALESCE(TRIM(group_name),'') FROM fish_paint WHERE loc=? AND fish_key=?`, loc, fishKey).Scan(&group); err != nil {
		return ""
	}
	return strings.TrimSpace(group)
}

// FishPaintGroupKeys 返回同组其它鱼的 key（不含 exclude），用于把活跃区设置同步整组。
func (d *DB) FishPaintGroupKeys(ctx context.Context, loc, group, exclude string) ([]string, error) {
	group = strings.TrimSpace(group)
	if group == "" {
		return nil, nil
	}
	rows, err := d.SQL.QueryContext(ctx,
		`SELECT fish_key FROM fish_paint WHERE loc=? AND TRIM(group_name)=? AND fish_key<>? ORDER BY fish_key`, loc, group, exclude)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	keys := []string{}
	for rows.Next() {
		var k string
		if rows.Scan(&k) == nil && k != "" {
			keys = append(keys, k)
		}
	}
	return keys, rows.Err()
}

// SetFishPaintZoneConfigForKeys 把活跃区模式与固定点位整组同步；只改这两列，不碰涂色/权重。
func (d *DB) SetFishPaintZoneConfigForKeys(ctx context.Context, loc string, keys []string, mode string, points [][2]int) error {
	if len(keys) == 0 {
		return nil
	}
	mode = normalizeFishZoneMode(mode)
	seen := map[[2]int]struct{}{}
	deduped := make([][2]int, 0, len(points))
	for _, pt := range points {
		k := [2]int{pt[0], pt[1]}
		if _, ok := seen[k]; ok {
			continue
		}
		seen[k] = struct{}{}
		deduped = append(deduped, k)
	}
	p := FishPaint{ZoneMode: mode, Points: deduped}
	raw := p.PointsJSON()
	tx, err := d.SQL.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, key := range keys {
		res, err := tx.ExecContext(ctx,
			`UPDATE fish_paint SET zone_mode=?,zone_points_json=? WHERE loc=? AND fish_key=?`,
			mode, raw, loc, key)
		if err != nil {
			return err
		}
		n, err := res.RowsAffected()
		if err != nil {
			return err
		}
		if n != 1 {
			return fmt.Errorf("活跃区配置目标 %s 不存在或已被删除", key)
		}
	}
	return tx.Commit()
}

// SetFishPaintZoneConfigs 在一个事务中批量保存每条鱼各自的活跃区模式和固定点位。
func (d *DB) SetFishPaintZoneConfigs(ctx context.Context, loc string, items []FishZoneConfigItem) error {
	tx, err := d.SQL.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, item := range items {
		mode := normalizeFishZoneMode(item.ZoneMode)
		seen := make(map[[2]int]struct{}, len(item.ZonePoints))
		points := make([][2]int, 0, len(item.ZonePoints))
		for _, pt := range item.ZonePoints {
			if _, ok := seen[pt]; ok {
				continue
			}
			seen[pt] = struct{}{}
			points = append(points, pt)
		}
		p := FishPaint{Points: points}
		res, err := tx.ExecContext(ctx,
			`UPDATE fish_paint SET zone_mode=?,zone_points_json=? WHERE loc=? AND fish_key=?`,
			mode, p.PointsJSON(), loc, item.FishKey)
		if err != nil {
			return err
		}
		n, err := res.RowsAffected()
		if err != nil {
			return err
		}
		if n != 1 {
			return fmt.Errorf("活跃区配置目标 %s 不存在或已被删除", item.FishKey)
		}
	}
	return tx.Commit()
}

// SetFishPaintZoneEnabled 只切换一条鱼的活跃区总开关，不碰其它画笔字段。
func (d *DB) SetFishPaintZoneEnabled(ctx context.Context, loc, fishKey string, enabled bool) error {
	_, err := d.SQL.ExecContext(ctx,
		`UPDATE fish_paint SET zone_enabled=? WHERE loc=? AND fish_key=?`,
		boolInt(enabled), loc, fishKey)
	return err
}
