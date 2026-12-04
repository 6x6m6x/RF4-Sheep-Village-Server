package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"rf4server/internal/ecology/paint"
)

// GlobalFishZonePoints 是全域鱼共享的通用点位读写；与区域鱼专属点位物理隔离。
type GlobalFishZonePoints = paint.GlobalZonePoints

// GetGlobalZonePoints 返回一张图的通用点位；没有记录时给默认 random/空点。
func (d *DB) GetGlobalZonePoints(ctx context.Context, loc string) (GlobalFishZonePoints, error) {
	out := GlobalFishZonePoints{Loc: loc, ZoneMode: paint.ZoneModeRandom}
	var mode, points string
	err := d.SQL.QueryRowContext(ctx,
		`SELECT zone_mode,points_json FROM fish_global_zone_points WHERE loc=?`, loc).Scan(&mode, &points)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return out, nil
		}
		return out, err
	}
	out.ZoneMode = normalizeFishZoneMode(mode)
	if points != "" {
		_ = json.Unmarshal([]byte(points), &out.Points)
	}
	out.Normalize()
	return out, nil
}

// SaveGlobalZonePoints 整行 upsert 一张图的通用点位配置。
func (d *DB) ClearGlobalZonePoints(ctx context.Context, loc string) error {
	_, err := d.SQL.ExecContext(ctx, `DELETE FROM fish_global_zone_points WHERE loc=?`, loc)
	return err
}

func (d *DB) SaveGlobalZonePoints(ctx context.Context, g *GlobalFishZonePoints, who string) error {
	if err := g.Validate(); err != nil {
		return err
	}
	g.UpdatedTs = float64(time.Now().UnixNano()) / 1e9
	g.UpdatedBy = who
	_, err := d.SQL.ExecContext(ctx,
		`INSERT INTO fish_global_zone_points(loc,zone_mode,points_json,updated_ts,updated_by)
		 VALUES(?,?,?,?,?)
		 ON CONFLICT(loc) DO UPDATE SET
		   zone_mode=excluded.zone_mode, points_json=excluded.points_json,
		   updated_ts=excluded.updated_ts, updated_by=excluded.updated_by`,
		g.Loc, g.ZoneMode, g.PointsJSON(), g.UpdatedTs, g.UpdatedBy)
	return err
}
