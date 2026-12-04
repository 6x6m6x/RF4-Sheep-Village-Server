-- 全域鱼共享的「通用点位」：与区域鱼专属的 fish_paint.zone_points_json 物理隔离。
-- 绿色点位只供 mode='global' 且 zone_enabled=1 的鱼使用；每条全域鱼仍独立重掷、严格互斥。
CREATE TABLE IF NOT EXISTS fish_global_zone_points(
    loc         TEXT NOT NULL PRIMARY KEY,
    zone_mode   TEXT NOT NULL DEFAULT 'random',
    points_json TEXT NOT NULL DEFAULT '',
    updated_ts  REAL NOT NULL DEFAULT 0,
    updated_by  TEXT NOT NULL DEFAULT ''
);
