-- 活跃区固定点位与三种模式：random=涂色区完全随机（旧行为）、fixed=只在固定点位上选、mixed=混合且至少 1 个固定点。
-- zone_points_json 与 cells_json 同源，存 [][2]int 的 {gx,gz}；固定模式至少 5 个点位（覆盖最大块数）。
ALTER TABLE fish_paint ADD COLUMN zone_mode TEXT NOT NULL DEFAULT 'random';
ALTER TABLE fish_paint ADD COLUMN zone_points_json TEXT NOT NULL DEFAULT '';

-- centers_json 记录每块活跃区的中心，手动移动单块时只改对应 center，其它块不动。
ALTER TABLE fish_active_zone ADD COLUMN centers_json TEXT NOT NULL DEFAULT '';
